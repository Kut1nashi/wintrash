//go:build windows

package shellop

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	foDelete = 0x0003

	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400

	trashFlags = fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI
)

var (
	shell32              = syscall.NewLazyDLL("shell32.dll")
	procSHFileOperationW = shell32.NewProc("SHFileOperationW")
)

// shFileOpStructW matches the Win32 SHFILEOPSTRUCTW layout on 64-bit Windows (56 bytes).
type shFileOpStructW struct {
	Hwnd                  uintptr
	WFunc                 uint32
	_                     uint32 // explicit padding for 64-bit alignment
	PFrom                 *uint16
	PTo                   *uint16
	FFlags                uint16
	_                     uint16 // explicit padding for 4-byte alignment of FAnyOperationsAborted
	FAnyOperationsAborted int32
	HNameMappings         uintptr
	LpszProgressTitle     *uint16
}

// encodeDoubleNullUTF16 encodes paths as a single double-null-terminated UTF-16LE buffer.
func encodeDoubleNullUTF16(paths []string) ([]uint16, error) {
	var buf []uint16
	for _, p := range paths {
		if p == "" {
			continue
		}
		u, err := syscall.UTF16FromString(p)
		if err != nil {
			return nil, fmt.Errorf("encode path %q as UTF-16: %w", p, err)
		}
		buf = append(buf, u...)
	}
	if len(buf) == 0 {
		return nil, errors.New("shellop: no valid paths provided")
	}
	buf = append(buf, 0) // second trailing NUL
	return buf, nil
}

// SendToTrash moves the given paths to the Windows Recycle Bin using SHFileOperationW.
func SendToTrash(paths []string) error {
	if len(paths) == 0 {
		return errors.New("shellop: no paths provided")
	}

	absPaths := make([]string, 0, len(paths))
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return fmt.Errorf("resolve absolute path for %q: %w", p, err)
		}
		absPaths = append(absPaths, filepath.Clean(abs))
	}

	fromBuf, err := encodeDoubleNullUTF16(absPaths)
	if err != nil {
		return err
	}

	op := shFileOpStructW{
		WFunc:  foDelete,
		PFrom:  &fromBuf[0],
		FFlags: trashFlags,
	}

	ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(fromBuf)
	runtime.KeepAlive(&op)

	if ret != 0 {
		return fmt.Errorf("SHFileOperationW failed with code 0x%x", ret)
	}
	if op.FAnyOperationsAborted != 0 {
		return errors.New("SHFileOperationW reported operation aborted")
	}
	return nil
}
