package shellop

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Kut1nashi/wintrash/internal/recbin"
)

var (
	ErrPayloadMissing  = errors.New("shellop: recycle bin payload file or directory does not exist")
	ErrDestExists      = errors.New("shellop: destination already exists (use --overwrite to replace)")
	ErrUnsafePath      = errors.New("shellop: refusing to delete path outside scanned Recycle Bin directory")
	ErrInvalidTarget   = errors.New("shellop: invalid restore target path")
	ErrRestoreConflict = errors.New("shellop: restore target conflict detected in batch")
)

// renameFn and movePayloadFn are replaceable in unit tests to simulate failures.
var (
	renameFn      = os.Rename
	movePayloadFn = movePath
)

// RestoreResult describes the outcome of restoring a single Recycle Bin item.
type RestoreResult struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Overwrote bool   `json:"overwrote,omitempty"`
	MetaPath  string `json:"meta_path"`
	IsDir     bool   `json:"is_dir"`
}

// PlannedRestore represents a validated restore operation produced by PlanRestoreBatch.
type PlannedRestore struct {
	Item       recbin.Item
	Target     string
	DestExists bool
}

// ResolveRestoreTarget computes the destination path for restoring an item.
// If destOverride is non-empty, it is treated as a target directory and the original
// base filename is placed inside it.
// Callers performing planning or execution should use ValidateRestoreTarget instead.
func ResolveRestoreTarget(item recbin.Item, destOverride string) string {
	if destOverride == "" {
		return item.OriginalPath
	}
	return filepath.Join(destOverride, filepath.Base(item.OriginalPath))
}

// ValidateRestoreTarget validates item.OriginalPath (and optional destOverride) and
// returns the resolved absolute target path.
// It rejects empty/whitespace paths, relative paths, volume roots, "."/".." basenames,
// and any target under destOverride that is not strictly a direct child of destOverride.
func ValidateRestoreTarget(item recbin.Item, destOverride string) (string, error) {
	if strings.TrimSpace(item.OriginalPath) == "" {
		return "", fmt.Errorf("%w: item %s has empty original path", ErrInvalidTarget, item.ID)
	}

	rawBase := filepath.Base(item.OriginalPath)
	if rawBase == "" || rawBase == "." || rawBase == ".." || strings.ContainsAny(rawBase, `\/`) {
		return "", fmt.Errorf("%w: item %s has invalid basename %q", ErrInvalidTarget, item.ID, rawBase)
	}

	origClean := filepath.Clean(item.OriginalPath)
	if !filepath.IsAbs(origClean) {
		return "", fmt.Errorf("%w: item %s original path %q is not absolute", ErrInvalidTarget, item.ID, item.OriginalPath)
	}
	if isVolumeRoot(origClean) {
		return "", fmt.Errorf("%w: item %s original path %q is a volume root", ErrInvalidTarget, item.ID, item.OriginalPath)
	}

	base := filepath.Base(origClean)
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `\/`) {
		return "", fmt.Errorf("%w: item %s has invalid basename %q", ErrInvalidTarget, item.ID, base)
	}
	if vol := filepath.VolumeName(origClean); vol != "" && strings.EqualFold(base, vol) {
		return "", fmt.Errorf("%w: item %s basename %q matches volume name", ErrInvalidTarget, item.ID, base)
	}

	if destOverride != "" {
		if strings.TrimSpace(destOverride) == "" {
			return "", fmt.Errorf("%w: destination override directory is blank", ErrInvalidTarget)
		}
		absDest, err := filepath.Abs(filepath.Clean(destOverride))
		if err != nil {
			return "", fmt.Errorf("%w: invalid destination override %q: %v", ErrInvalidTarget, destOverride, err)
		}
		targetAbs := filepath.Join(absDest, base)
		rel, err := filepath.Rel(absDest, targetAbs)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
			return "", fmt.Errorf("%w: resolved target %q is not a direct child of %q", ErrInvalidTarget, targetAbs, absDest)
		}
		if isVolumeRoot(targetAbs) {
			return "", fmt.Errorf("%w: resolved target %q is a volume root", ErrInvalidTarget, targetAbs)
		}
		return targetAbs, nil
	}

	targetAbs, err := filepath.Abs(origClean)
	if err != nil {
		return "", fmt.Errorf("%w: invalid target path %q: %v", ErrInvalidTarget, origClean, err)
	}
	if isVolumeRoot(targetAbs) {
		return "", fmt.Errorf("%w: resolved target %q is a volume root", ErrInvalidTarget, targetAbs)
	}
	return targetAbs, nil
}

// PlanRestoreBatch validates every item in items and detects duplicate resolved targets
// or parent/child path overlaps within the batch. It is used by both dry-run and execute
// modes so conflicts are rejected before any filesystem changes occur.
func PlanRestoreBatch(items []recbin.Item, destOverride string, overwrite bool) ([]PlannedRestore, error) {
	_ = overwrite // reserved for future per-item policy checks; conflict checks apply regardless
	planned := make([]PlannedRestore, 0, len(items))
	normPaths := make([]string, 0, len(items))

	for _, it := range items {
		targetAbs, err := ValidateRestoreTarget(it, destOverride)
		if err != nil {
			return nil, err
		}
		destExists := false
		if _, statErr := os.Lstat(targetAbs); statErr == nil {
			destExists = true
		} else if !os.IsNotExist(statErr) {
			return nil, fmt.Errorf("stat destination %s: %w", targetAbs, statErr)
		}
		planned = append(planned, PlannedRestore{
			Item:       it,
			Target:     targetAbs,
			DestExists: destExists,
		})
		normPaths = append(normPaths, normalizePathKey(targetAbs))
	}

	for i := 0; i < len(planned); i++ {
		for j := i + 1; j < len(planned); j++ {
			a, b := normPaths[i], normPaths[j]
			if a == b {
				return nil, fmt.Errorf(
					"%w: items %s and %s both resolve to %s; restore a single item by exact ID instead",
					ErrRestoreConflict, planned[i].Item.ID, planned[j].Item.ID, planned[i].Target,
				)
			}
			if isStrictSubpath(a, b) || isStrictSubpath(b, a) {
				return nil, fmt.Errorf(
					"%w: items %s (%s) and %s (%s) have overlapping parent/child paths; restore a single item by exact ID instead",
					ErrRestoreConflict, planned[i].Item.ID, planned[i].Target, planned[j].Item.ID, planned[j].Target,
				)
			}
		}
	}

	return planned, nil
}

// RestoreItem moves item's $R* payload back to its original path (or inside destOverride),
// creates missing parent directories, refuses to overwrite an existing destination unless
// overwrite is true, backs up any overwritten destination to a sibling path until the new
// payload is committed, and removes the $I* metadata file ONLY after the commit succeeds.
func RestoreItem(item recbin.Item, destOverride string, overwrite bool) (RestoreResult, error) {
	targetAbs, err := ValidateRestoreTarget(item, destOverride)
	if err != nil {
		return RestoreResult{}, err
	}

	if !item.PayloadExists {
		return RestoreResult{}, fmt.Errorf("%w: %s", ErrPayloadMissing, item.PayloadPath)
	}
	if _, err := os.Stat(item.PayloadPath); err != nil {
		return RestoreResult{}, fmt.Errorf("%w: %s (%v)", ErrPayloadMissing, item.PayloadPath, err)
	}

	needBackup := false
	if _, statErr := os.Lstat(targetAbs); statErr == nil {
		if !overwrite {
			return RestoreResult{}, fmt.Errorf("%w: %s", ErrDestExists, targetAbs)
		}
		needBackup = true
	} else if !os.IsNotExist(statErr) {
		return RestoreResult{}, fmt.Errorf("stat destination %s: %w", targetAbs, statErr)
	}

	parent := filepath.Dir(targetAbs)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return RestoreResult{}, fmt.Errorf("create parent directory %s: %w", parent, err)
	}

	overwrote := false
	if needBackup {
		bakPath := uniqueSiblingPath(targetAbs, ".wintrash-bak-")
		if err := renameFn(targetAbs, bakPath); err != nil {
			return RestoreResult{}, fmt.Errorf("backup existing destination %s: %w", targetAbs, err)
		}
		if err := movePayloadFn(item.PayloadPath, targetAbs); err != nil {
			if rbErr := os.Rename(bakPath, targetAbs); rbErr != nil {
				return RestoreResult{}, fmt.Errorf("move %s to %s failed (%w) and rollback from %s failed (%v)", item.PayloadPath, targetAbs, err, bakPath, rbErr)
			}
			return RestoreResult{}, fmt.Errorf("move %s to %s: %w (original destination restored)", item.PayloadPath, targetAbs, err)
		}
		// Commit succeeded; clean up backup.
		_ = os.RemoveAll(bakPath)
		overwrote = true
	} else {
		if err := movePayloadFn(item.PayloadPath, targetAbs); err != nil {
			return RestoreResult{}, fmt.Errorf("move %s to %s: %w", item.PayloadPath, targetAbs, err)
		}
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

func isVolumeRoot(cleanAbs string) bool {
	return filepath.Dir(cleanAbs) == cleanAbs
}

func normalizePathKey(p string) string {
	clean := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

func isStrictSubpath(parent, child string) bool {
	if parent == child {
		return false
	}
	sep := string(filepath.Separator)
	prefix := parent
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(child, prefix)
}

func uniqueSiblingPath(targetAbs, infix string) string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("%s%s%s", targetAbs, infix, hex.EncodeToString(b[:]))
	}
	return fmt.Sprintf("%s%s%d", targetAbs, infix, time.Now().UnixNano())
}

func movePath(src, dst string) error {
	if err := renameFn(src, dst); err == nil {
		return nil
	}
	// Cross-volume fallback: stage to a unique sibling temp path, then rename into place.
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	tmpPath := uniqueSiblingPath(dst, ".wintrash-tmp-")
	if info.IsDir() {
		if err := copyDir(src, tmpPath); err != nil {
			_ = os.RemoveAll(tmpPath)
			return err
		}
	} else {
		if err := copyFile(src, tmpPath, info.Mode()); err != nil {
			_ = os.RemoveAll(tmpPath)
			return err
		}
	}
	if err := renameFn(tmpPath, dst); err != nil {
		_ = os.RemoveAll(tmpPath)
		return err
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
