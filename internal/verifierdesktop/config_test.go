package verifierdesktop

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRoundtripPreservesAdvancedOptions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Unicode 空格")
	path := filepath.Join(dir, "config.json")
	s := Defaults()
	s.Address = "congrid1testaddress"
	if err := Save(path, dir, dir, s); err != nil {
		t.Fatal(err)
	}
	_, doc, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	doc["drand"] = map[string]any{"disabled": true}
	doc["submit"].(map[string]any)["fees"] = "100ucongrid"
	delete(doc["submit"].(map[string]any), "gas_prices")
	b, _ := json.Marshal(doc)
	if err := WriteAtomic(path, b); err != nil {
		t.Fatal(err)
	}
	s.GRPC = "node.example:9090"
	if err := Save(path, dir, dir, s); err != nil {
		t.Fatal(err)
	}
	got, doc, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != s || doc["drand"].(map[string]any)["disabled"] != true {
		t.Fatal("lost configuration")
	}
	if _, ok := doc["submit"].(map[string]any)["gas_prices"]; ok {
		t.Fatal("conflicting fee flags")
	}
}

func TestHealthURLRejectsRemoteAndInvalidPorts(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:9200", "example.com:80", "127.0.0.1:0", "127.0.0.1:99999", "127.0.0.1:notaport", "[::]:9200"} {
		if _, err := HealthURL(addr); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:9200", "[::1]:9200"} {
		if _, err := HealthURL(addr); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtractRejectsTamperingAndTraversal(t *testing.T) {
	for _, tc := range []struct {
		name, hash string
		valid      bool
	}{
		{"bin/app.exe", fmt.Sprintf("%x", sha256.Sum256([]byte("payload"))), true},
		{"bin/app.exe", "bad", false},
		{"../escape.exe", "bad", false},
		{"..\\escape.exe", "bad", false},
		{"C:/escape.exe", "bad", false},
	} {
		t.Run(tc.name+tc.hash[:3], func(t *testing.T) {
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			mf, _ := w.Create("manifest.json")
			json.NewEncoder(mf).Encode(Manifest{Files: map[string]string{tc.name: tc.hash}})
			f, _ := w.Create(tc.name)
			f.Write([]byte("payload"))
			w.Close()
			z, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			_, err := Extract(z, t.TempDir())
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestMalformedConfigIsNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte("broken"), 0600)
	s := Defaults()
	s.Address = "congrid1test"
	if err := Save(path, "bin", "data", s); err == nil {
		t.Fatal("overwrote invalid config")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "broken" {
		t.Fatal("changed invalid config")
	}
}

func TestInstallerOverlayRoundtrip(t *testing.T) {
	var payload bytes.Buffer
	z := zip.NewWriter(&payload)
	manifest, _ := z.Create("manifest.json")
	json.NewEncoder(manifest).Encode(Manifest{Version: "test", Arch: "amd64", Files: map[string]string{"app.exe": fmt.Sprintf("%x", sha256.Sum256([]byte("binary")))}})
	f, _ := z.Create("app.exe")
	f.Write([]byte("binary"))
	z.Close()
	path := filepath.Join(t.TempDir(), "setup.exe")
	base := []byte("MZ fake bootstrap")
	image := append(append([]byte{}, base...), payload.Bytes()...)
	image = binary.LittleEndian.AppendUint64(image, uint64(payload.Len()))
	image = append(image, []byte(PayloadMagic)...)
	if err := os.WriteFile(path, image, 0600); err != nil {
		t.Fatal(err)
	}
	handle, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	reader, offset, err := OpenPayload(handle)
	if err != nil || offset != int64(len(base)) {
		t.Fatalf("overlay: %d %v", offset, err)
	}
	out := t.TempDir()
	if _, err := Extract(reader, out); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(out, "app.exe")); err != nil || string(b) != "binary" {
		t.Fatalf("extraction: %q %v", b, err)
	}
}
