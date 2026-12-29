package shellop

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Kut1nashi/wintrash/internal/recbin"
)

var (
	ErrPayloadMissing = errors.New("shellop: recycle bin payload file or directory does not exist")
	ErrDestExists     = errors.New("shellop: destination already exists (use --overwrite to replace)")
	ErrUnsafePath     = errors.New("shellop: refusing to delete path outside scanned Recycle Bin directory")
)

// RestoreResult describes the outcome of restoring a single Recycle Bin item.
type RestoreResult struct {
	ID         string `json:"id"`
	From       string `json:"from"`
	To         string `json:"to"`
	Overwrote  bool   `json:"overwrote,omitempty"`
	MetaPath   string `json:"meta_path"`
	IsDir      bool   `json:"is_dir"`
}

// ResolveRestoreTarget computes the destination path for restoring an item.
// If destOverride is non-empty, it is treated as a target directory and the original
// base filename is placed inside it.
func ResolveRestoreTarget(item recbin.Item, destOverride string) string {
	if destOverride == "" {
		return item.OriginalPath
	}
	return filepath.Join(destOverride, filepath.Base(item.OriginalPath))
}

// RestoreItem moves item's $R* payload back to its original path (or inside destOverride),
// creates missing parent directories, refuses to overwrite an existing destination unless
// overwrite is true, and removes the $I* metadata file ONLY after the move succeeds.
func RestoreItem(item recbin.Item, destOverride string, overwrite bool) (RestoreResult, error) {
	if !item.PayloadExists {
		return RestoreResult{}, fmt.Errorf("%w: %s", ErrPayloadMissing, item.PayloadPath)
	}
	if _, err := os.Stat(item.PayloadPath); err != nil {
		return RestoreResult{}, fmt.Errorf("%w: %s (%v)", ErrPayloadMissing, item.PayloadPath, err)
	}

	target := ResolveRestoreTarget(item, destOverride)
	if target == "" {
		return RestoreResult{}, errors.New("shellop: resolved restore target path is empty")
	}

	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return RestoreResult{}, err
	}

	overwrote := false
	if _, statErr := os.Lstat(targetAbs); statErr == nil {
		if !overwrite {
			return RestoreResult{}, fmt.Errorf("%w: %s", ErrDestExists, targetAbs)
		}
		if rmErr := os.RemoveAll(targetAbs); rmErr != nil {
			return RestoreResult{}, fmt.Errorf("remove existing destination %s: %w", targetAbs, rmErr)
		}
		overwrote = true
	} else if !os.IsNotExist(statErr) {
		return RestoreResult{}, fmt.Errorf("stat destination %s: %w", targetAbs, statErr)
	}

	parent := filepath.Dir(targetAbs)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return RestoreResult{}, fmt.Errorf("create parent directory %s: %w", parent, err)
	}

	if err := movePath(item.PayloadPath, targetAbs); err != nil {
		return RestoreResult{}, fmt.Errorf("move %s to %s: %w", item.PayloadPath, targetAbs, err)
	}

	// Only remove the metadata file after the payload move succeeds.
	if item.MetaPath != "" {
		if err := os.Remove(item.MetaPath); err != nil && !os.IsNotExist(err) {
			return RestoreResult{}, fmt.Errorf("restored to %s, but failed to remove metadata %s: %w", targetAbs, item.MetaPath, err)
		}
	}

	return RestoreResult{
		ID:        item.ID,
		From:      item.PayloadPath,
		To:        targetAbs,
		Overwrote: overwrote,
		MetaPath:  item.MetaPath,
		IsDir:     item.IsDir,
	}, nil
}

// PurgeItem permanently deletes item's $R* payload and $I* metadata file ONLY after
// confirming both paths reside strictly inside item.BinDir.
func PurgeItem(item recbin.Item) error {
	if item.BinDir == "" {
		return fmt.Errorf("%w: empty BinDir", ErrUnsafePath)
	}
	if item.MetaPath == "" {
		return fmt.Errorf("%w: empty MetaPath", ErrUnsafePath)
	}
	if err := ensureStrictlyInside(item.BinDir, item.MetaPath); err != nil {
		return err
	}
	if item.PayloadPath != "" {
		if err := ensureStrictlyInside(item.BinDir, item.PayloadPath); err != nil {
			return err
		}
		if err := os.RemoveAll(item.PayloadPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove payload %s: %w", item.PayloadPath, err)
		}
	}
	if err := os.Remove(item.MetaPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove metadata %s: %w", item.MetaPath, err)
	}
	return nil
}

func ensureStrictlyInside(baseDir, candidate string) error {
	absBase, err := filepath.Abs(filepath.Clean(baseDir))
	if err != nil {
		return fmt.Errorf("%w: invalid base %q: %v", ErrUnsafePath, baseDir, err)
	}
	absCand, err := filepath.Abs(filepath.Clean(candidate))
	if err != nil {
		return fmt.Errorf("%w: invalid target %q: %v", ErrUnsafePath, candidate, err)
	}
	rel, err := filepath.Rel(absBase, absCand)
	if err != nil {
		return fmt.Errorf("%w: %s not inside %s: %v", ErrUnsafePath, absCand, absBase, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: %s is outside %s", ErrUnsafePath, absCand, absBase)
	}
	return nil
}

func movePath(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-volume fallback: copy then remove source.
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := copyDir(src, dst); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
	} else {
		if err := copyFile(src, dst, info.Mode()); err != nil {
			_ = os.Remove(dst)
			return err
		}
	}
	return os.RemoveAll(src)
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(path, target, info.Mode())
	})
}
