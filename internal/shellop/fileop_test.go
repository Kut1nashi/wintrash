package shellop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kut1nashi/wintrash/internal/recbin"
)

func setupBinItem(t *testing.T, content string) (recbin.Item, string) {
	t.Helper()
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	origDir := filepath.Join(root, "orig", "sub")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origPath := filepath.Join(origDir, "note.txt")
	id := "TEST01.txt"
	metaPath := filepath.Join(binDir, "$I"+id)
	payloadPath := filepath.Join(binDir, "$R"+id)

	meta := recbin.EncodeMetadataV2(recbin.Metadata{
		Version:      2,
		OriginalSize: int64(len(content)),
		DeletedAt:    time.Now().UTC(),
		OriginalPath: origPath,
	})
	if err := os.WriteFile(metaPath, meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payloadPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return recbin.Item{
		ID:            id,
		OriginalPath:  origPath,
		Size:          int64(len(content)),
		PayloadExists: true,
		MetaPath:      metaPath,
		PayloadPath:   payloadPath,
		BinDir:        binDir,
	}, root
}

func TestRestoreItem_BasicAndMissingParent(t *testing.T) {
	item, _ := setupBinItem(t, "hello restore")
	res, err := RestoreItem(item, "", false)
	if err != nil {
		t.Fatalf("RestoreItem: %v", err)
	}
	if res.To != item.OriginalPath {
		t.Fatalf("got To=%s, want %s", res.To, item.OriginalPath)
	}
	got, err := os.ReadFile(item.OriginalPath)
	if err != nil {
		t.Fatalf("read restored file: %v", err)
	}
	if string(got) != "hello restore" {
		t.Fatalf("got content %q, want %q", got, "hello restore")
	}
	if _, err := os.Stat(item.MetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected $I* metadata removed, stat err=%v", err)
	}
}

func TestRestoreItem_CollisionAndOverwrite(t *testing.T) {
	item, _ := setupBinItem(t, "new payload")
	if err := os.MkdirAll(filepath.Dir(item.OriginalPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(item.OriginalPath, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without overwrite: must refuse and preserve both existing file and $I*/$R*
	if _, err := RestoreItem(item, "", false); !errors.Is(err, ErrDestExists) {
		t.Fatalf("got err %v, want ErrDestExists", err)
	}
	if _, err := os.Stat(item.MetaPath); err != nil {
		t.Fatalf("expected $I* preserved on collision: %v", err)
	}
	if _, err := os.Stat(item.PayloadPath); err != nil {
		t.Fatalf("expected $R* preserved on collision: %v", err)
	}

	// With overwrite: must replace existing and remove $I*
	res, err := RestoreItem(item, "", true)
	if err != nil {
		t.Fatalf("RestoreItem(overwrite): %v", err)
	}
	if !res.Overwrote {
		t.Fatal("expected Overwrote=true")
	}
	got, _ := os.ReadFile(item.OriginalPath)
	if string(got) != "new payload" {
		t.Fatalf("got %q, want %q", got, "new payload")
	}
	if _, err := os.Stat(item.MetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected $I* removed after overwrite restore")
	}
}

func TestRestoreItem_ToOverrideDir(t *testing.T) {
	item, root := setupBinItem(t, "moved to custom dir")
	destDir := filepath.Join(root, "recovered")
	res, err := RestoreItem(item, destDir, false)
	if err != nil {
		t.Fatalf("RestoreItem(--to): %v", err)
	}
	want := filepath.Join(destDir, "note.txt")
	if res.To != want {
		t.Fatalf("got To=%s, want %s", res.To, want)
	}
	got, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read custom dest: %v", err)
	}
	if string(got) != "moved to custom dir" {
		t.Fatalf("got %q", got)
	}
}

func TestPurgeItem_SafetyBoundary(t *testing.T) {
	item, root := setupBinItem(t, "purge me")

	// Valid purge inside BinDir
	if err := PurgeItem(item); err != nil {
		t.Fatalf("PurgeItem valid: %v", err)
	}
	if _, err := os.Stat(item.MetaPath); !os.IsNotExist(err) {
		t.Fatalf("expected meta deleted")
	}
	if _, err := os.Stat(item.PayloadPath); !os.IsNotExist(err) {
		t.Fatalf("expected payload deleted")
	}

	// Refuse path outside BinDir
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	badItem := recbin.Item{
		BinDir:      filepath.Join(root, "bin"),
		MetaPath:    outside,
		PayloadPath: outside,
	}
	if err := PurgeItem(badItem); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("got err %v, want ErrUnsafePath", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file should remain intact: %v", err)
	}
}
