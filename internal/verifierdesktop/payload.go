package verifierdesktop

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The PE overlay contains a ZIP followed by its uint64 length and this magic.
const PayloadMagic = "CONGRID-WINDOWS-V1"

type Manifest struct {
	Version string            `json:"version"`
	Arch    string            `json:"arch"`
	Files   map[string]string `json:"files"`
}

func OpenPayload(f *os.File) (*zip.Reader, int64, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	footer := make([]byte, 8+len(PayloadMagic))
	if _, err := f.ReadAt(footer, info.Size()-int64(len(footer))); err != nil {
		return nil, 0, err
	}
	if string(footer[8:]) != PayloadMagic {
		return nil, 0, fmt.Errorf("installer payload missing")
	}
	size := binary.LittleEndian.Uint64(footer[:8])
	if size == 0 || size > uint64(info.Size()-int64(len(footer))) {
		return nil, 0, fmt.Errorf("invalid payload size")
	}
	offset := info.Size() - int64(len(footer)) - int64(size)
	z, err := zip.NewReader(io.NewSectionReader(f, offset, int64(size)), int64(size))
	return z, offset, err
}

// Extraction is allowlisted by the hash manifest, rejects traversal, duplicate
// names and symlinks, and is always done into an empty staging directory.
func Extract(z *zip.Reader, dir string) (Manifest, error) {
	var m Manifest
	mf, err := z.Open("manifest.json")
	if err != nil {
		return m, err
	}
	err = json.NewDecoder(io.LimitReader(mf, 1<<20)).Decode(&m)
	mf.Close()
	if err != nil {
		return m, err
	}
	if len(m.Files) == 0 {
		return m, fmt.Errorf("empty manifest")
	}
	seen := map[string]bool{}
	for _, f := range z.File {
		if f.Name == "manifest.json" {
			continue
		}
		name := f.Name
		lower := strings.ToLower(name)
		want, ok := m.Files[name]
		if !ok || seen[lower] || strings.ContainsAny(name, "\\:") || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || f.Mode()&os.ModeSymlink != 0 {
			return m, fmt.Errorf("unsafe or unexpected payload file: %q", name)
		}
		seen[lower] = true
		if f.UncompressedSize64 > 512<<20 {
			return m, fmt.Errorf("payload file too large")
		}
		r, err := f.Open()
		if err != nil {
			return m, err
		}
		h := sha256.New()
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			r.Close()
			return m, err
		}
		w, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			r.Close()
			return m, err
		}
		_, copyErr := io.Copy(io.MultiWriter(w, h), r)
		closeErr := w.Close()
		r.Close()
		if copyErr != nil {
			return m, copyErr
		}
		if closeErr != nil {
			return m, closeErr
		}
		if hex.EncodeToString(h.Sum(nil)) != want {
			return m, fmt.Errorf("checksum mismatch: %s", name)
		}
	}
	if len(seen) != len(m.Files) {
		return m, fmt.Errorf("payload missing manifest files")
	}
	return m, nil
}
