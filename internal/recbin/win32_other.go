//go:build !windows

package recbin

import "errors"

var ErrUnsupportedPlatform = errors.New("recbin: Windows-only operation")

func CurrentUserSID() (string, error) {
	return "", ErrUnsupportedPlatform
}

func FixedDrives() ([]string, error) {
	return nil, ErrUnsupportedPlatform
}
