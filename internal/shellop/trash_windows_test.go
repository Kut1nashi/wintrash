//go:build windows

package shellop

import (
	"testing"
	"unsafe"
)

func TestSHFileOpStructWSize64Bit(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		const want = 56
		if got := unsafe.Sizeof(shFileOpStructW{}); got != want {
			t.Fatalf("sizeof(shFileOpStructW) = %d, want %d on 64-bit Windows", got, want)
		}
		if off := unsafe.Offsetof(shFileOpStructW{}.PFrom); off != 16 {
			t.Fatalf("offsetof(PFrom) = %d, want 16", off)
		}
		if off := unsafe.Offsetof(shFileOpStructW{}.FFlags); off != 32 {
			t.Fatalf("offsetof(FFlags) = %d, want 32", off)
		}
		if off := unsafe.Offsetof(shFileOpStructW{}.FAnyOperationsAborted); off != 36 {
			t.Fatalf("offsetof(FAnyOperationsAborted) = %d, want 36", off)
		}
		if off := unsafe.Offsetof(shFileOpStructW{}.HNameMappings); off != 40 {
			t.Fatalf("offsetof(HNameMappings) = %d, want 40", off)
		}
		if off := unsafe.Offsetof(shFileOpStructW{}.LpszProgressTitle); off != 48 {
			t.Fatalf("offsetof(LpszProgressTitle) = %d, want 48", off)
		}
	}
}

func TestEncodeDoubleNullUTF16(t *testing.T) {
	buf, err := encodeDoubleNullUTF16([]string{`C:\a`, `D:\b`})
	if err != nil {
		t.Fatalf("encodeDoubleNullUTF16: %v", err)
	}
	if len(buf) < 2 || buf[len(buf)-1] != 0 || buf[len(buf)-2] != 0 {
		t.Fatalf("buffer must end with double NUL: %v", buf)
	}
}
