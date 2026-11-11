package main

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestResolveStartDataDirPrecedence(t *testing.T) {
	base := func() (string, error) { return "/base/config", nil }
	explicit := filepath.Join(t.TempDir(), "ux-music-next")

	tests := []struct {
		name      string
		config    string
		persisted string
		env       string
		want      string
	}{
		{
			name:      "start config path wins over persisted and env",
			config:    `{"userDataPath":"` + explicit + `"}`,
			persisted: "/persisted",
			env:       "/env",
			want:      explicit,
		},
		{
			name:      "nil config keeps persisted over env",
			config:    "",
			persisted: "/persisted",
			env:       "/env",
			want:      "/persisted",
		},
		{
			name:      "nil config without persisted uses env",
			config:    "",
			persisted: "",
			env:       "/env",
			want:      "/env",
		},
		{
			name:      "nothing set uses default base",
			config:    "",
			persisted: "",
			env:       "",
			want:      "/base/config/ux-music",
		},
		{
			name:      "empty userDataPath is treated as absent",
			config:    `{"userDataPath":""}`,
			persisted: "/persisted",
			env:       "",
			want:      "/persisted",
		},
		{
			name:      "config without the key keeps the old order",
			config:    `{"other":1}`,
			persisted: "",
			env:       "/env",
			want:      "/env",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveStartDataDir([]byte(tt.config), tt.persisted, tt.env, base)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveStartDataDirRejectsBadConfig(t *testing.T) {
	base := func() (string, error) { return "/base/config", nil }
	tests := map[string]string{
		"relative path": `{"userDataPath":"relative/ux-music-next"}`,
		"non-string":    `{"userDataPath":42}`,
		"invalid json":  `{"userDataPath":`,
		"null config":   `null`,
		"dot-relative":  `{"userDataPath":"./ux-music-next"}`,
	}
	for name, config := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := resolveStartDataDir([]byte(config), "", "", base)
			if !errors.Is(err, errInvalidStartConfig) {
				t.Fatalf("want errInvalidStartConfig, got %v", err)
			}
		})
	}
}

func TestResolveStartDataDirExplicitPathDoesNotNeedUserConfigDir(t *testing.T) {
	failing := func() (string, error) { return "", errors.New("no config dir") }
	explicit := filepath.Join(t.TempDir(), "ux-music-next")
	got, err := resolveStartDataDir([]byte(`{"userDataPath":"`+explicit+`"}`), "", "", failing)
	if err != nil || got != explicit {
		t.Fatalf("got %q, %v; want %q, nil", got, err, explicit)
	}
}

func TestResolveStartDataDirDefaultFailureIsReported(t *testing.T) {
	failing := func() (string, error) { return "", errors.New("no config dir") }
	if _, err := resolveStartDataDir(nil, "", "", failing); err == nil {
		t.Fatal("want error when the default base cannot be resolved")
	}
}
