package winmem

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessIdentity identifies a specific loaded process executable module.
type ProcessIdentity struct {
	PID         uint32
	SizeOfImage uint32
	FileVersion string
	ModulePath  string
}

type versionAPI struct {
	size  func(string, *windows.Handle) (uint32, error)
	info  func(string, uint32, uint32, unsafe.Pointer) error
	query func(unsafe.Pointer, string, unsafe.Pointer, *uint32) error
}

type identityDeps struct {
	openProcess    func(uint32, bool, uint32) (windows.Handle, error)
	closeHandle    func(windows.Handle) error
	moduleSnapshot func(uint32) (windows.Handle, error)
	moduleFirst    func(windows.Handle, *windows.ModuleEntry32) error
	moduleNext     func(windows.Handle, *windows.ModuleEntry32) error
	version        versionAPI
}

func defaultIdentityDeps() identityDeps {
	return identityDeps{
		openProcess: windows.OpenProcess,
		closeHandle: windows.CloseHandle,
		moduleSnapshot: func(pid uint32) (windows.Handle, error) {
			return windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
		},
		moduleFirst: windows.Module32First,
		moduleNext:  windows.Module32Next,
		version: versionAPI{
			size:  windows.GetFileVersionInfoSize,
			info:  windows.GetFileVersionInfo,
			query: windows.VerQueryValue,
		},
	}
}

// QueryProcessIdentity queries one process using only read-only/limited-query
// process access and Toolhelp module metadata, plus Win32 version resources for
// the module's exact StringFileInfo FileVersion value.
func QueryProcessIdentity(pid uint32, moduleName string) (ProcessIdentity, error) {
	return queryProcessIdentityWithDeps(pid, moduleName, defaultIdentityDeps())
}

func queryProcessIdentityWithDeps(pid uint32, moduleName string, deps identityDeps) (ProcessIdentity, error) {
	if pid == 0 {
		return ProcessIdentity{}, errors.New("pid must be nonzero")
	}
	h, err := deps.openProcess(ProcessAccess, false, pid)
	if err != nil {
		return ProcessIdentity{}, fmt.Errorf("OpenProcess(pid=%d) failed: %w", pid, err)
	}
	defer deps.closeHandle(h)

	_, size, modulePath, err := modulePathAndSize(pid, moduleName, deps)
	if err != nil {
		return ProcessIdentity{}, err
	}
	fileVersion, err := readFileVersion(modulePath, deps.version)
	if err != nil {
		return ProcessIdentity{}, fmt.Errorf("FileVersion for pid %d module %q: %w", pid, modulePath, err)
	}
	return ProcessIdentity{
		PID:         pid,
		SizeOfImage: size,
		FileVersion: fileVersion,
		ModulePath:  modulePath,
	}, nil
}

// FindProcessIdentities enumerates all PIDs matching processName once and then
// queries each PID's identity for moduleName. Any failed identity query fails
// the pass explicitly rather than returning partial or fabricated identities.
func FindProcessIdentities(processName string, moduleName string) ([]ProcessIdentity, error) {
	if strings.TrimSpace(processName) == "" {
		return nil, errors.New("process name is empty")
	}
	return findProcessIdentitiesWith(processName, moduleName, FindPIDs, QueryProcessIdentity)
}

func findProcessIdentitiesWith(
	processName string,
	moduleName string,
	find func(string) ([]uint32, error),
	query func(uint32, string) (ProcessIdentity, error),
) ([]ProcessIdentity, error) {
	pids, err := find(processName)
	if err != nil {
		return nil, err
	}
	identities := make([]ProcessIdentity, 0, len(pids))
	for _, pid := range pids {
		id, err := query(pid, moduleName)
		if err != nil {
			return nil, fmt.Errorf("process identity(pid=%d): %w", pid, err)
		}
		identities = append(identities, id)
	}
	return identities, nil
}

func modulePathAndSize(pid uint32, moduleName string, deps identityDeps) (uintptr, uint32, string, error) {
	snap, err := deps.moduleSnapshot(pid)
	if err != nil {
		return 0, 0, "", fmt.Errorf("module snapshot(pid=%d): %w", pid, err)
	}
	defer deps.closeHandle(snap)

	entries := []windows.ModuleEntry32{}
	var me windows.ModuleEntry32
	me.Size = uint32(unsafe.Sizeof(me))
	if err := deps.moduleFirst(snap, &me); err != nil {
		return 0, 0, "", fmt.Errorf("Module32First(pid=%d): %w", pid, err)
	}
	for {
		entries = append(entries, me)
		err := deps.moduleNext(snap, &me)
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return 0, 0, "", fmt.Errorf("Module32Next(pid=%d): %w", pid, err)
		}
		me.Size = uint32(unsafe.Sizeof(me))
	}
	base, size, path, err := selectModuleEntry(entries, moduleName)
	if err != nil {
		return 0, 0, "", fmt.Errorf("pid %d: %w", pid, err)
	}
	return base, size, path, nil
}

func selectModuleEntry(entries []windows.ModuleEntry32, moduleName string) (uintptr, uint32, string, error) {
	validate := func(e windows.ModuleEntry32) (uintptr, uint32, string, error) {
		if e.ModBaseAddr == 0 || e.ModBaseSize == 0 {
			return 0, 0, "", fmt.Errorf("module %q has empty base/size", moduleName)
		}
		path := windows.UTF16ToString(e.ExePath[:])
		if strings.TrimSpace(path) == "" {
			return 0, 0, "", fmt.Errorf("module %q has empty path", moduleName)
		}
		return e.ModBaseAddr, e.ModBaseSize, path, nil
	}
	if moduleName == "" {
		if len(entries) == 0 {
			return 0, 0, "", errors.New("process has no modules")
		}
		return validate(entries[0])
	}
	for _, e := range entries {
		if strings.EqualFold(windows.UTF16ToString(e.Module[:]), moduleName) {
			return validate(e)
		}
	}
	return 0, 0, "", fmt.Errorf("module %q not found", moduleName)
}

func readFileVersion(path string, api versionAPI) (string, error) {
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("invalid module path %q", path)
	}
	bufSize, err := api.size(path, nil)
	if err != nil {
		return "", fmt.Errorf("GetFileVersionInfoSize: %w", err)
	}
	if bufSize == 0 {
		return "", errors.New("GetFileVersionInfoSize returned zero size")
	}
	buf := make([]byte, bufSize)
	if err := api.info(path, 0, bufSize, unsafe.Pointer(&buf[0])); err != nil {
		return "", fmt.Errorf("GetFileVersionInfo: %w", err)
	}
	block := unsafe.Pointer(&buf[0])

	var translationPtr unsafe.Pointer
	var translationSize uint32
	if err := api.query(block, `\VarFileInfo\Translation`, unsafe.Pointer(&translationPtr), &translationSize); err != nil {
		return "", fmt.Errorf("query VarFileInfo Translation: %w", err)
	}
	if translationPtr == nil || translationSize == 0 || translationSize%4 != 0 {
		return "", fmt.Errorf("invalid VarFileInfo Translation size %d", translationSize)
	}
	raw := unsafe.Slice((*byte)(translationPtr), int(translationSize))
	var queryErrs []error
	for off := 0; off < len(raw); off += 4 {
		lang := binary.LittleEndian.Uint16(raw[off : off+2])
		codePage := binary.LittleEndian.Uint16(raw[off+2 : off+4])
		subBlock := fmt.Sprintf(`\StringFileInfo\%04x%04x\FileVersion`, lang, codePage)
		var valuePtr unsafe.Pointer
		var valueSize uint32
		if err := api.query(block, subBlock, unsafe.Pointer(&valuePtr), &valueSize); err != nil {
			queryErrs = append(queryErrs, fmt.Errorf("query %s: %w", subBlock, err))
			continue
		}
		value, err := stringFileInfoValue(buf, valuePtr, valueSize)
		if err != nil {
			queryErrs = append(queryErrs, fmt.Errorf("query %s: %w", subBlock, err))
			continue
		}
		return value, nil
	}
	return "", fmt.Errorf("StringFileInfo FileVersion unavailable: %w", errors.Join(queryErrs...))
}

func stringFileInfoValue(buf []byte, ptr unsafe.Pointer, size uint32) (string, error) {
	if ptr == nil || size < 2 || len(buf) == 0 {
		return "", fmt.Errorf("invalid StringFileInfo FileVersion size %d", size)
	}
	base := unsafe.Pointer(&buf[0])
	if uintptr(ptr) < uintptr(base) {
		return "", errors.New("StringFileInfo FileVersion pointer precedes version buffer")
	}
	offset := uintptr(ptr) - uintptr(base)
	if offset >= uintptr(len(buf)) || offset%2 != 0 {
		return "", errors.New("StringFileInfo FileVersion pointer is outside or unaligned in version buffer")
	}
	raw := buf[offset:]
	units := make([]uint16, 0, 16)
	terminated := false
	for i := 0; i+1 < len(raw); i += 2 {
		v := binary.LittleEndian.Uint16(raw[i:])
		if v == 0 {
			terminated = true
			break
		}
		units = append(units, v)
	}
	if !terminated {
		return "", errors.New("StringFileInfo FileVersion is not null-terminated in version buffer")
	}
	if len(units) == 0 {
		return "", errors.New("StringFileInfo FileVersion is empty")
	}
	// VerQueryValue may report characters, bytes, or an odd size. Do not derive
	// the string length from it: read complete UTF-16 units only up to the first
	// null inside the validated version-info buffer.
	return windows.UTF16ToString(units), nil
}
