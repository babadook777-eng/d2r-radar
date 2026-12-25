package reader

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"d2rradar/internal/profile"
	"d2rradar/internal/winmem"
)

const (
	defaultUnitLimit   = 1024
	maxMainScanPlayers = 1024
	maxSnapshotWarns   = 64
)

// Reader is a read-only, profile-driven D2R memory reader. It stores no game
// state between snapshots, only attach handle/config and monotonic SnapshotID.
type Reader struct {
	p             *profile.Profile
	characterName string
	pid           uint32

	mu        sync.Mutex
	proc      *winmem.Process
	base      uint64
	nextID    uint64
	shiftByID map[uint16]uint
	// statNames is immutable display metadata derived from the cloned profile.
	statNames map[uint16]string
	readMem   func(addr uint64, size int) ([]byte, error) // test seam; nil uses winmem.Process
}

// snapshotSession holds only per-snapshot resolution/reuse scratch. It is never
// stored on Reader, so dynamic pointers/values cannot leak across snapshots.
type slotCacheKey struct {
	addr   uint64
	access string
}

type snapshotSession struct {
	slots            map[slotCacheKey]uint64 // (slot address, access mode) -> resolved pointer
	utPreflightAddr  uint64
	utPreflightHeads []byte
}

// New creates a lazy reader. Attachment happens on first Snapshot (and retried
// on later Snapshot calls while unattached), so a service can start before D2R.
func New(p *profile.Profile, characterName string, pid uint32) (*Reader, error) {
	if p == nil {
		return nil, errors.New("profile is nil")
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("invalid runtime profile: %w", err)
	}
	pc := p.Clone()
	return &Reader{
		p:             pc,
		characterName: characterName,
		pid:           pid,
		shiftByID:     shiftMap(pc),
		statNames:     statDisplayNames(pc.Stats.IDs),
	}, nil
}

// Close releases the process handle if attached. Safe to call multiple times.
func (r *Reader) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var err error
	if r.proc != nil {
		err = r.proc.Close()
		r.proc = nil
	}
	if r.readMem == nil {
		r.base = 0
	}
	return err
}

func selectProcessCandidate(pids []uint32, probe func(uint32) error) error {
	for _, pid := range pids {
		if err := probe(pid); err == nil {
			return nil
		}
	}
	return errors.New("no readable D2R process candidate")
}

// attachPIDLocked opens and validates one process, including a core table read.
// A failed candidate is always closed before another PID is attempted.
func (r *Reader) attachPIDLocked(pid uint32) error {
	p, err := winmem.OpenPID(pid, r.p.ModuleName)
	if err != nil {
		return err
	}
	if uint64(p.Size()) != uint64(r.p.SizeOfImage) {
		_ = p.Close()
		return errors.New("module SizeOfImage mismatch")
	}
	r.proc = p
	r.base = uint64(p.Base())
	if err := r.validateUnitTableRead(nil); err != nil {
		_ = p.Close()
		r.proc = nil
		r.base = 0
		return err
	}
	return nil
}

// ensureBaseLocked attaches lazily if needed and returns module base. Caller holds r.mu.
func (r *Reader) ensureBaseLocked() (uint64, error) {
	if r.readMem != nil {
		return r.base, nil
	}
	if r.proc != nil {
		return uint64(r.proc.Base()), nil
	}
	if r.pid != 0 {
		if err := r.attachPIDLocked(r.pid); err != nil {
			return 0, err
		}
		return r.base, nil
	}
	pids, err := winmem.FindPIDs(r.p.ProcessName)
	if err != nil {
		return 0, err
	}
	if err := selectProcessCandidate(pids, r.attachPIDLocked); err != nil {
		return 0, err
	}
	return r.base, nil
}

func (r *Reader) read(addr uint64, size int) ([]byte, error) {
	if size < 0 {
		return nil, fmt.Errorf("negative read size %d", size)
	}
	if size == 0 {
		return []byte{}, nil
	}
	if addr+uint64(size) < addr {
		return nil, errors.New("read address overflow")
	}
	if r.readMem != nil {
		return r.readMem(addr, size)
	}
	if r.proc == nil {
		return nil, errors.New("not attached to process")
	}
	return r.proc.ReadSize(uintptr(addr), size)
}

func (r *Reader) readU64(addr uint64) (uint64, error) {
	b, err := r.read(addr, 8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (r *Reader) readU32(addr uint64) (uint32, error) {
	b, err := r.read(addr, 4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (r *Reader) readU16(addr uint64) (uint16, error) {
	b, err := r.read(addr, 2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

func (r *Reader) readU8(addr uint64) (uint8, error) {
	b, err := r.read(addr, 1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

// globalAddr resolves a configured global per its access rule (direct/pointer/doublePointer).
func (r *Reader) globalAddr(g profile.Global, sess *snapshotSession) (uint64, error) {
	if !g.Available() {
		return 0, errors.New("global is unavailable")
	}
	addr := r.base + uint64(g.RVA)
	if addr < r.base {
		return 0, errors.New("global address overflow")
	}
	key := slotCacheKey{addr: addr, access: g.Access}
	if sess != nil && g.Access != "direct" {
		if v, ok := sess.slots[key]; ok && v != 0 {
			return v, nil
		}
	}
	cacheSlot := sess != nil && g.Access != "direct"
	store := func(v uint64, err error) (uint64, error) {
		if err == nil && v != 0 && cacheSlot {
			sess.slots[key] = v
		}
		return v, err
	}
	switch g.Access {
	case "direct":
		return addr, nil
	case "pointer":
		v, err := r.readU64(addr)
		if err != nil {
			return 0, err
		}
		if v == 0 {
			return 0, errors.New("global pointer is null")
		}
		return store(v, nil)
	case "doublePointer":
		v1, err := r.readU64(addr)
		if err != nil || v1 == 0 {
			return 0, errors.New("global double pointer level 1 null/read failed")
		}
		v2, err := r.readU64(v1)
		if err != nil || v2 == 0 {
			return 0, errors.New("global double pointer level 2 null/read failed")
		}
		return store(v2, nil)
	default:
		return 0, fmt.Errorf("unsupported global access %q", g.Access)
	}
}

func (r *Reader) statNamesMap() map[uint16]string {
	if r.statNames == nil {
		r.statNames = statDisplayNames(r.p.Stats.IDs)
	}
	return r.statNames
}

// validateUnitTableRead proves that the current handle can read the core table.
// Without this guard a stale handle could produce an empty snapshot with stale=false.
func (r *Reader) validateUnitTableRead(sess *snapshotSession) error {
	addr, err := r.namedGlobalAddr("UnitTable", sess)
	if err != nil {
		return err
	}
	buf, err := r.read(addr, int(r.p.UnitTable.Buckets)*8)
	if err != nil {
		return err
	}
	if sess != nil {
		sess.utPreflightAddr = addr
		sess.utPreflightHeads = buf
	}
	return nil
}

// Snapshot captures a fresh read-only snapshot bounded by types and limit.
// MainPlayer is selected from type-0 players regardless of requested types; InGame
// reflects main readiness (type 0, nonzero UnitID, nonzero coords and Area).
func (r *Reader) Snapshot(ctx context.Context, types []uint32, limit int) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, err := r.ensureBaseLocked(); err != nil {
		return Snapshot{}, fmt.Errorf("attach failed: %w", err)
	}
	sess := &snapshotSession{slots: make(map[slotCacheKey]uint64)}
	if err := r.validateUnitTableRead(sess); err != nil {
		if r.readMem == nil {
			if r.proc != nil {
				_ = r.proc.Close()
			}
			r.proc = nil
			r.base = 0
		}
		return Snapshot{}, fmt.Errorf("core UnitTable read failed: %w", err)
	}

	snap := Snapshot{
		CapturedAt: time.Now().UTC(),
		Build:      r.p.Build,
		MainPlayer: nil,
		Units:      []Unit{},
		Warnings:   []string{},
	}
	r.nextID++
	snap.SnapshotID = r.nextID

	// Main player scan always includes type-0 players.
	players, pWarns, mainTrunc := r.walkUnitType(ctx, 0, maxMainScanPlayers, sess)
	if ctx.Err() != nil {
		return Snapshot{}, ctx.Err()
	}
	snap.Warnings = append(snap.Warnings, pWarns...)

	var mainPathPtr, mainLevelPtr uint64
	mainIdx := -1
	if r.characterName != "" {
		for i, w := range players {
			if w.u.UnitID != 0 && strings.EqualFold(w.u.Name, r.characterName) {
				mainIdx = i
				break
			}
		}
	}
	if mainIdx < 0 {
		mf := r.p.Unit.MainFlags
		for i, w := range players {
			if w.u.UnitID == 0 || w.invPtr == 0 {
				continue
			}
			f30, e1 := r.readU16(w.invPtr + uint64(mf.Flag30Offset))
			if e1 != nil {
				continue
			}
			f70, _ := r.readU16(w.invPtr + uint64(mf.Flag70Offset))
			if isNativeMain(f30, f70, mf) {
				mainIdx = i
				break
			}
		}
	}
	if mainIdx >= 0 {
		mu := players[mainIdx].u
		mu.IsMain = true
		snap.MainPlayer = &mu
		mainPathPtr = players[mainIdx].pathPtr
		mainLevelPtr = players[mainIdx].levelPtr
	}

	client, cWarns := r.readClient(isReadyMain(snap.MainPlayer), sess)
	snap.Warnings = append(snap.Warnings, cWarns...)

	kb, kbWarns := r.readKeyBindings()
	snap.Warnings = append(snap.Warnings, kbWarns...)
	client.KeyBindings = kb
	hot, hotWarns := r.readHotbar(kb, client.Expansion, sess)
	snap.Warnings = append(snap.Warnings, hotWarns...)
	client.Hotbar = hot
	snap.Client = client

	if len(types) == 0 {
		types = []uint32{0, 1, 2, 4, 5}
	}
	if limit <= 0 {
		limit = defaultUnitLimit
	}
	seenTypes := map[uint32]bool{}
	limitHit := false
	var type1Walked []walkedUnit
	type1Complete := false
	var type4Walked []walkedUnit
	type4Complete := false
	for _, t := range types {
		if seenTypes[t] {
			continue
		}
		seenTypes[t] = true
		remaining := limit - len(snap.Units)
		if remaining <= 0 {
			limitHit = true
			break
		}
		var (
			walked    []walkedUnit
			wWarns    []string
			truncated bool
		)
		if t == 0 && !mainTrunc && remaining > len(players) {
			// Full player list is already known and fits strictly below the
			// remaining cap, so a second walk cannot truncate or warn differently.
			walked = players
		} else {
			walked, wWarns, truncated = r.walkUnitType(ctx, t, remaining, sess)
		}
		if ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
		if t == 1 && !truncated {
			type1Walked = walked
			type1Complete = true
		}
		if t == 4 && !truncated {
			type4Walked = walked
			type4Complete = true
		}
		snap.Warnings = append(snap.Warnings, wWarns...)
		for _, w := range walked {
			u := w.u
			if snap.MainPlayer != nil && u.UnitType == 0 && u.UnitID == snap.MainPlayer.UnitID {
				u.IsMain = true
			}
			snap.Units = append(snap.Units, u)
		}
		if truncated {
			limitHit = true
		}
	}
	if limitHit {
		snap.Warnings = append(snap.Warnings, "unit limit reached: unit results truncated")
	}
	if mp := snap.MainPlayer; mp != nil {
		legacyGraphics := false
		if client.LegacyGraphics != nil {
			legacyGraphics = *client.LegacyGraphics
		}
		inv, eq, mercEq, iWarns := r.readInventoryItems(ctx, legacyGraphics, mp, players, type4Walked, type4Complete, sess)
		snap.Warnings = append(snap.Warnings, iWarns...)
		mp.Inventory, mp.EquippedItems = inv, eq
		mp.Corpse = buildCorpseInfo(players, client.Hover, r.p.Display)

		merc, mWarns := r.readMercenary(ctx, mp, mercEq, type1Walked, type1Complete, sess)
		snap.Warnings = append(snap.Warnings, mWarns...)
		mp.Mercenary = merc

		qs, qWarns := r.readQuests()
		snap.Warnings = append(snap.Warnings, qWarns...)
		mp.Quests = qs

		wp, wpWarns := r.readWaypoints()
		snap.Warnings = append(snap.Warnings, wpWarns...)
		mp.Waypoints = wp

		ros, rWarns := r.readRoster(mp, players)
		snap.Warnings = append(snap.Warnings, rWarns...)
		mp.Roster = ros

		seed, seedWarns := r.readMapSeed(mainPathPtr, mainLevelPtr)
		snap.Warnings = append(snap.Warnings, seedWarns...)
		mp.MapSeed = seed
	}
	snap.Warnings = dedupWarnings(snap.Warnings, maxSnapshotWarns)
	return snap, nil
}

func dedupWarnings(in []string, capN int) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, min(len(in), capN))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= capN {
			break
		}
	}
	return out
}

func (r *Reader) readClient(mainReady bool, sess *snapshotSession) (Client, []string) {
	c := Client{InGame: mainReady, Menus: make(map[string]bool, len(r.p.Client.Menus))}
	var warns []string
	for name := range r.p.Client.Menus {
		c.Menus[name] = false
	}

	if addr, err := r.namedGlobalAddr("FPS", sess); err != nil {
		warns = append(warns, "client FPS global unavailable")
	} else if v, err := r.readU32(addr); err == nil {
		iv := int(v)
		c.FPS = &iv
	} else {
		warns = append(warns, "client FPS read failed")
	}

	if addr, err := r.namedGlobalAddr("Ping", sess); err != nil {
		warns = append(warns, "client Ping global unavailable")
	} else if v, err := r.readU32(addr + uint64(r.p.Client.PingOffset)); err == nil {
		iv := int(v)
		c.Ping = &iv
	} else {
		warns = append(warns, "client ping read failed")
	}

	if addr, err := r.namedGlobalAddr("Expansion", sess); err != nil {
		warns = append(warns, "client Expansion global unavailable")
	} else if v, err := r.readU8(addr + uint64(r.p.Client.ExpansionOffset)); err == nil {
		c.Expansion = &v
	} else {
		warns = append(warns, "client expansion read failed")
	}

	if addr, err := r.namedGlobalAddr("LegacyGraphics", sess); err != nil {
		warns = append(warns, "client LegacyGraphics global unavailable")
	} else if v, err := r.readU8(addr); err == nil {
		b := v != 0
		c.LegacyGraphics = &b
	} else {
		warns = append(warns, "client legacy graphics read failed")
	}

	// Menu flag bytes: relative to UIArrayBase when configured; otherwise UI minus MapShown offset.
	menuBase, menuErr := r.menuBaseAddr(sess)
	if menuErr != nil {
		warns = append(warns, "client menu base unavailable")
	} else if buf, err := r.read(menuBase, int(r.p.Client.MenuBufferSize)); err == nil {
		for name, off := range r.p.Client.Menus {
			if uint64(off) < uint64(len(buf)) {
				c.Menus[name] = buf[off] != 0
			}
		}
	} else {
		warns = append(warns, "client menu flags read failed")
	}

	// Hover struct: flag u16, unitType u32, unitID u32 at configured offsets.
	if addr, err := r.namedGlobalAddr("Hover", sess); err != nil {
		warns = append(warns, "client Hover global unavailable")
	} else if buf, err := r.read(addr, r.p.Client.HoverReadSize); err == nil {
		cl := r.p.Client
		flag := binary.LittleEndian.Uint16(buf[uint64(cl.HoverFlagOffset):])
		if flag != 0 {
			c.Hover.IsHovered = true
			c.Hover.UnitType = binary.LittleEndian.Uint32(buf[uint64(cl.HoverTypeOffset):])
			c.Hover.UnitID = binary.LittleEndian.Uint32(buf[uint64(cl.HoverIDOffset):])
		}
	} else {
		warns = append(warns, "client hover read failed")
	}

	return c, warns
}

func (r *Reader) namedGlobalAddr(name string, sess *snapshotSession) (uint64, error) {
	g, err := r.p.Global(name)
	if err != nil {
		return 0, err
	}
	return r.globalAddr(g, sess)
}

func (r *Reader) menuBaseAddr(sess *snapshotSession) (uint64, error) {
	if g, ok := r.p.Globals["UIArrayBase"]; ok && g.Available() {
		return r.globalAddr(g, sess)
	}
	g, err := r.p.Global("UI")
	if err != nil || !g.Available() {
		return 0, errors.New("menu base global missing")
	}
	uiAddr, err := r.globalAddr(g, sess)
	if err != nil {
		return 0, err
	}
	// MapShown byte sits inside the UI array at its configured menu offset.
	if mapOff, ok := r.p.Client.Menus["MapShown"]; ok {
		if uint64(mapOff) > uiAddr {
			return 0, errors.New("menu base underflow")
		}
		return uiAddr - uint64(mapOff), nil
	}
	return uiAddr, nil
}
