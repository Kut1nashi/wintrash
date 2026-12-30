package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kut1nashi/wintrash/internal/recbin"
)

func seedBin(t *testing.T) (binDir, oldOrigPath, newOrigPath string) {
	t.Helper()
	root := t.TempDir()
	binDir = filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	oldOrigPath = filepath.Join(root, "old.txt")
	newOrigPath = filepath.Join(root, "new.txt")

	oldMeta := recbin.EncodeMetadataV2(recbin.Metadata{
		Version:      2,
		OriginalSize: 10,
		DeletedAt:    time.Now().Add(-45 * 24 * time.Hour).UTC(),
		OriginalPath: oldOrigPath,
	})
	newMeta := recbin.EncodeMetadataV2(recbin.Metadata{
		Version:      2,
		OriginalSize: 20,
		DeletedAt:    time.Now().Add(-2 * time.Hour).UTC(),
		OriginalPath: newOrigPath,
	})

	if err := os.WriteFile(filepath.Join(binDir, "$IOLD01.txt"), oldMeta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "$ROLD01.txt"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "$INEW02.txt"), newMeta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "$RNEW02.txt"), []byte("01234567890123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	return binDir, oldOrigPath, newOrigPath
}

func TestEmptyOlderThan_DryRunByDefaultAndYes(t *testing.T) {
	binDir, _, _ := seedBin(t)

	// Without --yes: MUST be dry-run and delete nothing.
	var out, errBuf bytes.Buffer
	rc := run([]string{"empty", "--older-than", "30d", "--root", binDir, "--json"}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("empty dry-run rc=%d stderr=%s", rc, errBuf.String())
	}
	var report struct {
		DryRun     bool `json:"dry_run"`
		TotalCount int  `json:"total_count"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !report.DryRun || report.TotalCount != 1 {
		t.Fatalf("unexpected dry-run report: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(binDir, "$IOLD01.txt")); err != nil {
		t.Fatalf("expected OLD01 preserved during dry-run: %v", err)
	}

	// With --yes: deletes ONLY the older item.
	out.Reset()
	errBuf.Reset()
	rc = run([]string{"empty", "--older-than", "30d", "--root", binDir, "--yes"}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("empty --yes rc=%d stderr=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(binDir, "$IOLD01.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected OLD01 deleted")
	}
	if _, err := os.Stat(filepath.Join(binDir, "$INEW02.txt")); err != nil {
		t.Fatalf("expected NEW02 preserved: %v", err)
	}
}

func TestRestoreCLI_DefaultDryRunAndFlagsAfterPositional(t *testing.T) {
	binDir, oldOrigPath, _ := seedBin(t)

	// Flags AFTER positional argument, default dry-run
	var out, errBuf bytes.Buffer
	rc := run([]string{"restore", "OLD01.txt", "--root", binDir}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("restore dry-run rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "[dry-run]") {
		t.Fatalf("expected dry-run output, got: %s", out.String())
	}
	if _, err := os.Stat(oldOrigPath); !os.IsNotExist(err) {
		t.Fatalf("expected file not restored during dry-run")
	}

	// Execute with --yes after positional arg
	out.Reset()
	errBuf.Reset()
	rc = run([]string{"restore", "OLD01.txt", "--yes", "--root", binDir}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("restore --yes rc=%d stderr=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(oldOrigPath); err != nil {
		t.Fatalf("expected restored file at %s: %v", oldOrigPath, err)
	}
}

func TestParseAgeDuration(t *testing.T) {
	d, err := parseAgeDuration("30d")
	if err != nil || d != 30*24*time.Hour {
		t.Fatalf("30d: got %v, %v", d, err)
	}
	d, err = parseAgeDuration("72h")
	if err != nil || d != 72*time.Hour {
		t.Fatalf("72h: got %v, %v", d, err)
	}
	if _, err := parseAgeDuration("-5d"); err == nil {
		t.Fatal("expected error for negative duration")
	}
}

func TestInitPowerShell(t *testing.T) {
	var out, errBuf bytes.Buffer
	rc := run([]string{"init", "pwsh"}, &out, &errBuf)
	if rc != 0 || !strings.Contains(out.String(), "Invoke-WinTrash") {
		t.Fatalf("init pwsh failed: rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
}

func TestRestoreCLI_RejectsDuplicateTargetVersions(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sharedOrig := filepath.Join(root, "doc.txt")

	oldMeta := recbin.EncodeMetadataV2(recbin.Metadata{
		Version:      2,
		OriginalSize: 3,
		DeletedAt:    time.Now().Add(-24 * time.Hour).UTC(),
		OriginalPath: sharedOrig,
	})
	newMeta := recbin.EncodeMetadataV2(recbin.Metadata{
		Version:      2,
		OriginalSize: 3,
		DeletedAt:    time.Now().Add(-1 * time.Hour).UTC(),
		OriginalPath: sharedOrig,
	})
	if err := os.WriteFile(filepath.Join(binDir, "$IVER01.txt"), oldMeta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "$RVER01.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "$IVER02.txt"), newMeta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "$RVER02.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Both dry-run and execute with --overwrite must reject batch conflict.
	for _, extra := range [][]string{{}, {"--yes", "--overwrite"}} {
		var out, errBuf bytes.Buffer
		args := append([]string{"restore", "doc.txt", "--root", binDir}, extra...)
		rc := run(args, &out, &errBuf)
		if rc == 0 {
			t.Fatalf("expected non-zero exit for conflicting batch (%v), out=%s", extra, out.String())
		}
		if !strings.Contains(errBuf.String(), "conflict") {
			t.Fatalf("expected conflict error message, got stderr=%q", errBuf.String())
		}
	}
	if _, err := os.Stat(sharedOrig); !os.IsNotExist(err) {
		t.Fatalf("expected no file restored when batch conflicts")
	}
	if _, err := os.Stat(filepath.Join(binDir, "$IVER01.txt")); err != nil {
		t.Fatalf("expected VER01 preserved")
	}
	if _, err := os.Stat(filepath.Join(binDir, "$IVER02.txt")); err != nil {
		t.Fatalf("expected VER02 preserved")
	}
}
