package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveImageSource(t *testing.T) {
	raw, _, err := resolveImageSource("")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]string
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	pixel, err := base64.StdEncoding.DecodeString(fixture["data"])
	if err != nil || fixture["type"] != "base64" || fixture["media_type"] != "image/png" {
		t.Fatalf("invalid default image source: %s, %v", raw, err)
	}
	if _, err := png.Decode(bytes.NewReader(pixel)); err != nil {
		t.Fatalf("default image cannot be decoded: %v", err)
	}
	file := filepath.Join(t.TempDir(), "pixel.PNG")
	if err := os.WriteFile(file, pixel, 0o600); err != nil {
		t.Fatal(err)
	}
	local, _, err := resolveImageSource(file)
	if err != nil || !bytes.Equal(local, raw) {
		t.Fatalf("local source = %s, %v", local, err)
	}
	remote, _, err := resolveImageSource("https://example.com/sample.png")
	if err != nil || string(remote) != `{"type":"url","url":"https://example.com/sample.png"}` {
		t.Fatalf("remote source = %s, %v", remote, err)
	}
}
