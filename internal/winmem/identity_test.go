package winmem

import (
	"encoding/binary"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func testModuleEntry(name, path string, base uintptr, size uint32) windows.ModuleEntry32 {
	var e windows.ModuleEntry32
	copy(e.Module[:], windows.StringToUTF16(name))
	copy(e.ExePath[:], windows.StringToUTF16(path))
	e.ModBaseAddr = base
	e.ModBaseSize = size
	return e
}

func TestSelectModuleEntryPathAndSize(t *testing.T) {
	entries := []windows.ModuleEntry32{
		testModuleEntry("D2R.exe", `C:\Games\ Diablo II Resurrected \D2R.exe`, 0x10000, 0x400000),
		testModuleEntry("other.dll", `C:\Games\other.dll`, 0x20000, 0x2000),
	}

	base, size, path, err := selectModuleEntry(entries, "d2r.EXE")
	if err != nil {
		t.Fatalf("selectModuleEntry: %v", err)
	}
	if base != 0x10000 || size != 0x400000 || path != `C:\Games\ Diablo II Resurrected \D2R.exe` {
		t.Fatalf("unexpected module identity: %#x %#x %q", base, size, path)
	}

	base, _, _, err = selectModuleEntry(entries, "")
	if err != nil || base != 0x10000 {
		t.Fatalf("empty module name must select first module: base=%#x err=%v", base, err)
	}
	if _, _, _, err := selectModuleEntry(entries, "missing.dll"); err == nil {
		t.Fatal("missing module must fail explicitly")
	}
	for name, entry := range map[string]windows.ModuleEntry32{
		"zero base":  testModuleEntry("D2R.exe", `C:\D2R.exe`, 0, 10),
		"zero size":  testModuleEntry("D2R.exe", `C:\D2R.exe`, 1, 0),
		"empty path": testModuleEntry("D2R.exe", "", 1, 10),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := selectModuleEntry([]windows.ModuleEntry32{entry}, "D2R.exe"); err == nil {
				t.Fatal("invalid module metadata must fail")
			}
		})
	}
}

func versionBytesFromUTF16(s string) []byte {
	u := windows.StringToUTF16(s)
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return b
}

func translationBytes(pairs ...[2]uint16) []byte {
	b := make([]byte, len(pairs)*4)
	for i, pair := range pairs {
		binary.LittleEndian.PutUint16(b[i*4:], pair[0])
		binary.LittleEndian.PutUint16(b[i*4+2:], pair[1])
	}
	return b
}

func fakeVersionAPI(t *testing.T, translations []byte, stringsBySubBlock map[string][]byte, queryErr error) (versionAPI, *[]string) {
	t.Helper()
	var queried []string
	return versionAPI{
		size: func(path string, handle *windows.Handle) (uint32, error) {
			if path == "" {
				return 0, errors.New("empty path")
			}
			return 4096, nil
		},
		info: func(path string, handle uint32, bufSize uint32, block unsafe.Pointer) error {
			if block == nil || bufSize != 4096 {
				return errors.New("bad version buffer")
			}
			return nil
		},
		query: func(block unsafe.Pointer, subBlock string, out unsafe.Pointer, size *uint32) error {
			queried = append(queried, subBlock)
			if queryErr != nil {
				return queryErr
			}
			var data []byte
			if subBlock == `\VarFileInfo\Translation` {
				data = translations
			} else {
				var ok bool
				data, ok = stringsBySubBlock[subBlock]
				if !ok {
					return windows.ERROR_RESOURCE_NAME_NOT_FOUND
				}
			}
			if len(data) == 0 {
				*(*unsafe.Pointer)(out) = nil
				*size = 0
				return nil
			}
			raw := unsafe.Slice((*byte)(block), 4096)
			const valueOffset = 1024
			if len(data) > len(raw)-valueOffset {
				return errors.New("fake version value exceeds buffer")
			}
			copy(raw[valueOffset:], data)
			*(*unsafe.Pointer)(out) = unsafe.Pointer(&raw[valueOffset])
			*size = uint32(len(data))
			return nil
		},
	}, &queried
}

func TestReadFileVersionExactStringFileInfo(t *testing.T) {
	api, queried := fakeVersionAPI(t, translationBytes([2]uint16{0x0409, 0x04b0}), map[string][]byte{
		`\StringFileInfo\040904b0\FileVersion`: versionBytesFromUTF16("3.2.90123.456"),
	}, nil)
	got, err := readFileVersion(`C:\Games\D2R.exe`, api)
	if err != nil {
		t.Fatalf("readFileVersion: %v", err)
	}
	if got != "3.2.90123.456" {
		t.Fatalf("FileVersion = %q", got)
	}
	wantQueried := []string{`\VarFileInfo\Translation`, `\StringFileInfo\040904b0\FileVersion`}
	if !reflect.DeepEqual(*queried, wantQueried) {
		t.Fatalf("queried subblocks = %v, want %v", *queried, wantQueried)
	}
}

func TestReadFileVersionDoesNotTruncateOddReportedLength(t *testing.T) {
	api, _ := fakeVersionAPI(t, translationBytes([2]uint16{0x0409, 0x04b0}), map[string][]byte{
		`\StringFileInfo\040904b0\FileVersion`: versionBytesFromUTF16("3.4.95041"),
	}, nil)
	query := api.query
	api.query = func(block unsafe.Pointer, subBlock string, out unsafe.Pointer, size *uint32) error {
		if err := query(block, subBlock, out, size); err != nil {
			return err
		}
		if subBlock == `\StringFileInfo\040904b0\FileVersion` {
			*size = 11 // D2R can report a length that is not the UTF-16 byte count.
		}
		return nil
	}
	got, err := readFileVersion(`C:\Games\D2R.exe`, api)
	if err != nil {
		t.Fatal(err)
	}
	if got != "3.4.95041" {
		t.Fatalf("FileVersion = %q, want full untruncated version", got)
	}
}

func TestReadFileVersionExplicitErrors(t *testing.T) {
	t.Run("translation API error", func(t *testing.T) {
		api, _ := fakeVersionAPI(t, nil, nil, errors.New("VerQueryValue failed"))
		if _, err := readFileVersion(`C:\D2R.exe`, api); err == nil || !strings.Contains(err.Error(), "VerQueryValue") {
			t.Fatalf("expected explicit VerQueryValue error, got %v", err)
		}
	})
	t.Run("missing translation", func(t *testing.T) {
		api, _ := fakeVersionAPI(t, nil, map[string][]byte{}, nil)
		if _, err := readFileVersion(`C:\D2R.exe`, api); err == nil {
			t.Fatal("missing translation must error")
		}
	})
	t.Run("malformed translation", func(t *testing.T) {
		api, _ := fakeVersionAPI(t, []byte{1, 2, 3}, map[string][]byte{}, nil)
		if _, err := readFileVersion(`C:\D2R.exe`, api); err == nil {
			t.Fatal("malformed translation must error")
		}
	})
	t.Run("missing StringFileInfo version", func(t *testing.T) {
		api, _ := fakeVersionAPI(t, translationBytes([2]uint16{0x0409, 0x04b0}), map[string][]byte{}, nil)
		if _, err := readFileVersion(`C:\D2R.exe`, api); err == nil {
			t.Fatal("missing FileVersion string must error")
		}
	})
	t.Run("empty FileVersion string", func(t *testing.T) {
		api, _ := fakeVersionAPI(t, translationBytes([2]uint16{0x0409, 0x04b0}), map[string][]byte{
			`\StringFileInfo\040904b0\FileVersion`: versionBytesFromUTF16(""),
		}, nil)
		if _, err := readFileVersion(`C:\D2R.exe`, api); err == nil {
			t.Fatal("empty FileVersion must error")
		}
	})
	t.Run("zero version buffer size", func(t *testing.T) {
		api, _ := fakeVersionAPI(t, nil, nil, nil)
		api.size = func(string, *windows.Handle) (uint32, error) { return 0, nil }
		if _, err := readFileVersion(`C:\D2R.exe`, api); err == nil {
			t.Fatal("zero version size must error")
		}
	})
}

func TestQueryProcessIdentityAccessAndClosesHandles(t *testing.T) {
	entries := []windows.ModuleEntry32{
		testModuleEntry("D2R.exe", `C:\Games\D2R.exe`, 0x400000, 0x1234000),
	}
	closed := []windows.Handle{}
	versionAPI, _ := fakeVersionAPI(t, translationBytes([2]uint16{0x0409, 0x04b0}), map[string][]byte{
		`\StringFileInfo\040904b0\FileVersion`: versionBytesFromUTF16("3.1.70001.2"),
	}, nil)
	deps := identityDeps{
		openProcess: func(access uint32, inherit bool, pid uint32) (windows.Handle, error) {
			if access != windows.PROCESS_VM_READ|windows.PROCESS_QUERY_LIMITED_INFORMATION {
				t.Fatalf("unexpected access mask %#x", access)
			}
			if inherit || pid != 77 {
				t.Fatalf("inherit=%v pid=%d", inherit, pid)
			}
			return windows.Handle(0x501), nil
		},
		closeHandle: func(h windows.Handle) error {
			closed = append(closed, h)
			return nil
		},
		moduleSnapshot: func(pid uint32) (windows.Handle, error) {
			if pid != 77 {
				t.Fatalf("snapshot pid = %d", pid)
			}
			return windows.Handle(0x502), nil
		},
		moduleFirst: func(snap windows.Handle, me *windows.ModuleEntry32) error {
			if snap != windows.Handle(0x502) {
				t.Fatalf("snapshot handle = %x", snap)
			}
			*me = entries[0]
			return nil
		},
		moduleNext: func(windows.Handle, *windows.ModuleEntry32) error {
			return windows.ERROR_NO_MORE_FILES
		},
		version: versionAPI,
	}

	got, err := queryProcessIdentityWithDeps(77, "d2r.exe", deps)
	if err != nil {
		t.Fatalf("queryProcessIdentityWithDeps: %v", err)
	}
	want := ProcessIdentity{PID: 77, SizeOfImage: 0x1234000, FileVersion: "3.1.70001.2", ModulePath: `C:\Games\D2R.exe`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("identity = %+v, want %+v", got, want)
	}
	if len(closed) != 2 {
		t.Fatalf("expected process and snapshot handles closed before return, closed=%v", closed)
	}
	seen := map[windows.Handle]bool{closed[0]: true, closed[1]: true}
	if !seen[windows.Handle(0x501)] || !seen[windows.Handle(0x502)] {
		t.Fatalf("unexpected closed handles %v", closed)
	}
}

func TestQueryProcessIdentityClosesHandlesOnFailure(t *testing.T) {
	for _, failAt := range []string{"module", "version"} {
		t.Run(failAt, func(t *testing.T) {
			closed := map[windows.Handle]bool{}
			versionAPI, _ := fakeVersionAPI(t, translationBytes([2]uint16{1, 2}), nil, errors.New("version failure"))
			if failAt == "module" {
				versionAPI, _ = fakeVersionAPI(t, nil, nil, nil)
			}
			deps := identityDeps{
				openProcess: func(uint32, bool, uint32) (windows.Handle, error) { return windows.Handle(0x601), nil },
				closeHandle: func(h windows.Handle) error { closed[h] = true; return nil },
				moduleSnapshot: func(uint32) (windows.Handle, error) {
					if failAt == "module" {
						return 0, errors.New("snapshot failed")
					}
					return windows.Handle(0x602), nil
				},
				moduleFirst: func(_ windows.Handle, me *windows.ModuleEntry32) error {
					*me = testModuleEntry("D2R.exe", `C:\D2R.exe`, 1, 2)
					return nil
				},
				moduleNext: func(windows.Handle, *windows.ModuleEntry32) error { return windows.ERROR_NO_MORE_FILES },
				version:    versionAPI,
			}
			got, err := queryProcessIdentityWithDeps(77, "D2R.exe", deps)
			if err == nil || got != (ProcessIdentity{}) {
				t.Fatalf("expected explicit failure, got %+v %v", got, err)
			}
			if !closed[windows.Handle(0x601)] {
				t.Fatal("process handle not closed before return")
			}
			if failAt == "version" && !closed[windows.Handle(0x602)] {
				t.Fatal("module snapshot handle not closed before return")
			}
		})
	}
	if _, err := QueryProcessIdentity(0, "D2R.exe"); err == nil {
		t.Fatal("QueryProcessIdentity pid 0 must fail")
	}
}

func TestFindProcessIdentitiesQueriesEachPIDOnceEnumeration(t *testing.T) {
	findCalls := 0
	var queried []uint32
	got, err := findProcessIdentitiesWith(
		"d2r.exe", "D2R.exe",
		func(name string) ([]uint32, error) {
			findCalls++
			if name != "d2r.exe" {
				t.Fatalf("process name = %q", name)
			}
			return []uint32{11, 12, 13}, nil
		},
		func(pid uint32, moduleName string) (ProcessIdentity, error) {
			queried = append(queried, pid)
			if moduleName != "D2R.exe" {
				t.Fatalf("module name = %q", moduleName)
			}
			return ProcessIdentity{PID: pid, SizeOfImage: uint32(pid), FileVersion: "1.2.3", ModulePath: `C:\D2R.exe`}, nil
		},
	)
	if err != nil {
		t.Fatalf("findProcessIdentitiesWith: %v", err)
	}
	if findCalls != 1 || !reflect.DeepEqual(queried, []uint32{11, 12, 13}) {
		t.Fatalf("findCalls=%d queried=%v", findCalls, queried)
	}
	if len(got) != 3 || got[2].PID != 13 {
		t.Fatalf("unexpected identities: %+v", got)
	}

	wantErr := errors.New("pid 12 denied")
	_, err = findProcessIdentitiesWith("D2R.exe", "D2R.exe",
		func(string) ([]uint32, error) { return []uint32{11, 12}, nil },
		func(pid uint32, _ string) (ProcessIdentity, error) {
			if pid == 12 {
				return ProcessIdentity{}, wantErr
			}
			return ProcessIdentity{PID: pid}, nil
		},
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("per-PID failure must be returned explicitly, got %v", err)
	}

	if _, err := FindProcessIdentities("  ", "D2R.exe"); err == nil {
		t.Fatal("FindProcessIdentities blank process name must fail")
	}
}

func TestQueryProcessIdentityRealSystemModule(t *testing.T) {
	pid := uint32(os.Getpid())
	id, err := QueryProcessIdentity(pid, "kernel32.dll")
	if err != nil {
		t.Fatalf("QueryProcessIdentity current kernel32.dll: %v", err)
	}
	if id.PID != pid || id.SizeOfImage == 0 || id.ModulePath == "" || id.FileVersion == "" {
		t.Fatalf("incomplete real identity: %+v", id)
	}
	if !strings.HasSuffix(strings.ToLower(id.ModulePath), `\kernel32.dll`) {
		t.Fatalf("unexpected kernel32 path %q", id.ModulePath)
	}
}

func TestLiveD2RProcessIdentity(t *testing.T) {
	if os.Getenv("D2RRADAR_LIVE_IDENTITY") != "1" {
		t.Skip("set D2RRADAR_LIVE_IDENTITY=1 to query running D2R.exe processes")
	}
	identities, err := FindProcessIdentities("D2R.exe", "D2R.exe")
	if err != nil {
		t.Fatalf("FindProcessIdentities live: %v", err)
	}
	if len(identities) == 0 {
		t.Fatal("no live identities returned")
	}
	for _, id := range identities {
		if id.PID == 0 || id.SizeOfImage == 0 || id.ModulePath == "" || id.FileVersion == "" {
			t.Fatalf("incomplete live identity: %+v", id)
		}
		if id.FileVersion != "3.4.95041" && id.FileVersion != "3.4.95032" {
			t.Fatalf("unexpected or truncated D2R FileVersion %q", id.FileVersion)
		}
		t.Logf("D2R identity: PID=%d SizeOfImage=%#x FileVersion=%s ModulePath=%s", id.PID, id.SizeOfImage, id.FileVersion, id.ModulePath)
	}
}
