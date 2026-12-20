package handler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

func commandParams(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return encoded
}

func isolateCommandDirs(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("CODEX_HOME", filepath.Join(tmp, "codex-home"))
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	return tmp
}

func commandEntryList(t *testing.T, h *Handler, params string) CommandList {
	t.Helper()
	result, err := h.Handle(context.Background(), "command.list", rawJSON(params))
	if err != nil {
		t.Fatalf("command.list: %v", err)
	}
	list, ok := result.(CommandList)
	if !ok {
		t.Fatalf("command.list result type = %T, want CommandList", result)
	}
	return list
}

func findCommandEntry(list CommandList, name string) (CommandEntry, bool) {
	for _, entry := range list.Commands {
		if entry.Name == name {
			return entry, true
		}
	}
	return CommandEntry{}, false
}

func TestCommandOpenCodeGlobalLifecycle(t *testing.T) {
	tmp := isolateCommandDirs(t)
	configDir := filepath.Join(tmp, "config")
	oc := &fakeOpenCode{commands: []opencode.Command{
		{Name: "review", Description: "builtin review"},
		{Name: "help", Description: "show help"},
	}}
	h := New(oc, fakeSupervisor{})

	savedResult, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"opencode","scope":"global","name":"review",`+
			`"description":"Fix \"bugs\"\n\\ fast","prompt":"Review $ARGUMENTS\n"}`))
	if err != nil {
		t.Fatalf("command.save: %v", err)
	}
	saved, ok := savedResult.(CommandEntry)
	if !ok {
		t.Fatalf("command.save result type = %T, want CommandEntry", savedResult)
	}
	if saved.Name != "review" || saved.Scope != "global" || saved.Source != "custom" || !saved.Editable {
		t.Fatalf("saved = %+v", saved)
	}
	if saved.Description != `Fix "bugs" \ fast` {
		t.Fatalf("description = %q", saved.Description)
	}

	path := filepath.Join(configDir, "opencode", "commands", "review.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read saved command: %v", err)
	}
	wantContent := "---\ndescription: \"Fix \\\"bugs\\\" \\\\ fast\"\n---\n\nReview $ARGUMENTS\n"
	if string(data) != wantContent {
		t.Fatalf("saved content = %q, want %q", string(data), wantContent)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o, want 644", info.Mode().Perm())
	}

	if _, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"opencode","scope":"global","name":"review","description":"other","prompt":"overwrite"}`)); !errors.Is(err, ErrCommandExists) {
		t.Fatalf("duplicate save error = %v, want ErrCommandExists", err)
	}

	editedResult, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"opencode","scope":"global","name":"review","description":"Updated",`+
			`"prompt":"New prompt\n\n$ARGUMENTS","overwrite":true}`))
	if err != nil {
		t.Fatalf("overwrite save: %v", err)
	}
	edited, ok := editedResult.(CommandEntry)
	if !ok || edited.Description != "Updated" || !edited.Editable {
		t.Fatalf("edited = %+v, type=%T", editedResult, editedResult)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("read edited command: %v", err)
	}
	wantEdited := "---\ndescription: \"Updated\"\n---\n\nNew prompt\n\n$ARGUMENTS\n"
	if string(data) != wantEdited {
		t.Fatalf("edited content = %q, want %q", string(data), wantEdited)
	}
	if _, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"opencode","scope":"global","name":"missing","description":"d","prompt":"p","overwrite":true}`)); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("overwrite missing error = %v, want ErrCommandNotFound", err)
	}

	legacyDir := filepath.Join(configDir, "opencode", "command")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "legacy.md"),
		[]byte("---\ndescription: Old one\n---\n\nLegacy body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	list := commandEntryList(t, h, `{"engine":"opencode","scope":"global"}`)
	if len(list.Commands) != 3 {
		t.Fatalf("commands = %+v", list.Commands)
	}
	if list.Commands[0].Name != "help" || list.Commands[1].Name != "legacy" || list.Commands[2].Name != "review" {
		t.Fatalf("command order = %+v", list.Commands)
	}
	help := list.Commands[0]
	if help.Source != "builtin" || help.Editable || help.Description != "show help" {
		t.Fatalf("builtin entry = %+v", help)
	}
	if list.Commands[2].Description != "Updated" || list.Commands[2].Prompt != "New prompt\n\n$ARGUMENTS" {
		t.Fatalf("custom entry = %+v", list.Commands[2])
	}
	if help.Prompt != "" {
		t.Fatalf("builtin prompt should be empty: %+v", help)
	}

	if _, err := h.Handle(context.Background(), "command.delete", rawJSON(
		`{"engine":"opencode","scope":"global","name":"legacy"}`)); err != nil {
		t.Fatalf("delete legacy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "legacy.md")); !os.IsNotExist(err) {
		t.Fatalf("legacy file still present: %v", err)
	}
	if _, err := h.Handle(context.Background(), "command.delete", rawJSON(
		`{"engine":"opencode","scope":"global","name":"legacy"}`)); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("second delete error = %v, want ErrCommandNotFound", err)
	}
	if _, err := h.Handle(context.Background(), "command.delete", rawJSON(
		`{"engine":"opencode","scope":"global","name":"help"}`)); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("delete builtin error = %v, want ErrCommandNotFound", err)
	}
}

func TestCommandOpenCodeProjectScope(t *testing.T) {
	tmp := isolateCommandDirs(t)
	root := filepath.Join(tmp, "work")
	project := filepath.Join(root, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	oc := &fakeOpenCode{commands: []opencode.Command{{Name: "builtin", Description: "built in"}}}
	h := New(oc, fakeSupervisor{}, WithWorkspaceRoots(root))

	params := `{"engine":"opencode","scope":"project","directory":"` + filepath.ToSlash(project) +
		`","name":"projectfix","description":"Project fix","prompt":"Fix project"}`
	if _, err := h.Handle(context.Background(), "command.save", rawJSON(params)); err != nil {
		t.Fatalf("save project command: %v", err)
	}
	path := filepath.Join(project, ".opencode", "commands", "projectfix.md")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("project command not written: %v", err)
	}

	listParams := `{"engine":"opencode","scope":"project","directory":"` + filepath.ToSlash(project) + `"}`
	list := commandEntryList(t, h, listParams)
	if len(list.Commands) != 2 {
		t.Fatalf("commands = %+v", list.Commands)
	}
	custom, ok := findCommandEntry(list, "projectfix")
	if !ok || !custom.Editable || custom.Source != "custom" {
		t.Fatalf("custom entry = %+v", custom)
	}
	if oc.commandsDirectory != project {
		t.Fatalf("ListCommands directory = %q, want %q", oc.commandsDirectory, project)
	}

	outside := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideParams := `{"engine":"opencode","scope":"project","directory":"` + filepath.ToSlash(outside) + `"}`
	if _, err := h.Handle(context.Background(), "command.list", rawJSON(outsideParams)); err == nil {
		t.Fatal("command.list outside workspace root succeeded")
	}
	if _, err := h.Handle(context.Background(), "command.save", commandParams(t, CommandSaveParams{
		Engine: "opencode", Scope: "project", Directory: outside,
		Name: "escape", Description: "d", Prompt: "p",
	})); err == nil {
		t.Fatal("command.save outside workspace root succeeded")
	}
	if _, err := h.Handle(context.Background(), "command.delete", commandParams(t, CommandDeleteParams{
		Engine: "opencode", Scope: "project", Directory: outside, Name: "escape",
	})); err == nil {
		t.Fatal("command.delete outside workspace root succeeded")
	}
}

func TestCommandOverwriteLegacyFileInPlace(t *testing.T) {
	tmp := isolateCommandDirs(t)
	legacyDir := filepath.Join(tmp, "config", "opencode", "command")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(legacyDir, "old.md")
	if err := os.WriteFile(legacyPath, []byte("Old body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	if _, err := h.Handle(context.Background(), "command.save", commandParams(t, CommandSaveParams{
		Engine: "opencode", Scope: "global", Name: "old",
		Description: "Legacy", Prompt: "New body", Overwrite: true,
	})); err != nil {
		t.Fatalf("overwrite legacy: %v", err)
	}
	data, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "---\ndescription: \"Legacy\"\n---\n\nNew body\n" {
		t.Fatalf("legacy content = %q", string(data))
	}
	if _, err := os.Stat(filepath.Join(tmp, "config", "opencode", "commands", "old.md")); !os.IsNotExist(err) {
		t.Fatalf("overwrite created duplicate primary file: %v", err)
	}
}

func TestCommandPiAndCodexScopes(t *testing.T) {
	tmp := isolateCommandDirs(t)
	root := filepath.Join(tmp, "work")
	project := filepath.Join(root, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{}, WithWorkspaceRoots(root))

	if _, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"pi","scope":"global","name":"fix","description":"Fix it","prompt":"Fix $ARGUMENTS"}`)); err != nil {
		t.Fatalf("pi global save: %v", err)
	}
	piGlobal := filepath.Join(tmp, "pi-agent", "prompts", "fix.md")
	if _, err := os.Stat(piGlobal); err != nil {
		t.Fatalf("pi global file missing: %v", err)
	}
	piProjectParams := `{"engine":"pi","scope":"project","directory":"` + filepath.ToSlash(project) +
		`","name":"test","description":"Run tests","prompt":"Run tests"}`
	if _, err := h.Handle(context.Background(), "command.save", rawJSON(piProjectParams)); err != nil {
		t.Fatalf("pi project save: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, ".pi", "prompts", "test.md")); err != nil {
		t.Fatalf("pi project file missing: %v", err)
	}
	piList := commandEntryList(t, h, `{"engine":"pi","scope":"global"}`)
	if len(piList.Commands) != 1 || piList.Commands[0].Name != "fix" {
		t.Fatalf("pi global list = %+v", piList.Commands)
	}

	if _, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"codex","scope":"global","name":"explain","description":"Explain code","prompt":"Explain"}`)); err != nil {
		t.Fatalf("codex global save: %v", err)
	}
	codexPath := filepath.Join(tmp, "codex-home", "prompts", "explain.md")
	if _, err := os.Stat(codexPath); err != nil {
		t.Fatalf("codex file missing: %v", err)
	}
	codexList := commandEntryList(t, h, `{"engine":"codex","scope":"global"}`)
	if len(codexList.Commands) != 1 || codexList.Commands[0].Name != "explain" {
		t.Fatalf("codex global list = %+v", codexList.Commands)
	}

	codexProject := `{"engine":"codex","scope":"project","directory":"` + filepath.ToSlash(project) +
		`","name":"nope","description":"d","prompt":"p"}`
	if _, err := h.Handle(context.Background(), "command.save", rawJSON(codexProject)); !errors.Is(err, ErrEngineUnsupported) {
		t.Fatalf("codex project save error = %v, want ErrEngineUnsupported", err)
	}
	if _, err := h.Handle(context.Background(), "command.list", rawJSON(
		`{"engine":"codex","scope":"project","directory":"`+filepath.ToSlash(project)+`"}`)); !errors.Is(err, ErrEngineUnsupported) {
		t.Fatalf("codex project list error = %v, want ErrEngineUnsupported", err)
	}
	if _, err := h.Handle(context.Background(), "command.delete", rawJSON(
		`{"engine":"codex","scope":"project","directory":"`+filepath.ToSlash(project)+`","name":"nope"}`)); !errors.Is(err, ErrEngineUnsupported) {
		t.Fatalf("codex project delete error = %v, want ErrEngineUnsupported", err)
	}

	for _, method := range []string{"command.list", "command.save", "command.delete"} {
		params := `{"engine":"dsh","scope":"global","name":"x","description":"d","prompt":"p"}`
		if _, err := h.Handle(context.Background(), method, rawJSON(params)); !errors.Is(err, ErrEngineUnsupported) {
			t.Fatalf("%s dsh error = %v, want ErrEngineUnsupported", method, err)
		}
	}
}

func TestCommandValidationRejectsInvalidInput(t *testing.T) {
	isolateCommandDirs(t)
	h := New(&fakeOpenCode{}, fakeSupervisor{})

	invalidNames := []string{"", "../escape", "a/b", ".hidden", "has space", strings.Repeat("a", 65), `a\b`}
	for _, name := range invalidNames {
		params := commandParams(t, CommandSaveParams{
			Engine: "opencode", Scope: "global", Name: name, Description: "d", Prompt: "p",
		})
		if _, err := h.Handle(context.Background(), "command.save", params); err == nil {
			t.Fatalf("save accepted invalid name %q", name)
		}
		deleteParams := commandParams(t, CommandDeleteParams{
			Engine: "opencode", Scope: "global", Name: name,
		})
		if _, err := h.Handle(context.Background(), "command.delete", deleteParams); err == nil {
			t.Fatalf("delete accepted invalid name %q", name)
		}
	}

	for _, params := range []string{
		`{"engine":"opencode","name":"x","description":"d","prompt":"p"}`,
		`{"engine":"opencode","scope":"weird","name":"x","description":"d","prompt":"p"}`,
		`{"engine":"opencode","scope":"project","name":"x","description":"d","prompt":"p"}`,
		`{"engine":"unknown","scope":"global","name":"x","description":"d","prompt":"p"}`,
		`{"engine":"opencode","scope":"global","name":"x","description":"d","prompt":"   "}`,
	} {
		if _, err := h.Handle(context.Background(), "command.save", rawJSON(params)); err == nil {
			t.Fatalf("save accepted invalid params %s", params)
		}
	}

	if _, err := h.Handle(context.Background(), "command.delete", rawJSON(
		`{"engine":"opencode","scope":"global","name":"missing"}`)); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("delete missing error = %v, want ErrCommandNotFound", err)
	}

	if _, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"engine":"opencode","scope":"global","name":"plain","description":"","prompt":"Only body"}`)); err != nil {
		t.Fatalf("save without description: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "commands", "plain.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Only body\n" {
		t.Fatalf("content without description = %q", string(data))
	}
}

func TestCommandProjectRejectsSymlinkedManagedDirectory(t *testing.T) {
	tmp := isolateCommandDirs(t)
	root := filepath.Join(tmp, "work")
	project := filepath.Join(root, "proj")
	outside := filepath.Join(tmp, "outside")
	for _, dir := range []string{project, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(project, ".opencode")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{}, WithWorkspaceRoots(root))

	if _, err := h.Handle(context.Background(), "command.list", commandParams(t, CommandListParams{
		Engine: "opencode", Scope: "project", Directory: project,
	})); err == nil {
		t.Fatal("command.list followed symlinked .opencode")
	}
	if _, err := h.Handle(context.Background(), "command.save", commandParams(t, CommandSaveParams{
		Engine: "opencode", Scope: "project", Directory: project,
		Name: "escape", Description: "d", Prompt: "p",
	})); err == nil {
		t.Fatal("command.save followed symlinked .opencode")
	}
	if _, err := h.Handle(context.Background(), "command.delete", commandParams(t, CommandDeleteParams{
		Engine: "opencode", Scope: "project", Directory: project, Name: "victim",
	})); err == nil {
		t.Fatal("command.delete followed symlinked .opencode")
	}
	if _, err := os.Stat(filepath.Join(outside, "commands", "escape.md")); !os.IsNotExist(err) {
		t.Fatalf("outside file was created: %v", err)
	}
}

func TestCommandSaveRefusesDanglingSymlink(t *testing.T) {
	tmp := isolateCommandDirs(t)
	dir := filepath.Join(tmp, "config", "opencode", "commands")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideTarget := filepath.Join(tmp, "outside-target.md")
	if err := os.Symlink(outsideTarget, filepath.Join(dir, "dangling.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	if _, err := h.Handle(context.Background(), "command.save", commandParams(t, CommandSaveParams{
		Engine: "opencode", Scope: "global", Name: "dangling", Description: "d", Prompt: "p",
	})); !errors.Is(err, ErrCommandExists) {
		t.Fatalf("save over dangling symlink error = %v, want ErrCommandExists", err)
	}
	if _, err := os.Stat(outsideTarget); !os.IsNotExist(err) {
		t.Fatalf("dangling symlink target was created: %v", err)
	}
}

func TestCommandListParsesCRLFDescription(t *testing.T) {
	tmp := isolateCommandDirs(t)
	dir := filepath.Join(tmp, "config", "opencode", "commands")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\r\ndescription: \"Hello: world\"\r\n---\r\n\r\nBody\r\n"
	if err := os.WriteFile(filepath.Join(dir, "crlf.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	list := commandEntryList(t, h, `{"engine":"opencode","scope":"global"}`)
	entry, ok := findCommandEntry(list, "crlf")
	if !ok || entry.Description != "Hello: world" {
		t.Fatalf("crlf entry = %+v, found=%v", entry, ok)
	}
}

func TestCommandDefaultEngineOpenCode(t *testing.T) {
	isolateCommandDirs(t)
	h := New(&fakeOpenCode{}, fakeSupervisor{})
	if _, err := h.Handle(context.Background(), "command.save", rawJSON(
		`{"scope":"global","name":"defaulted","description":"d","prompt":"p"}`)); err != nil {
		t.Fatalf("save with default engine: %v", err)
	}
	list := commandEntryList(t, h, `{"scope":"global"}`)
	if _, ok := findCommandEntry(list, "defaulted"); !ok {
		t.Fatalf("commands = %+v", list.Commands)
	}
}
