package winmem

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessAccess is the exact minimal access mask used by d2rradar: read-only VM
// plus limited query. Never add PROCESS_VM_WRITE, PROCESS_VM_OPERATION or terminate rights.
const ProcessAccess = windows.PROCESS_VM_READ | windows.PROCESS_QUERY_LIMITED_INFORMATION

// ErrProcessNotFound is returned when no running process matches the requested name.
var ErrProcessNotFound = errors.New("process not found")

// Process is a read-only handle to a target process and its main module.
type Process struct {
	mu     sync.Mutex
	handle windows.Handle
	pid    uint32
	base   uintptr
	size   uint32
	closed bool
}

// FindPID returns the PID of the first running process whose executable name
// matches processName case-insensitively.
func FindPID(processName string) (uint32, error) {
	if strings.TrimSpace(processName) == "" {
		return 0, errors.New("process name is empty")
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, fmt.Errorf("process snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return 0, fmt.Errorf("no running processes: %w", err)
	}
	for {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), processName) {
			return pe.ProcessID, nil
		}
		err := windows.Process32Next(snap, &pe)
		if err != nil {
			break
		}
	}
	return 0, fmt.Errorf("%w: %q", ErrProcessNotFound, processName)
}

// FindPIDs returns the PIDs of all running processes whose executable name
// matches processName case-insensitively, in snapshot enumeration order.
func FindPIDs(processName string) ([]uint32, error) {
	if strings.TrimSpace(processName) == "" {
		return nil, errors.New("process name is empty")
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("process snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)

	entries := []windows.ProcessEntry32{}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil, fmt.Errorf("no running processes: %w", err)
	}
	for {
		entries = append(entries, pe)
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	pids := matchProcessPIDs(entries, processName)
	if len(pids) == 0 {
		return nil, fmt.Errorf("%w: %q", ErrProcessNotFound, processName)
	}
	return pids, nil
}

// matchProcessPIDs filters process entries case-insensitively by executable name,
// preserving enumeration order. Pure helper for enumeration matching logic.
func matchProcessPIDs(entries []windows.ProcessEntry32, processName string) []uint32 {
	pids := []uint32{}
	for _, e := range entries {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), processName) {
			pids = append(pids, e.ProcessID)
		}
	}
	return pids
}

// OpenPID opens pid with read-only/query access and locates its module base and SizeOfImage.
// Empty moduleName selects the process executable module (first module).
func OpenPID(pid uint32, moduleName string) (*Process, error) {
	if pid == 0 {
		return nil, errors.New("pid must be nonzero")
	}
	h, err := windows.OpenProcess(ProcessAccess, false, pid)
	if err != nil {
		return nil, fmt.Errorf("OpenProcess(pid=%d) failed: %w", pid, err)
	}
	p := &Process{handle: h, pid: pid}
	base, size, err := moduleBaseSize(pid, moduleName)
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	p.base, p.size = base, size
	return p, nil
}

// OpenName finds processName case-insensitively and opens it by PID.
func OpenName(processName string, moduleName string) (*Process, error) {
	if moduleName == "" {
		moduleName = processName
	}
	pid, err := FindPID(processName)
	if err != nil {
		return nil, err
	}
	return OpenPID(pid, moduleName)
}

func moduleBaseSize(pid uint32, moduleName string) (uintptr, uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
	if err != nil {
		return 0, 0, fmt.Errorf("module snapshot(pid=%d): %w", pid, err)
	}
	defer windows.CloseHandle(snap)

	var me windows.ModuleEntry32
	me.Size = uint32(unsafe.Sizeof(me))
	if err := windows.Module32First(snap, &me); err != nil {
		return 0, 0, fmt.Errorf("Module32First(pid=%d): %w", pid, err)
	}
	var firstBase uintptr
	var firstSize uint32
	for {
		if firstBase == 0 {
			firstBase, firstSize = me.ModBaseAddr, me.ModBaseSize
		}
		if moduleName == "" || strings.EqualFold(windows.UTF16ToString(me.Module[:]), moduleName) {
			if me.ModBaseAddr == 0 || me.ModBaseSize == 0 {
				return 0, 0, fmt.Errorf("module %q has empty base/size", moduleName)
			}
			return me.ModBaseAddr, me.ModBaseSize, nil
		}
		if err := windows.Module32Next(snap, &me); err != nil {
			break
		}
	}
	if moduleName == "" && firstBase != 0 {
		return firstBase, firstSize, nil
	}
	return 0, 0, fmt.Errorf("module %q not found in pid %d", moduleName, pid)
}

// Base returns the module base address.
func (p *Process) Base() uintptr {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.base
}

// Size returns the module SizeOfImage reported by Toolhelp.
func (p *Process) Size() uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.size
}

// PID returns the attached process ID.
func (p *Process) PID() uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pid
}

// Close releases the process handle. Safe to call multiple times.
func (p *Process) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	if p.handle != 0 {
		err := windows.CloseHandle(p.handle)
		p.handle = 0
		return err
	}
	return nil
}
