package server

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestEncodeQRCodeDataURL_returnsPNGDataURL(t *testing.T) {
	got, err := (&App{}).EncodeQRCodeDataURL("uxmusic://pair?v=2")
	if err != nil {
		t.Fatalf("EncodeQRCodeDataURL: %v", err)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("want %q prefix, got %.40q", prefix, got)
	}
	png, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(got, prefix))
	if err != nil {
		t.Fatalf("payload is not base64: %v", err)
	}
	if !bytes.HasPrefix(png, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("payload is not a PNG")
	}
}

func TestEncodeQRCodeDataURL_rejectsEmptyText(t *testing.T) {
	if _, err := (&App{}).EncodeQRCodeDataURL(""); err == nil {
		t.Fatal("want an error for empty text")
	}
}
