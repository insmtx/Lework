package dsh

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// seedFiles 是首次启动允许从既有 DSH_HOME 复制的全部文件，均为相对路径。
// 不递归复制会话等运行时产物，避免把别人的状态带进新 home。
var seedFiles = []string{
	"settings.yaml",
	".credentials.yaml",
	".env",
	"profiles/web/cordis.patch.yml",
}

// DefaultHome 返回 ~/.local/state/lework/dsh-home（遵循 XDG_STATE_HOME）。
func DefaultHome() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); dir != "" {
		return filepath.Join(dir, "lework", "dsh-home"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory for dsh home: %w", err)
	}
	return filepath.Join(home, ".local", "state", "lework", "dsh-home"), nil
}

// SeedHome 在 home 缺少白名单文件时从 source 复制，只补缺失项。
// 播种是尽力而为：源缺失或目标已存在都跳过，绝不覆盖已有配置。
func SeedHome(home, source string) error {
	if filepath.Clean(home) == filepath.Clean(source) {
		return nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create dsh home %s: %w", home, err)
	}

	for _, rel := range seedFiles {
		src := filepath.Join(source, rel)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		dst := filepath.Join(home, rel)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return fmt.Errorf("create dsh config dir for %s: %w", rel, err)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("read seed file %s: %w", src, err)
		}
		if err := writeFileAtomic(dst, data); err != nil {
			return err
		}
	}
	return nil
}

// writeFileAtomic 在同一目录写临时文件再改名，读者永远看不到半写状态。
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	// CreateTemp 已按 0600 创建，凭证文件不会短暂暴露给其他用户。
	f, err := os.CreateTemp(dir, ".seed-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("write temp file %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp file %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return fmt.Errorf("rename %s to %s: %w", tmp, path, err)
	}
	return nil
}
