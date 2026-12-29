//go:build !windows

package shellop

import "errors"

var ErrUnsupportedPlatform = errors.New("shellop: SendToTrash is only supported on Windows")

func SendToTrash(paths []string) error {
	return ErrUnsupportedPlatform
}
