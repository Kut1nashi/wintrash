//go:build windows

package shellop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

	driveFixed = 3
)

var (
	ErrUnsupportedTrashTarget = errors.New("shellop: target cannot be safely moved to Recycle Bin")

	shell32              = syscall.NewLazyDLL("shell32.dll")
	procSHFileOperationW = shell32.NewProc("SHFileOperationW")

	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetDriveTypeW = kernel32.NewProc("GetDriveTypeW")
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

func isUNCPath(p string) bool {
	if strings.HasPrefix(strings.ToUpper(p), `\\?\UNC\`) {
		return true
	}
	if strings.HasPrefix(p, `\\?\`) {
		return false
	}
	return strings.HasPrefix(p, `\\`)
}

func getDriveType(root string) uint32 {
	u, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	ret, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(u)))
	runtime.KeepAlive(u)
	return uint32(ret)
}

func validateTrashPath(absPath string, driveTypeFn func(string) uint32) error {
	if isUNCPath(absPath) {
		return fmt.Errorf("%w: UNC network path %s is not supported by Recycle Bin", ErrUnsupportedTrashTarget, absPath)
	}
	trimmed := absPath
	if strings.HasPrefix(trimmed, `\\?\`) {
		trimmed = trimmed[4:]
	}
	vol := filepath.VolumeName(filepath.Clean(trimmed))
	if vol == "" {
		return fmt.Errorf("%w: cannot determine drive for %s", ErrUnsupportedTrashTarget, absPath)
	}
	root := vol + `\`
	if dt := driveTypeFn(root); dt != driveFixed {
		return fmt.Errorf("%w: %s is not on a local fixed drive (drive type=%d)", ErrUnsupportedTrashTarget, absPath, dt)
	}
	return nil
}

// SendToTrash moves the given paths to the Windows Recycle Bin using SHFileOperationW.
// It refuses UNC paths and non-fixed drives upfront because SHFileOperationW with
// FOF_ALLOWUNDO may silently permanently delete items on volumes without a Recycle Bin.
func SendToTrash(paths []string) error {
	if len(paths) == 0 {
		return errors.New("shellop: no paths provided")
	}

	absPaths := make([]string, 0, len(paths))
	for _, p := range paths {
		if isUNCPath(p) {
			return fmt.Errorf("%w: UNC network path %s is not supported by Recycle Bin", ErrUnsupportedTrashTarget, p)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return fmt.Errorf("resolve absolute path for %q: %w", p, err)
		}
		cleanAbs := filepath.Clean(abs)
		if err := validateTrashPath(cleanAbs, getDriveType); err != nil {
			return err
		}
		absPaths = append(absPaths, cleanAbs)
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

	var remaining []string
	for _, p := range absPaths {
		if _, statErr := os.Lstat(p); !os.IsNotExist(statErr) {
			remaining = append(remaining, p)
		}
	}
	if len(remaining) > 0 {
		return fmt.Errorf("SHFileOperationW returned success, but source path(s) still exist (partial/unverified move): %s", strings.Join(remaining, ", "))
	}
	return nil
}
