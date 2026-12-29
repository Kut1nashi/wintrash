package recbin

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Item represents a single entry found in a Windows Recycle Bin directory.
type Item struct {
	ID            string    `json:"id"`
	Drive         string    `json:"drive"`
	OriginalPath  string    `json:"original_path"`
	DeletedAt     time.Time `json:"deleted_at"`
	Size          int64     `json:"size"`
	IsDir         bool      `json:"is_dir"`
	PayloadExists bool      `json:"payload_exists"`
	MetaPath      string    `json:"meta_path"`
	PayloadPath   string    `json:"payload_path"`
	BinDir        string    `json:"bin_dir"`
}

// ScanOptions controls how Recycle Bin entries are discovered and filtered.
type ScanOptions struct {
	// Root overrides automatic drive + SID discovery when non-empty.
	Root string
	// Drive restricts scanning or results to a specific drive (e.g. "C:" or "C").
	Drive string
	// Filter performs a case-insensitive substring match against OriginalPath or ID.
	Filter string
	// SortBy orders results by "date" (default, newest first), "size" (largest first), or "path" (ascending).
	SortBy string
	// Limit caps the number of returned items when > 0.
	Limit int
}

// Scan discovers Recycle Bin entries using the given options.
func Scan(opts ScanOptions) ([]Item, error) {
	var binDirs []string
	var err error

	if opts.Root != "" {
		absRoot, absErr := filepath.Abs(opts.Root)
		if absErr != nil {
			return nil, absErr
		}
		binDirs = []string{absRoot}
	} else {
		binDirs, err = discoverBinDirs(opts.Drive)
		if err != nil {
			return nil, err
		}
	}

	var items []Item
	driveFilter := normalizeDrive(opts.Drive)
	filterLower := strings.ToLower(opts.Filter)

	for _, dir := range binDirs {
		scanned, scanErr := ScanDir(dir)
		if scanErr != nil {
			if os.IsNotExist(scanErr) || os.IsPermission(scanErr) {
				continue
			}
			return nil, scanErr
		}
		for _, item := range scanned {
			if driveFilter != "" && normalizeDrive(item.Drive) != driveFilter {
				continue
			}
			if filterLower != "" {
				if !strings.Contains(strings.ToLower(item.OriginalPath), filterLower) &&
					!strings.Contains(strings.ToLower(item.ID), filterLower) {
					continue
				}
			}
			items = append(items, item)
		}
	}

	SortItems(items, opts.SortBy)

	if opts.Limit > 0 && len(items) > opts.Limit {
		items = items[:opts.Limit]
	}

	return items, nil
}

// ScanDir scans a single Recycle Bin directory for $I* files and pairs them with $R* payloads.
func ScanDir(binDir string) ([]Item, error) {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return nil, err
	}

	absBinDir, err := filepath.Abs(binDir)
	if err != nil {
		return nil, err
	}

	// Map lowercase $R<id> names to actual filesystem entry names.
	rMap := make(map[string]string, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if len(name) > 2 && strings.HasPrefix(strings.ToUpper(name), "$R") {
			rMap[strings.ToLower(name[2:])] = name
		}
	}

	var items []Item
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if len(name) <= 2 || !strings.HasPrefix(strings.ToUpper(name), "$I") {
			continue
		}
		id := name[2:]
		metaPath := filepath.Join(absBinDir, name)
		data, readErr := os.ReadFile(metaPath)
		if readErr != nil {
			continue
		}
		meta, parseErr := ParseMetadata(data)
		if parseErr != nil {
			continue
		}

		rName, ok := rMap[strings.ToLower(id)]
		var payloadPath string
		var payloadExists bool
		var isDir bool
		if ok {
			payloadPath = filepath.Join(absBinDir, rName)
			if info, statErr := os.Stat(payloadPath); statErr == nil {
				payloadExists = true
				isDir = info.IsDir()
			}
		} else {
			payloadPath = filepath.Join(absBinDir, "$R"+id)
		}

		drive := filepath.VolumeName(meta.OriginalPath)
		if drive == "" {
			drive = filepath.VolumeName(absBinDir)
		}
		drive = strings.ToUpper(drive)

		items = append(items, Item{
			ID:            id,
			Drive:         drive,
			OriginalPath:  meta.OriginalPath,
			DeletedAt:     meta.DeletedAt,
			Size:          meta.OriginalSize,
			IsDir:         isDir,
			PayloadExists: payloadExists,
			MetaPath:      metaPath,
			PayloadPath:   payloadPath,
			BinDir:        absBinDir,
		})
	}

	return items, nil
}

// SortItems sorts items in place by "date" (default, newest first), "size" (largest first), or "path" (ascending).
func SortItems(items []Item, sortBy string) {
	switch strings.ToLower(sortBy) {
	case "size":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Size != items[j].Size {
				return items[i].Size > items[j].Size
			}
			return items[i].DeletedAt.After(items[j].DeletedAt)
		})
	case "path":
		sort.SliceStable(items, func(i, j int) bool {
			return strings.ToLower(items[i].OriginalPath) < strings.ToLower(items[j].OriginalPath)
		})
	default: // "date"
		sort.SliceStable(items, func(i, j int) bool {
			if !items[i].DeletedAt.Equal(items[j].DeletedAt) {
				return items[i].DeletedAt.After(items[j].DeletedAt)
			}
			return strings.ToLower(items[i].OriginalPath) < strings.ToLower(items[j].OriginalPath)
		})
	}
}

func discoverBinDirs(driveFilter string) ([]string, error) {
	sid, err := CurrentUserSID()
	if err != nil {
		return nil, fmt.Errorf("discover current user SID: %w", err)
	}
	drives, err := FixedDrives()
	if err != nil {
		return nil, fmt.Errorf("discover fixed drives: %w", err)
	}
	want := normalizeDrive(driveFilter)
	var dirs []string
	for _, d := range drives {
		if want != "" && normalizeDrive(d) != want {
			continue
		}
		dirs = append(dirs, filepath.Join(d, "$Recycle.Bin", sid))
	}
	return dirs, nil
}

func normalizeDrive(d string) string {
	d = strings.TrimSpace(d)
	d = strings.TrimRight(d, `\/`)
	if d == "" {
		return ""
	}
	if len(d) == 1 && ((d[0] >= 'a' && d[0] <= 'z') || (d[0] >= 'A' && d[0] <= 'Z')) {
		return strings.ToUpper(d) + ":"
	}
	return strings.ToUpper(d)
}
