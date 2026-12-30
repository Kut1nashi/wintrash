package recbin

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"
)

func TestParseMetadataV1(t *testing.T) {
	ts := time.Date(2025, 6, 15, 10, 30, 45, 123456700, time.UTC)
	want := Metadata{
		Version:      1,
		OriginalSize: 4096,
		DeletedAt:    ts,
		OriginalPath: `C:\Users\demo\报告_2025.txt`,
	}

	raw, err := EncodeMetadataV1(want)
	if err != nil {
		t.Fatalf("EncodeMetadataV1: %v", err)
	}
	if len(raw) != FormatV1Size {
		t.Fatalf("got v1 length %d, want %d", len(raw), FormatV1Size)
	}

	got, err := ParseMetadata(raw)
	if err != nil {
		t.Fatalf("ParseMetadata(v1): %v", err)
	}
	if got.Version != want.Version || got.OriginalSize != want.OriginalSize || got.OriginalPath != want.OriginalPath {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if !got.DeletedAt.Equal(ts) {
		t.Fatalf("DeletedAt got %v, want %v", got.DeletedAt, ts)
	}
}

func TestParseMetadataV2_UnicodeAndCJK(t *testing.T) {
	ts := time.Date(2026, 12, 29, 22, 0, 0, 500000000, time.UTC)
	want := Metadata{
		Version:      2,
		OriginalSize: 123456789,
		DeletedAt:    ts,
		OriginalPath: `E:\项目资料\日本語\测试文件_αβγ.docx`,
	}

	raw := EncodeMetadataV2(want)
	got, err := ParseMetadata(raw)
	if err != nil {
		t.Fatalf("ParseMetadata(v2): %v", err)
	}
	if got.Version != 2 || got.OriginalSize != want.OriginalSize || got.OriginalPath != want.OriginalPath {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if !got.DeletedAt.Equal(ts) {
		t.Fatalf("DeletedAt got %v, want %v", got.DeletedAt, ts)
	}
}

func TestParseMetadataErrors(t *testing.T) {
	t.Run("too short", func(t *testing.T) {
		_, err := ParseMetadata([]byte{1, 2, 3})
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("got err %v, want ErrTruncated", err)
		}
	})

	t.Run("v1 truncated", func(t *testing.T) {
		buf := make([]byte, 100)
		binary.LittleEndian.PutUint64(buf[0:8], 1)
		_, err := ParseMetadata(buf)
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("got err %v, want ErrTruncated", err)
		}
	})

	t.Run("v2 invalid path length", func(t *testing.T) {
		buf := make([]byte, FormatV2HeaderSize+4)
		binary.LittleEndian.PutUint64(buf[0:8], 2)
		binary.LittleEndian.PutUint32(buf[24:28], 100) // far larger than buffer
		_, err := ParseMetadata(buf)
		if !errors.Is(err, ErrInvalidPathLength) {
			t.Fatalf("got err %v, want ErrInvalidPathLength", err)
		}
	})

	t.Run("unsupported version", func(t *testing.T) {
		buf := make([]byte, 64)
		binary.LittleEndian.PutUint64(buf[0:8], 99)
		_, err := ParseMetadata(buf)
		if !errors.Is(err, ErrUnsupportedVersion) {
			t.Fatalf("got err %v, want ErrUnsupportedVersion", err)
		}
	})

	t.Run("v1 empty original path", func(t *testing.T) {
		raw, err := EncodeMetadataV1(Metadata{Version: 1, OriginalPath: ""})
		if err != nil {
			t.Fatal(err)
		}
		_, err = ParseMetadata(raw)
		if !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("got err %v, want ErrInvalidPath", err)
		}
	})

	t.Run("v2 whitespace original path", func(t *testing.T) {
		raw := EncodeMetadataV2(Metadata{Version: 2, OriginalPath: "   \t  "})
		_, err := ParseMetadata(raw)
		if !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("got err %v, want ErrInvalidPath", err)
		}
	})
}

func TestFiletimeRoundTrip(t *testing.T) {
	if !FiletimeToTime(0).IsZero() {
		t.Fatal("expected zero time for FILETIME 0")
	}
	if TimeToFiletime(time.Time{}) != 0 {
		t.Fatal("expected FILETIME 0 for zero time")
	}

	samples := []time.Time{
		time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2000, 1, 1, 12, 34, 56, 789000000, time.UTC),
		time.Date(2026, 12, 29, 23, 59, 59, 999999900, time.UTC),
	}
	for _, s := range samples {
		ft := TimeToFiletime(s)
		got := FiletimeToTime(ft)
		if !got.Equal(s) {
			t.Fatalf("round-trip %v -> %d -> %v", s, ft, got)
		}
	}
}
