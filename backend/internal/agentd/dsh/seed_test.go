package dsh

import (
	"os"
	"path/filepath"
	"testing"
)

// writeFile 写入测试用的源文件，父目录不存在时创建。
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// readFile 读取测试目标文件内容。
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestSeedHomeCopiesOnlyMissing(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "settings.yaml"), "source")
	writeFile(t, filepath.Join(src, ".env"), "SOURCE")
	writeFile(t, filepath.Join(dst, ".env"), "KEEP")

	if err := SeedHome(dst, src); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dst, "settings.yaml")); got != "source" {
		t.Fatalf("settings = %q", got)
	}
	if got := readFile(t, filepath.Join(dst, ".env")); got != "KEEP" {
		t.Fatalf("target must not be overwritten, got %q", got)
	}
	fi, _ := os.Stat(filepath.Join(dst, "settings.yaml"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", fi.Mode().Perm())
	}
}

func TestSeedHomeSkipsMissingSource(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := SeedHome(dst, src); err != nil {
		t.Fatalf("empty source must not error: %v", err)
	}
}

func TestSeedHomeSkipsWhenSourceIsHome(t *testing.T) {
	dir := t.TempDir()
	if err := SeedHome(dir, dir); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultHome(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	got, err := DefaultHome()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(stateHome, "lework", "dsh-home")
	if got != want {
		t.Fatalf("home = %q, want %q", got, want)
	}
}
