package recbin

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	// FormatV1Size is the fixed byte length of a Windows Vista/7/8 $I* file.
	FormatV1Size = 544
	// FormatV2HeaderSize is the minimum header length of a Windows 10/11 $I* file.
	FormatV2HeaderSize = 28

	// windowsToUnixTicks is the number of 100-nanosecond intervals between
	// 1601-01-01 00:00:00 UTC (Windows FILETIME epoch) and 1970-01-01 00:00:00 UTC (Unix epoch).
	windowsToUnixTicks = int64(116444736000000000)
)

var (
	ErrTruncated          = errors.New("recbin: truncated metadata file")
	ErrUnsupportedVersion = errors.New("recbin: unsupported metadata format version")
	ErrInvalidPathLength  = errors.New("recbin: invalid path length in metadata")
	ErrInvalidPath        = errors.New("recbin: invalid or empty original path in metadata")
)

// Metadata represents the parsed contents of a Windows Recycle Bin $I* file.
type Metadata struct {
	Version      uint64
	OriginalSize int64
	DeletedAt    time.Time
	OriginalPath string
}

// ParseMetadata parses a Windows Recycle Bin $I* binary payload (v1 or v2).
func ParseMetadata(data []byte) (Metadata, error) {
	if len(data) < 24 {
		return Metadata{}, fmt.Errorf("%w: got %d bytes, need at least 24", ErrTruncated, len(data))
	}

	version := binary.LittleEndian.Uint64(data[0:8])
	size := int64(binary.LittleEndian.Uint64(data[8:16]))
	filetime := binary.LittleEndian.Uint64(data[16:24])
	deletedAt := FiletimeToTime(filetime)

	switch version {
	case 1:
		if len(data) < FormatV1Size {
			return Metadata{}, fmt.Errorf("%w: v1 requires %d bytes, got %d", ErrTruncated, FormatV1Size, len(data))
		}
		path := decodeUTF16LE(data[24:FormatV1Size])
		if strings.TrimSpace(path) == "" {
			return Metadata{}, fmt.Errorf("%w: v1 metadata has empty original path", ErrInvalidPath)
		}
		return Metadata{
			Version:      version,
			OriginalSize: size,
			DeletedAt:    deletedAt,
			OriginalPath: path,
		}, nil

	case 2:
		if len(data) < FormatV2HeaderSize {
			return Metadata{}, fmt.Errorf("%w: v2 requires at least %d bytes, got %d", ErrTruncated, FormatV2HeaderSize, len(data))
		}
		charCount := binary.LittleEndian.Uint32(data[24:28])
		byteLen := uint64(charCount) * 2
		if byteLen == 0 || 28+byteLen > uint64(len(data)) {
			return Metadata{}, fmt.Errorf("%w: v2 charCount=%d exceeds buffer len=%d", ErrInvalidPathLength, charCount, len(data))
		}
		path := decodeUTF16LE(data[28 : 28+int(byteLen)])
		if strings.TrimSpace(path) == "" {
			return Metadata{}, fmt.Errorf("%w: v2 metadata has empty original path", ErrInvalidPath)
		}
		return Metadata{
			Version:      version,
			OriginalSize: size,
			DeletedAt:    deletedAt,
			OriginalPath: path,
		}, nil

	default:
		return Metadata{}, fmt.Errorf("%w: %d", ErrUnsupportedVersion, version)
	}
}

// FiletimeToTime converts a Windows FILETIME (100ns ticks since 1601-01-01 UTC)
// to a UTC time.Time. Returns zero time if ft is 0.
func FiletimeToTime(ft uint64) time.Time {
	if ft == 0 {
		return time.Time{}
	}
	diff := int64(ft) - windowsToUnixTicks
	sec := diff / 10_000_000
	rem := diff % 10_000_000
	if rem < 0 {
		sec--
		rem += 10_000_000
	}
	return time.Unix(sec, rem*100).UTC()
}

// TimeToFiletime converts a time.Time to Windows FILETIME ticks.
// Returns 0 for the zero time.
func TimeToFiletime(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	u := t.UTC()
	ticks := u.Unix()*10_000_000 + int64(u.Nanosecond())/100 + windowsToUnixTicks
	if ticks < 0 {
		return 0
	}
	return uint64(ticks)
}

// EncodeMetadataV1 encodes Metadata into the 544-byte Windows Vista/7/8 $I* format.
func EncodeMetadataV1(m Metadata) ([]byte, error) {
	buf := make([]byte, FormatV1Size)
	binary.LittleEndian.PutUint64(buf[0:8], 1)
	binary.LittleEndian.PutUint64(buf[8:16], uint64(m.OriginalSize))
	binary.LittleEndian.PutUint64(buf[16:24], TimeToFiletime(m.DeletedAt))

	encoded := utf16.Encode([]rune(m.OriginalPath))
	if len(encoded) >= 260 {
		return nil, fmt.Errorf("%w: path exceeds 259 UTF-16 code units for v1", ErrInvalidPathLength)
	}
	for i, code := range encoded {
		binary.LittleEndian.PutUint16(buf[24+i*2:26+i*2], code)
	}
	return buf, nil
}

// EncodeMetadataV2 encodes Metadata into the Windows 10/11 $I* format.
func EncodeMetadataV2(m Metadata) []byte {
	encoded := utf16.Encode([]rune(m.OriginalPath))
	// Include trailing NUL terminator.
	encoded = append(encoded, 0)
	buf := make([]byte, FormatV2HeaderSize+len(encoded)*2)
	binary.LittleEndian.PutUint64(buf[0:8], 2)
	binary.LittleEndian.PutUint64(buf[8:16], uint64(m.OriginalSize))
	binary.LittleEndian.PutUint64(buf[16:24], TimeToFiletime(m.DeletedAt))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(len(encoded)))
	for i, code := range encoded {
		binary.LittleEndian.PutUint16(buf[28+i*2:30+i*2], code)
	}
	return buf
}

func decodeUTF16LE(b []byte) string {
	n := len(b) / 2
	codes := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		c := binary.LittleEndian.Uint16(b[i*2 : i*2+2])
		if c == 0 {
			break
		}
		codes = append(codes, c)
	}
	return string(utf16.Decode(codes))
}
