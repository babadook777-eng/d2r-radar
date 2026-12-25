package winmem

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestOpenCurrentByPIDAndNameAndExactReads(t *testing.T) {
	pid := uint32(os.Getpid())
	p, err := OpenPID(pid, "")
	if err != nil {
		t.Fatalf("OpenPID current: %v", err)
	}
	defer p.Close()
	if p.Base() == 0 || p.Size() == 0 || p.PID() != pid {
		t.Fatalf("bad module info: base=%#x size=%#x pid=%d", p.Base(), p.Size(), p.PID())
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exeName := filepath.Base(exe)
	pn, err := OpenName(strings.ToUpper(exeName), "")
	if err != nil {
		t.Fatalf("OpenName case-insensitive %s: %v", exeName, err)
	}
	pn.Close()

	foundPID, err := FindPID(exeName)
	if err != nil || foundPID != pid {
		t.Fatalf("FindPID = %d, %v (want %d)", foundPID, err, pid)
	}
	if _, err := FindPID("definitely-not-a-real-d2rradar-proc.exe"); err == nil {
		t.Fatal("expected error for missing process name")
	}

	// Exact local buffer read.
	buf := make([]byte, 256)
	for i := range buf {
		buf[i] = byte(i*7 + 3)
	}
	addr := uintptr(unsafe.Pointer(&buf[0]))
	got := make([]byte, len(buf))
	if err := p.Read(addr, got); err != nil || !bytes.Equal(got, buf) {
		t.Fatalf("exact Read mismatch: %v", err)
	}
	rs, err := p.ReadSize(addr, len(buf))
	if err != nil || !bytes.Equal(rs, buf) {
		t.Fatalf("ReadSize mismatch: %v", err)
	}
	v64, err := p.ReadUint64(addr)
	if err != nil {
		t.Fatal(err)
	}
	want64 := uint64(buf[0]) | uint64(buf[1])<<8 | uint64(buf[2])<<16 | uint64(buf[3])<<24 |
		uint64(buf[4])<<32 | uint64(buf[5])<<40 | uint64(buf[6])<<48 | uint64(buf[7])<<56
	if v64 != want64 {
		t.Fatalf("ReadUint64 = %#x want %#x", v64, want64)
	}
	if v8, err := p.ReadUint8(addr + 3); err != nil || v8 != buf[3] {
		t.Fatalf("ReadUint8: %x %v", v8, err)
	}
	if v32, err := p.ReadUint32(addr); err != nil || v32 != uint32(want64&0xffffffff) {
		t.Fatalf("ReadUint32: %x %v", v32, err)
	}

	// Size zero and negative.
	z, err := p.ReadSize(addr, 0)
	if err != nil || z == nil || len(z) != 0 {
		t.Fatalf("size 0 read: %#v %v", z, err)
	}
	if err := p.Read(addr, nil); err != nil {
		t.Fatalf("Read empty buffer: %v", err)
	}
	if _, err := p.ReadSize(addr, -5); err == nil {
		t.Fatal("negative size must error")
	}
	// Overflowing address range.
	if err := p.Read(^uintptr(0)-3, make([]byte, 16)); err == nil {
		t.Fatal("wrapping address range must error")
	}

	// Partial read across a decommitted page boundary must error and return no data.
	const page = 0x1000
	base, err := windows.VirtualAlloc(0, 2*page, windows.MEM_RESERVE|windows.MEM_COMMIT, windows.PAGE_READWRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.VirtualFree(base, 0, windows.MEM_RELEASE)
	if err := windows.VirtualFree(base+page, page, windows.MEM_DECOMMIT); err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, page+64)
	err = p.Read(base, dst)
	if err == nil {
		t.Fatal("partial read must return error")
	}
	partial, err := p.ReadSize(base, page+64)
	if err == nil || partial != nil {
		t.Fatalf("partial ReadSize must return nil+error, got len=%d err=%v", len(partial), err)
	}
}

func TestBoundedCStringAndClosedProcess(t *testing.T) {
	p, err := OpenPID(uint32(os.Getpid()), "")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	sbuf := append([]byte("Hello D2R"), make([]byte, 64)...)
	addr := uintptr(unsafe.Pointer(&sbuf[0]))
	s, err := p.ReadCString(addr, 32)
	if err != nil || s != "Hello D2R" {
		t.Fatalf("ReadCString = %q, %v", s, err)
	}
	if _, err := p.ReadCString(addr+5, 4); err == nil {
		t.Fatal("unterminated string within bound must error")
	}
	if _, err := p.ReadCString(addr, 0); err == nil {
		t.Fatal("maxLen 0 must error")
	}
	if _, err := p.ReadCString(0, 16); err == nil {
		t.Fatal("null pointer string must error")
	}

	cp, err := OpenPID(uint32(os.Getpid()), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cp.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cp.Close(); err != nil {
		t.Fatalf("double Close should be safe: %v", err)
	}
	if _, err := cp.ReadSize(addr, 8); err == nil {
		t.Fatal("read on closed process must error")
	}
	if _, err := OpenPID(0, ""); err == nil {
		t.Fatal("OpenPID(0) must error")
	}
}

func TestMatchProcessPIDsHelper(t *testing.T) {
	mk := func(name string, pid uint32) windows.ProcessEntry32 {
		var e windows.ProcessEntry32
		e.ProcessID = pid
		copy(e.ExeFile[:], windows.StringToUTF16(name))
		return e
	}
	entries := []windows.ProcessEntry32{
		mk("D2R.exe", 101),
		mk("other.exe", 102),
		mk("d2r.EXE", 103),
		mk("D2R.exe", 104),
	}
	got := matchProcessPIDs(entries, "d2r.exe")
	want := []uint32{101, 103, 104}
	if len(got) != len(want) {
		t.Fatalf("matchProcessPIDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("matchProcessPIDs = %v, want %v", got, want)
		}
	}
	if got := matchProcessPIDs(entries, "missing.exe"); len(got) != 0 {
		t.Fatalf("expected empty matches, got %v", got)
	}
	if got := matchProcessPIDs(nil, "D2R.exe"); len(got) != 0 {
		t.Fatalf("expected nil entries to yield no matches, got %v", got)
	}
}

func TestMissingProcessErrorsAreSentinel(t *testing.T) {
	const missing = "definitely-not-a-real-d2rradar-proc.exe"
	if _, err := FindPID(missing); !errors.Is(err, ErrProcessNotFound) {
		t.Fatalf("FindPID error = %v, want ErrProcessNotFound", err)
	}
	if _, err := FindPIDs(missing); !errors.Is(err, ErrProcessNotFound) {
		t.Fatalf("FindPIDs error = %v, want ErrProcessNotFound", err)
	}
}

func TestFindPIDsEnumeration(t *testing.T) {
	if _, err := FindPIDs("   "); err == nil {
		t.Fatal("FindPIDs empty name must error")
	}
	if _, err := FindPIDs("definitely-not-a-real-d2rradar-proc.exe"); err == nil {
		t.Fatal("FindPIDs missing name must error")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exeName := filepath.Base(exe)
	pids, err := FindPIDs(strings.ToUpper(exeName))
	if err != nil {
		t.Fatalf("FindPIDs(%s): %v", exeName, err)
	}
	self := uint32(os.Getpid())
	seenSelf := false
	seen := map[uint32]bool{}
	for _, pid := range pids {
		if pid == 0 {
			t.Fatalf("FindPIDs returned zero pid in %v", pids)
		}
		if seen[pid] {
			t.Fatalf("FindPIDs returned duplicate pid %d in %v", pid, pids)
		}
		seen[pid] = true
		if pid == self {
			seenSelf = true
		}
	}
	if !seenSelf {
		t.Fatalf("FindPIDs(%s) = %v, missing current pid %d", exeName, pids, self)
	}
	first, err := FindPID(exeName)
	if err != nil {
		t.Fatalf("FindPID: %v", err)
	}
	if !seen[first] {
		t.Fatalf("FindPID returned %d not present in FindPIDs %v", first, pids)
	}
}
