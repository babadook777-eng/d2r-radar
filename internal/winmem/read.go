package winmem

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// maxSingleRead caps a single ReadProcessMemory allocation to guard against corrupt sizes.
const maxSingleRead = 64 << 20

// Read fills buf with exactly len(buf) bytes from addr. A zero-length buffer is a
// no-op. Partial reads and address wraparound return an error.
func (p *Process) Read(addr uintptr, buf []byte) error {
	if p == nil {
		return errors.New("nil process")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.handle == 0 {
		return errors.New("process handle is closed")
	}
	if len(buf) == 0 {
		return nil
	}
	n := uintptr(len(buf))
	if addr+n < addr {
		return fmt.Errorf("read range overflow: length %d", n)
	}
	var read uintptr
	err := windows.ReadProcessMemory(p.handle, addr, &buf[0], n, &read)
	if err != nil || read != n {
		if err == nil {
			err = windows.ERROR_PARTIAL_COPY
		}
		return fmt.Errorf("ReadProcessMemory read %d of %d bytes: %w", read, n, err)
	}
	return nil
}

// ReadSize reads exactly size bytes and returns their own slice. size==0 returns
// an empty non-nil slice without calling ReadProcessMemory; size<0 is rejected.
func (p *Process) ReadSize(addr uintptr, size int) ([]byte, error) {
	if size < 0 {
		return nil, fmt.Errorf("negative read size %d", size)
	}
	if size == 0 {
		return []byte{}, nil
	}
	if size > maxSingleRead {
		return nil, fmt.Errorf("read size %d exceeds max single read", size)
	}
	buf := make([]byte, size)
	if err := p.Read(addr, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (p *Process) ReadUint8(addr uintptr) (uint8, error) {
	b, err := p.ReadSize(addr, 1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (p *Process) ReadUint16(addr uintptr) (uint16, error) {
	b, err := p.ReadSize(addr, 2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

func (p *Process) ReadUint32(addr uintptr) (uint32, error) {
	b, err := p.ReadSize(addr, 4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (p *Process) ReadInt32(addr uintptr) (int32, error) {
	v, err := p.ReadUint32(addr)
	return int32(v), err
}

func (p *Process) ReadUint64(addr uintptr) (uint64, error) {
	b, err := p.ReadSize(addr, 8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

// ReadCString reads a NUL-terminated string bounded by maxLen bytes. Fails on
// null addresses, non-positive maxLen, unterminated buffers, or read errors.
func (p *Process) ReadCString(addr uintptr, maxLen int) (string, error) {
	if addr == 0 {
		return "", errors.New("null C-string pointer")
	}
	if maxLen <= 0 {
		return "", fmt.Errorf("invalid max C-string length %d", maxLen)
	}
	out := make([]byte, 0, min(maxLen, 64))
	const chunkSize = 64
	for len(out) < maxLen {
		want := min(chunkSize, maxLen-len(out))
		chunk, err := p.ReadSize(addr+uintptr(len(out)), want)
		if err != nil {
			return "", fmt.Errorf("read C-string: %w", err)
		}
		if i := bytes.IndexByte(chunk, 0); i >= 0 {
			out = append(out, chunk[:i]...)
			return string(out), nil
		}
		out = append(out, chunk...)
	}
	return "", fmt.Errorf("C-string not NUL-terminated within %d bytes", maxLen)
}
