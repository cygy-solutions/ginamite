package image

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

func TestSave_UnwritableDestination(t *testing.T) {
	t.Parallel()

	src := writePNG(t, t.TempDir(), "photo.png", 20, 20)

	// The destination is a regular file: neither the directories nor the images can be created.
	dest := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(dest, nil, 0o600); err != nil {
		t.Fatalf("unable to create the destination file: %v", err)
	}

	for _, fit := range []bool{true, false} {
		if _, err := save(src, dest, 10, 10, false, false, fit); err == nil {
			t.Errorf("save(fit=%v) error = nil, want an error for an unwritable destination", fit)
		}
	}
}

// withDimensions rewrites the dimensions declared in the header of the PNG file path, without changing its pixels.
func withDimensions(t *testing.T, path string, width, height uint32) {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// The IHDR chunk follows the 8 bytes of the signature: length (4), type (4), width (4), height (4), 5 bytes, CRC.
	binary.BigEndian.PutUint32(b[16:20], width)
	binary.BigEndian.PutUint32(b[20:24], height)
	binary.BigEndian.PutUint32(b[29:33], crc32.ChecksumIEEE(b[12:29]))

	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSave_TooManyPixels(t *testing.T) {
	t.Parallel()

	src := writePNG(t, t.TempDir(), "bomb.png", 2, 2)
	withDimensions(t, src, 100_000, 100_000)

	if _, err := save(src, t.TempDir(), 10, 10, false, false, true); !errors.Is(err, ErrTooManyPixels) || !errors.Is(err, ErrInvalidImage) {
		t.Errorf("save() error = %v, want ErrTooManyPixels, an ErrInvalidImage", err)
	}
}

func TestSave_InvalidHeader(t *testing.T) {
	t.Parallel()

	src := filepath.Join(t.TempDir(), "text.png")
	if err := os.WriteFile(src, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := save(src, t.TempDir(), 10, 10, false, false, true); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("save() error = %v, want ErrInvalidImage for an unreadable header", err)
	}
	// A missing file is a fault of the server, not of the client.
	if _, err := save(filepath.Join(t.TempDir(), "missing.png"), t.TempDir(), 10, 10, false, false, true); err == nil || errors.Is(err, ErrInvalidImage) {
		t.Errorf("save() error = %v, want an error other than ErrInvalidImage for a missing file", err)
	}
}

func TestSave_InvalidImage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	corrupted := writePNG(t, dir, "corrupted.png", 20, 20)
	b, err := os.ReadFile(corrupted)
	if err != nil {
		t.Fatal(err)
	}
	// The header is kept, the pixels are cut.
	if err := os.WriteFile(corrupted, b[:60], 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.png")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for name, src := range map[string]string{
		"corrupted pixels":      corrupted,
		"empty file":            empty,
		"no extension":          writePNG(t, dir, "photo", 20, 20),
		"unsupported extension": writePNG(t, dir, "photo.png.exe", 20, 20),
	} {
		dest := t.TempDir()
		if _, err := save(src, dest, 10, 10, false, false, true); !errors.Is(err, ErrInvalidImage) {
			t.Errorf("%s: save() error = %v, want ErrInvalidImage", name, err)
		}
		if entries, _ := os.ReadDir(dest); len(entries) != 0 {
			t.Errorf("%s: %d files saved, want none", name, len(entries))
		}
	}
}
