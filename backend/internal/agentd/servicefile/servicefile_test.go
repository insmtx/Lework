package servicefile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteReadRoundTrip(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	info := Info{URL: "http://127.0.0.1:4096", Password: "secret", Port: 4096, PID: 42}
	if err := Write(info); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	path, err := Path()
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat service file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("service file mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat service dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("service dir mode = %o, want 700", got)
	}

	got, err := Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if got.Updated.IsZero() {
		t.Fatal("Read().Updated is zero, want the write timestamp")
	}
	got.Updated = info.Updated
	if got != info {
		t.Fatalf("Read() = %+v, want %+v", got, info)
	}
}

func TestLoadOrCreatePasswordPersistsValue(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	got, err := LoadOrCreatePassword("first")
	if err != nil {
		t.Fatalf("LoadOrCreatePassword() error = %v", err)
	}
	if got != "first" {
		t.Fatalf("LoadOrCreatePassword() = %q, want first", got)
	}

	again, err := LoadOrCreatePassword("second")
	if err != nil {
		t.Fatalf("LoadOrCreatePassword() second error = %v", err)
	}
	if again != "first" {
		t.Fatalf("LoadOrCreatePassword() = %q, want the persisted first", again)
	}

	path := filepath.Join(stateHome, "lework", "opencode-password")
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat password file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("password file mode = %o, want 600", got)
	}
}

func TestLoadOrCreatePasswordRejectsEmptyCandidate(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if _, err := LoadOrCreatePassword(""); err == nil {
		t.Fatal("LoadOrCreatePassword() error = nil, want a validation error")
	}
}

func TestWriteRejectsMissingURLOrPassword(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	tests := []struct {
		name string
		info Info
	}{
		{name: "missing url", info: Info{Password: "secret"}},
		{name: "missing password", info: Info{URL: "http://127.0.0.1:4096"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Write(tt.info); err == nil {
				t.Fatal("Write() error = nil, want validation error")
			}
		})
	}
}

func TestReadMissingFileIsNotExist(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if _, err := Read(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read() error = %v, want fs.ErrNotExist", err)
	}
}

func TestReadRejectsInvalidContent(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	path, err := Path()
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write invalid service file: %v", err)
	}

	_, err = Read()
	if err == nil {
		t.Fatal("Read() error = nil, want invalid content error")
	}
	if !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("Read() error = %v, want an invalid-content error", err)
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if err := Remove(); err != nil {
		t.Fatalf("Remove() on missing file error = %v, want nil", err)
	}
	if err := Write(Info{URL: "http://127.0.0.1:4096", Password: "secret", Port: 4096}); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := Remove(); err != nil {
			t.Fatalf("Remove() call %d error = %v, want nil", i+1, err)
		}
	}
}

func TestPathUsesXDGStateHome(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	path, err := Path()
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}
	want := filepath.Join(stateHome, "lework", "opencode-service.json")
	if path != want {
		t.Fatalf("Path() = %q, want %q", path, want)
	}
}

func TestPathFallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)

	path, err := Path()
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}
	want := filepath.Join(home, ".local", "state", "lework", "opencode-service.json")
	if path != want {
		t.Fatalf("Path() = %q, want %q", path, want)
	}
}

func TestManagedConfigPathUsesXDGState(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	path, err := ManagedConfigPath()
	if err != nil {
		t.Fatalf("ManagedConfigPath() error = %v", err)
	}
	want := filepath.Join(stateHome, "lework", "opencode-managed.json")
	if path != want {
		t.Fatalf("ManagedConfigPath() = %q, want %q", path, want)
	}
}

func TestCodexWriteReadRoundTrip(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	info := CodexInfo{URL: "http://127.0.0.1:4222", Token: "secret", PID: 42}
	if err := WriteCodex(info); err != nil {
		t.Fatalf("WriteCodex() error = %v", err)
	}

	path := filepath.Join(stateHome, "lework", "codex-service.json")
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat codex service file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("codex service file mode = %o, want 600", got)
	}

	got, err := ReadCodex()
	if err != nil {
		t.Fatalf("ReadCodex() error = %v", err)
	}
	if got.Updated.IsZero() {
		t.Fatal("ReadCodex().Updated is zero, want the write timestamp")
	}
	got.Updated = info.Updated
	if got != info {
		t.Fatalf("ReadCodex() = %+v, want %+v", got, info)
	}
}

func TestCodexWriteRejectsMissingURLOrToken(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	tests := []struct {
		name string
		info CodexInfo
	}{
		{name: "missing url", info: CodexInfo{Token: "secret"}},
		{name: "missing token", info: CodexInfo{URL: "http://127.0.0.1:4222"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := WriteCodex(tt.info); err == nil {
				t.Fatal("WriteCodex() error = nil, want validation error")
			}
		})
	}
}

func TestCodexReadMissingFileIsNotExist(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if _, err := ReadCodex(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadCodex() error = %v, want fs.ErrNotExist", err)
	}
}

func TestCodexReadRejectsInvalidContent(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	dir := filepath.Join(stateHome, "lework")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create codex state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "codex-service.json"), []byte(`{"url":"http://127.0.0.1:4222"}`), 0o600); err != nil {
		t.Fatalf("write codex service file: %v", err)
	}

	if _, err := ReadCodex(); err == nil {
		t.Fatal("ReadCodex() error = nil, want invalid content error")
	}
}

func TestCodexRemoveIsIdempotent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if err := RemoveCodex(); err != nil {
		t.Fatalf("RemoveCodex() on missing file error = %v, want nil", err)
	}
	if err := WriteCodex(CodexInfo{URL: "http://127.0.0.1:4222", Token: "secret"}); err != nil {
		t.Fatalf("WriteCodex() error = %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := RemoveCodex(); err != nil {
			t.Fatalf("RemoveCodex() call %d error = %v, want nil", i+1, err)
		}
	}
}

func TestCodexLoadOrCreateTokenPersistsValue(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	got, err := LoadOrCreateCodexToken("first")
	if err != nil {
		t.Fatalf("LoadOrCreateCodexToken() error = %v", err)
	}
	if got != "first" {
		t.Fatalf("LoadOrCreateCodexToken() = %q, want first", got)
	}

	again, err := LoadOrCreateCodexToken("second")
	if err != nil {
		t.Fatalf("LoadOrCreateCodexToken() second error = %v", err)
	}
	if again != "first" {
		t.Fatalf("LoadOrCreateCodexToken() = %q, want the persisted first", again)
	}

	path, err := CodexTokenPath()
	if err != nil {
		t.Fatalf("CodexTokenPath() error = %v", err)
	}
	want := filepath.Join(stateHome, "lework", "codex-ws-token")
	if path != want {
		t.Fatalf("CodexTokenPath() = %q, want %q", path, want)
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat codex token file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("codex token file mode = %o, want 600", got)
	}
}

func TestCodexLoadOrCreateTokenRejectsEmptyCandidate(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if _, err := LoadOrCreateCodexToken(""); err == nil {
		t.Fatal("LoadOrCreateCodexToken() error = nil, want a validation error")
	}
}

func TestReadOpenCodePassesThroughSharedService(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	dir := filepath.Join(stateHome, "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create opencode state dir: %v", err)
	}
	payload := `{"id":"svc","version":"2.2.7","url":"http://127.0.0.1:49374","pid":42,` +
		`"password":"shared-secret"}`
	if err := os.WriteFile(filepath.Join(dir, "service.json"), []byte(payload), 0o600); err != nil {
		t.Fatalf("write opencode service file: %v", err)
	}

	got, err := ReadOpenCode()
	if err != nil {
		t.Fatalf("ReadOpenCode() error = %v", err)
	}
	if got.URL != "http://127.0.0.1:49374" || got.Password != "shared-secret" {
		t.Fatalf("ReadOpenCode() = %+v, want the registered endpoint", got)
	}
	if got.PID != 42 {
		t.Fatalf("ReadOpenCode().PID = %d, want 42", got.PID)
	}
}

func TestReadOpenCodeMissingFileIsNotExist(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	if _, err := ReadOpenCode(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadOpenCode() error = %v, want fs.ErrNotExist", err)
	}
}

// 老版本只写密码、不写 URL；这种文件不能拿来 attach，必须当成不可用，
// 否则 agent 会拿空地址去健康检查。
func TestDshServiceFileRoundTripAndPermissions(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	info := DshInfo{URL: "http://127.0.0.1:4098/?token=abc", Token: "abc", Port: 4098, PID: 42}
	if err := WriteDsh(info); err != nil {
		t.Fatal(err)
	}
	got, err := ReadDsh()
	if err != nil || got.Token != "abc" || got.Port != 4098 {
		t.Fatalf("read = %+v, err = %v", got, err)
	}
	path, _ := statePath(dshFileName)
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", fi.Mode().Perm())
	}
	if err := RemoveDsh(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDsh(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("after remove err = %v", err)
	}
}

func TestDshWriteRejectsMissingURLOrToken(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	tests := []struct {
		name string
		info DshInfo
	}{
		{name: "missing url", info: DshInfo{Token: "secret"}},
		{name: "missing token", info: DshInfo{URL: "http://127.0.0.1:4098"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := WriteDsh(tt.info); err == nil {
				t.Fatal("WriteDsh() error = nil, want validation error")
			}
		})
	}
}

func TestDshReadRejectsInvalidContent(t *testing.T) {
	tests := []struct {
		name    string
		payload string
	}{
		{name: "missing url", payload: `{"token":"secret"}`},
		{name: "missing token", payload: `{"url":"http://127.0.0.1:4098"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateHome := t.TempDir()
			t.Setenv("XDG_STATE_HOME", stateHome)
			path, err := statePath(dshFileName)
			if err != nil {
				t.Fatalf("statePath() error = %v", err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatalf("create dsh state dir: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.payload), 0o600); err != nil {
				t.Fatalf("write dsh service file: %v", err)
			}

			if _, err := ReadDsh(); err == nil {
				t.Fatal("ReadDsh() error = nil, want invalid content error")
			}
		})
	}
}

func TestWriteAndReadControlPlane(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := WriteControlPlane("ws://127.0.0.1:8787/api/agent/connect"); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := ReadControlPlane()
	if err != nil || got != "http://127.0.0.1:8787" {
		t.Fatalf("read = %q, %v", got, err)
	}
}

func TestNormalizeControlPlaneURL(t *testing.T) {
	tests := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{raw: "ws://127.0.0.1:8787/api/agent/connect?x=1", want: "http://127.0.0.1:8787"},
		{raw: "wss://cp.example.com/api/agent/connect", want: "https://cp.example.com"},
		{raw: "https://cp.example.com/", want: "https://cp.example.com"},
		{raw: "", wantErr: true},
		{raw: "ftp://cp.example.com", wantErr: true},
		{raw: "://missing-scheme", wantErr: true},
	}
	for _, tt := range tests {
		got, err := NormalizeControlPlaneURL(tt.raw)
		if tt.wantErr {
			if err == nil {
				t.Fatalf("NormalizeControlPlaneURL(%q) = %q, want error", tt.raw, got)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Fatalf("NormalizeControlPlaneURL(%q) = %q, %v, want %q", tt.raw, got, err, tt.want)
		}
	}
}

func TestReadOpenCodeRejectsMissingURL(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	dir := filepath.Join(stateHome, "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create opencode state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "service.json"), []byte(`{"password":"secret"}`), 0o600); err != nil {
		t.Fatalf("write opencode service file: %v", err)
	}

	if _, err := ReadOpenCode(); err == nil {
		t.Fatal("ReadOpenCode() error = nil, want invalid endpoint error")
	}
}
