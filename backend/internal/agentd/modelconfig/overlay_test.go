package modelconfig

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMissingReturnsZero(t *testing.T) {
	store := New(filepath.Join(t.TempDir(), "missing.json"))
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Model != "" || len(cfg.Providers) != 0 {
		t.Fatalf("Load() = %+v, want zero config", cfg)
	}
}

func TestEnsureCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "opencode-managed.json")
	if err := New(path).Ensure(); err != nil {
		t.Fatalf("Ensure() error = %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("overlay not created: %v", err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode-managed.json")
	store := New(path)
	cfg := Config{
		Model:     "p/m",
		Providers: map[string]Provider{"p": NewProvider("p", "P", "https://x/v1", "m", "M")},
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Model != "p/m" || got.Providers["p"].Models["m"].Name != "M" {
		t.Fatalf("roundtrip = %+v", got)
	}
}

func TestSaveLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	store := New(filepath.Join(dir, "opencode-managed.json"))
	if err := store.Save(Config{}); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "opencode-managed.json" {
		t.Fatalf("state dir contains %v, want only the overlay", entries)
	}
}

func TestNewProvider(t *testing.T) {
	got := NewProvider("proxy", "Proxy", "https://x/v1", "m1", "Model One")
	if got.Name != "Proxy" || got.Package != aiProviderPackage {
		t.Fatalf("provider = %+v", got)
	}
	if got.Settings.BaseURL != "https://x/v1" {
		t.Fatalf("baseURL = %q", got.Settings.BaseURL)
	}
	model, ok := got.Models["m1"]
	if !ok || model.ModelID != "m1" || model.Name != "Model One" {
		t.Fatalf("models = %+v", got.Models)
	}
}

func TestValidateProviderID(t *testing.T) {
	tests := []struct {
		id      string
		wantErr bool
	}{
		{"deepseek", false},
		{"my-proxy", false},
		{"0proxy", false},
		{"A", true},
		{"-x", true},
		{"a_b", true},
		{"", true},
		{strings.Repeat("a", 64), false},
		{strings.Repeat("a", 65), true},
	}
	for _, tt := range tests {
		err := ValidateProviderID(tt.id)
		if (err != nil) != tt.wantErr {
			t.Errorf("ValidateProviderID(%q) error = %v, wantErr %v", tt.id, err, tt.wantErr)
		}
	}
}

func TestValidateBaseURL(t *testing.T) {
	tests := []struct {
		raw     string
		wantErr bool
	}{
		{"https://x/v1", false},
		{"http://127.0.0.1:1/v1", false},
		{"ftp://x", true},
		{"file:///x", true},
		{"https://", true},
		{"", true},
	}
	for _, tt := range tests {
		err := ValidateBaseURL(tt.raw)
		if (err != nil) != tt.wantErr {
			t.Errorf("ValidateBaseURL(%q) error = %v, wantErr %v", tt.raw, err, tt.wantErr)
		}
	}
}

// TestLoadReportsReadError 保证缺失文件以外的读取失败不会被 Ensure 当成「需要创建」。
func TestLoadReportsReadError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode-managed.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := New(path).Load()
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load() error = %v, want a read error", err)
	}
}
