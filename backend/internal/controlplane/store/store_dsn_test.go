package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteFileDSNUsesConcurrencyPragmas(t *testing.T) {
	dsn, err := sqliteDSN(filepath.Join(t.TempDir(), "controlplane.db"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dsn, "_pragma=busy_timeout(5000)") {
		t.Fatalf("dsn = %q", dsn)
	}
	if !strings.Contains(dsn, "_pragma=journal_mode(WAL)") {
		t.Fatalf("dsn = %q", dsn)
	}
}

func TestSQLiteMemoryDSNStaysInMemory(t *testing.T) {
	dsn, err := sqliteDSN(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dsn, "busy_timeout") || strings.Contains(dsn, "journal_mode") {
		t.Fatalf("memory dsn should not set file pragmas: %q", dsn)
	}
	if !strings.Contains(dsn, "mode=memory") || !strings.Contains(dsn, "cache=shared") {
		t.Fatalf("memory dsn = %q", dsn)
	}
}
