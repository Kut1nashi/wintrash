//go:build windows

package recbin

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	tokenQuery       = 0x0008
	tokenUserInfo    = 1
	driveFixed       = 3
	errInsuffBuffer  = syscall.Errno(122)
)

var (
	advapi32                   = syscall.NewLazyDLL("advapi32.dll")
	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcessToken       = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation    = advapi32.NewProc("GetTokenInformation")
	procConvertSidToStringSidW = advapi32.NewProc("ConvertSidToStringSidW")
	procGetCurrentProcess      = kernel32.NewProc("GetCurrentProcess")
	procCloseHandle            = kernel32.NewProc("CloseHandle")
	procLocalFree              = kernel32.NewProc("LocalFree")
	procGetLogicalDriveStrings = kernel32.NewProc("GetLogicalDriveStringsW")
	procGetDriveTypeW          = kernel32.NewProc("GetDriveTypeW")
)

type sidAndAttributes struct {
	Sid        uintptr
	Attributes uint32
}

type tokenUser struct {
	User sidAndAttributes
}

// CurrentUserSID returns the current Windows user's SID string (e.g. "S-1-5-21-...").
func CurrentUserSID() (string, error) {
	proc, _, _ := procGetCurrentProcess.Call()
	var token uintptr
	r1, _, err := procOpenProcessToken.Call(proc, tokenQuery, uintptr(unsafe.Pointer(&token)))
	if r1 == 0 {
		return "", fmt.Errorf("OpenProcessToken: %w", err)
	}
	defer procCloseHandle.Call(token)

	var needed uint32
	_, _, callErr := procGetTokenInformation.Call(
		token,
		tokenUserInfo,
		0,
		0,
		uintptr(unsafe.Pointer(&needed)),
	)
	if !errors.Is(callErr, errInsuffBuffer) && needed == 0 {
		return "", fmt.Errorf("GetTokenInformation (size): %w", callErr)
	}

	buf := make([]byte, needed)
	r1, _, err = procGetTokenInformation.Call(
		token,
		tokenUserInfo,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(needed),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r1 == 0 {
		runtime.KeepAlive(buf)
		return "", fmt.Errorf("GetTokenInformation: %w", err)
	}

	tu := (*tokenUser)(unsafe.Pointer(&buf[0]))
	var strPtr *uint16
	r1, _, err = procConvertSidToStringSidW.Call(tu.User.Sid, uintptr(unsafe.Pointer(&strPtr)))
	runtime.KeepAlive(buf)
	if r1 == 0 {
		return "", fmt.Errorf("ConvertSidToStringSidW: %w", err)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(strPtr)))

	sid := utf16PtrToString(strPtr)
	runtime.KeepAlive(&token)
	return sid, nil
}

// FixedDrives returns all fixed logical drive roots on Windows (e.g. []string{"C:\\", "D:\\"}).
func FixedDrives() ([]string, error) {
	const bufLen = 512
	buf := make([]uint16, bufLen)
	n, _, err := procGetLogicalDriveStrings.Call(uintptr(bufLen), uintptr(unsafe.Pointer(&buf[0])))
	if n == 0 {
		runtime.KeepAlive(buf)
		return nil, fmt.Errorf("GetLogicalDriveStringsW: %w", err)
	}
	if int(n) >= bufLen {
		buf = make([]uint16, n+1)
		n, _, err = procGetLogicalDriveStrings.Call(uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
		if n == 0 {
			runtime.KeepAlive(buf)
			return nil, fmt.Errorf("GetLogicalDriveStringsW (retry): %w", err)
		}
	}

	var drives []string
	start := 0
	for start < int(n) {
		end := start
		for end < int(n) && buf[end] != 0 {
			end++
		}
		if end == start {
			break
		}
		drivePtr := &buf[start]
		driveType, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(drivePtr)))
		if driveType == driveFixed {
			drives = append(drives, syscall.UTF16ToString(buf[start:end]))
		}
		start = end + 1
	}
	runtime.KeepAlive(buf)
	return drives, nil
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	const maxLen = 1024
	slice := unsafe.Slice(p, maxLen)
	for i, c := range slice {
		if c == 0 {
			return syscall.UTF16ToString(slice[:i])
		}
	}
	return syscall.UTF16ToString(slice)
}
