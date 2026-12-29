package recbin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFakeBinEntry(t *testing.T, binDir, id string, meta Metadata, payloadContent []byte, isDir bool, createPayload bool) {
	t.Helper()
	raw := EncodeMetadataV2(meta)
	if err := os.WriteFile(filepath.Join(binDir, "$I"+id), raw, 0o644); err != nil {
		t.Fatalf("write $I%s: %v", id, err)
	}
	if !createPayload {
		return
	}
	pPath := filepath.Join(binDir, "$R"+id)
	if isDir {
		if err := os.MkdirAll(pPath, 0o755); err != nil {
			t.Fatalf("mkdir $R%s: %v", id, err)
		}
		if err := os.WriteFile(filepath.Join(pPath, "nested.txt"), payloadContent, 0o644); err != nil {
			t.Fatalf("write nested: %v", err)
		}
	} else {
		if err := os.WriteFile(pPath, payloadContent, 0o644); err != nil {
			t.Fatalf("write $R%s: %v", id, err)
		}
	}
}

func TestScanFilterSortAndLimit(t *testing.T) {
	binDir := t.TempDir()
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	writeFakeBinEntry(t, binDir, "AAA111.txt", Metadata{
		Version:      2,
		OriginalSize: 100,
		DeletedAt:    base.Add(1 * time.Hour),
		OriginalPath: `C:\work\alpha.txt`,
	}, []byte("a"), false, true)

	writeFakeBinEntry(t, binDir, "BBB222.log", Metadata{
		Version:      2,
		OriginalSize: 5000,
		DeletedAt:    base.Add(3 * time.Hour),
		OriginalPath: `C:\work\beta_report.log`,
	}, []byte("b"), false, true)

	writeFakeBinEntry(t, binDir, "CCC333", Metadata{
		Version:      2,
		OriginalSize: 200,
		DeletedAt:    base.Add(2 * time.Hour),
		OriginalPath: `D:\docs\gamma_folder`,
	}, []byte("c"), true, true)

	writeFakeBinEntry(t, binDir, "DDD444.tmp", Metadata{
		Version:      2,
		OriginalSize: 50,
		DeletedAt:    base,
		OriginalPath: `C:\temp\orphan.tmp`,
	}, nil, false, false)

	// Corrupt $I file should be ignored cleanly.
	if err := os.WriteFile(filepath.Join(binDir, "$ICORRUPT.bad"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Default sort: date descending
	items, err := Scan(ScanOptions{Root: binDir})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("got %d items, want 4", len(items))
	}
	if items[0].ID != "BBB222.log" || items[1].ID != "CCC333" || items[2].ID != "AAA111.txt" || items[3].ID != "DDD444.tmp" {
		t.Fatalf("unexpected date order: %+v", []string{items[0].ID, items[1].ID, items[2].ID, items[3].ID})
	}
	if !items[1].IsDir || !items[1].PayloadExists {
		t.Fatalf("expected CCC333 to be existing dir, got %+v", items[1])
	}
	if items[3].PayloadExists {
		t.Fatalf("expected DDD444.tmp to be orphan, got %+v", items[3])
	}

	// Sort by size + limit
	bySize, err := Scan(ScanOptions{Root: binDir, SortBy: "size", Limit: 2})
	if err != nil {
		t.Fatalf("Scan(size): %v", err)
	}
	if len(bySize) != 2 || bySize[0].ID != "BBB222.log" || bySize[1].ID != "CCC333" {
		t.Fatalf("unexpected size order: %+v", bySize)
	}

	// Filter substring (case-insensitive)
	filtered, err := Scan(ScanOptions{Root: binDir, Filter: "REPORT"})
	if err != nil {
		t.Fatalf("Scan(filter): %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != "BBB222.log" {
		t.Fatalf("unexpected filter result: %+v", filtered)
	}

	// Filter by drive
	dOnly, err := Scan(ScanOptions{Root: binDir, Drive: "d"})
	if err != nil {
		t.Fatalf("Scan(drive): %v", err)
	}
	if len(dOnly) != 1 || dOnly[0].ID != "CCC333" {
		t.Fatalf("unexpected drive filter result: %+v", dOnly)
	}
}
