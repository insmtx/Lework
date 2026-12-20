package handler

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
)

const (
	commandScopeGlobal   = "global"
	commandScopeProject  = "project"
	commandSourceCustom  = "custom"
	commandSourceBuiltin = "builtin"
	commandDirPerm       = 0o700
	commandFilePerm      = 0o644
	commandFileSuffix    = ".md"
)

var commandNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ErrCommandExists reports a save whose target command file already exists.
// Saving never overwrites a user-maintained command silently.
var ErrCommandExists = errors.New("agentd: command already exists")

// ErrCommandNotFound reports a delete that matched no managed command file.
// Built-in commands have no file, so they always land here.
var ErrCommandNotFound = errors.New("agentd: command not found")

// CommandListParams are the parameters for command.list. Directory is only
// required for project scope; global commands are resolved from engine dirs.
type CommandListParams struct {
	Engine    string `json:"engine"`
	Scope     string `json:"scope"`
	Directory string `json:"directory,omitempty"`
}

// CommandSaveParams are the parameters for command.save. Name is a single file
// segment validated against commandNamePattern.
type CommandSaveParams struct {
	Engine      string `json:"engine"`
	Scope       string `json:"scope"`
	Directory   string `json:"directory,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Overwrite   bool   `json:"overwrite,omitempty"`
}

// CommandDeleteParams are the parameters for command.delete.
type CommandDeleteParams struct {
	Engine    string `json:"engine"`
	Scope     string `json:"scope"`
	Directory string `json:"directory,omitempty"`
	Name      string `json:"name"`
}

// CommandEntry describes one slash command shown in a management list.
// Editable is true only for files in managed command directories.
type CommandEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Scope       string `json:"scope"`
	Source      string `json:"source"`
	Editable    bool   `json:"editable"`
	Prompt      string `json:"prompt,omitempty"`
}

// CommandList is the response payload for command.list.
type CommandList struct {
	Commands []CommandEntry `json:"commands"`
}

// CommandDeleteResult is the response payload for command.delete.
type CommandDeleteResult struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

type commandDirs struct {
	engine string
	scope  string
	write  string
	scan   []string
	// openCodeDirectory is passed to ListCommands for built-in discovery.
	openCodeDirectory string
}

func (h *Handler) commandList(ctx context.Context, p CommandListParams) (CommandList, error) {
	dirs, err := h.resolveCommandDirs("command.list", ctx, p.Engine, p.Scope, p.Directory)
	if err != nil {
		return CommandList{}, err
	}
	entries, err := listCommandFiles(dirs)
	if err != nil {
		return CommandList{}, fmt.Errorf("command.list: %w", err)
	}
	if dirs.engine == engine.OpenCode && h.opencode != nil {
		commands, listErr := h.opencode.ListCommands(ctx, dirs.openCodeDirectory)
		// Built-in discovery is best effort: a stopped OpenCode must not hide
		// the file-backed commands the user can still manage.
		if listErr == nil {
			for _, command := range commands {
				if _, exists := entries[command.Name]; exists || command.Name == "" {
					continue
				}
				entries[command.Name] = CommandEntry{
					Name:        command.Name,
					Description: command.Description,
					Scope:       dirs.scope,
					Source:      commandSourceBuiltin,
					Editable:    false,
				}
			}
		}
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	list := CommandList{Commands: make([]CommandEntry, 0, len(names))}
	for _, name := range names {
		list.Commands = append(list.Commands, entries[name])
	}
	return list, nil
}

func (h *Handler) commandSave(ctx context.Context, p CommandSaveParams) (CommandEntry, error) {
	dirs, err := h.resolveCommandDirs("command.save", ctx, p.Engine, p.Scope, p.Directory)
	if err != nil {
		return CommandEntry{}, err
	}
	if err := validateCommandName("command.save", p.Name); err != nil {
		return CommandEntry{}, err
	}
	if strings.TrimSpace(p.Prompt) == "" {
		return CommandEntry{}, errors.New("command.save: prompt is required")
	}
	target, err := commandFilePath(dirs.write, p.Name)
	if err != nil {
		return CommandEntry{}, fmt.Errorf("command.save: %w", err)
	}

	description := normalizeCommandDescription(p.Description)
	content := renderCommandFile(description, p.Prompt)
	if p.Overwrite {
		existing, found, findErr := findCommandFile(dirs, p.Name)
		if findErr != nil {
			return CommandEntry{}, fmt.Errorf("command.save: %w", findErr)
		}
		if !found {
			return CommandEntry{}, fmt.Errorf("command.save: %s: %w", p.Name, ErrCommandNotFound)
		}
		target = existing
		if err := atomicWriteCommandFile(filepath.Dir(target), target, content, true); err != nil {
			return CommandEntry{}, fmt.Errorf("command.save: %w", err)
		}
		return CommandEntry{
			Name:        p.Name,
			Description: description,
			Scope:       dirs.scope,
			Source:      commandSourceCustom,
			Editable:    true,
		}, nil
	}
	if err := atomicWriteCommandFile(dirs.write, target, content, false); err != nil {
		if errors.Is(err, ErrCommandExists) {
			return CommandEntry{}, fmt.Errorf("command.save: %s: %w", p.Name, ErrCommandExists)
		}
		return CommandEntry{}, fmt.Errorf("command.save: %w", err)
	}
	return CommandEntry{
		Name:        p.Name,
		Description: description,
		Scope:       dirs.scope,
		Source:      commandSourceCustom,
		Editable:    true,
	}, nil
}

func (h *Handler) commandDelete(ctx context.Context, p CommandDeleteParams) (CommandDeleteResult, error) {
	dirs, err := h.resolveCommandDirs("command.delete", ctx, p.Engine, p.Scope, p.Directory)
	if err != nil {
		return CommandDeleteResult{}, err
	}
	if err := validateCommandName("command.delete", p.Name); err != nil {
		return CommandDeleteResult{}, err
	}
	for _, dir := range dirs.scan {
		target, pathErr := commandFilePath(dir, p.Name)
		if pathErr != nil {
			return CommandDeleteResult{}, fmt.Errorf("command.delete: %w", pathErr)
		}
		info, statErr := os.Lstat(target)
		if errors.Is(statErr, fs.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return CommandDeleteResult{}, fmt.Errorf("command.delete: stat %s: %w", target, statErr)
		}
		// 列表只展示顶层普通文件；符号链接与目录不属于可删除命令。
		if !info.Mode().IsRegular() {
			continue
		}
		if removeErr := os.Remove(target); removeErr != nil {
			if errors.Is(removeErr, fs.ErrNotExist) {
				continue
			}
			return CommandDeleteResult{}, fmt.Errorf("command.delete: remove %s: %w", target, removeErr)
		}
		return CommandDeleteResult{Name: p.Name, Scope: dirs.scope}, nil
	}
	return CommandDeleteResult{}, fmt.Errorf("command.delete: %s: %w", p.Name, ErrCommandNotFound)
}

func (h *Handler) resolveCommandDirs(method string, ctx context.Context, name, scope, directory string) (commandDirs, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = engine.OpenCode
	}
	switch name {
	case engine.OpenCode, engine.PI, engine.Codex:
	case engine.DSH:
		return commandDirs{}, fmt.Errorf("%s: engine %q: %w", method, name, ErrEngineUnsupported)
	default:
		return commandDirs{}, fmt.Errorf("%s: unknown engine %q", method, name)
	}
	scope = strings.TrimSpace(scope)
	if scope != commandScopeGlobal && scope != commandScopeProject {
		return commandDirs{}, fmt.Errorf("%s: scope must be global or project", method)
	}
	if name == engine.Codex && scope == commandScopeProject {
		return commandDirs{}, fmt.Errorf("%s: engine %q has no project commands: %w", method, name, ErrEngineUnsupported)
	}

	if scope == commandScopeProject {
		directory = strings.TrimSpace(directory)
		if directory == "" {
			return commandDirs{}, fmt.Errorf("%s: directory is required for project scope", method)
		}
		if err := h.confineDirectory(ctx, directory); err != nil {
			return commandDirs{}, fmt.Errorf("%s: %w", method, err)
		}
		abs, err := filepath.Abs(directory)
		if err != nil {
			return commandDirs{}, fmt.Errorf("%s: resolve directory: %w", method, err)
		}
		switch name {
		case engine.OpenCode:
			if err := ensureManagedSubpath(abs, ".opencode", "commands"); err != nil {
				return commandDirs{}, fmt.Errorf("%s: %w", method, err)
			}
			if err := ensureManagedSubpath(abs, ".opencode", "command"); err != nil {
				return commandDirs{}, fmt.Errorf("%s: %w", method, err)
			}
			base := filepath.Join(abs, ".opencode")
			primary := filepath.Join(base, "commands")
			return commandDirs{
				engine:            name,
				scope:             scope,
				write:             primary,
				scan:              []string{primary, filepath.Join(base, "command")},
				openCodeDirectory: abs,
			}, nil
		case engine.PI:
			if err := ensureManagedSubpath(abs, ".pi", "prompts"); err != nil {
				return commandDirs{}, fmt.Errorf("%s: %w", method, err)
			}
			prompts := filepath.Join(abs, ".pi", "prompts")
			return commandDirs{engine: name, scope: scope, write: prompts, scan: []string{prompts}}, nil
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return commandDirs{}, fmt.Errorf("%s: resolve home directory: %w", method, err)
	}
	switch name {
	case engine.OpenCode:
		base := filepath.Join(home, ".config", "opencode")
		if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
			base = filepath.Join(xdg, "opencode")
		}
		primary := filepath.Join(base, "commands")
		return commandDirs{
			engine:            name,
			scope:             scope,
			write:             primary,
			scan:              []string{primary, filepath.Join(base, "command")},
			openCodeDirectory: h.routerDirectory(),
		}, nil
	case engine.PI:
		base := filepath.Join(home, ".pi", "agent")
		if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
			base = dir
		}
		prompts := filepath.Join(base, "prompts")
		return commandDirs{engine: name, scope: scope, write: prompts, scan: []string{prompts}}, nil
	default: // engine.Codex
		base := filepath.Join(home, ".codex")
		if dir := strings.TrimSpace(os.Getenv("CODEX_HOME")); dir != "" {
			base = dir
		}
		prompts := filepath.Join(base, "prompts")
		return commandDirs{engine: name, scope: scope, write: prompts, scan: []string{prompts}}, nil
	}
}

func validateCommandName(method, name string) error {
	if name == "" {
		return fmt.Errorf("%s: name is required", method)
	}
	if !commandNamePattern.MatchString(name) {
		return fmt.Errorf("%s: name must start with a letter or digit and contain only letters, digits, hyphens or underscores", method)
	}
	return nil
}

// ensureManagedSubpath rejects symlinked or non-directory components between
// the confined project root and a managed command directory. File entries are
// checked separately; this guards the parent chain that MkdirAll/ReadDir follow.
func ensureManagedSubpath(root string, parts ...string) error {
	current := root
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect %s: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s must not be a symlink", current)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s must be a directory", current)
		}
	}
	return nil
}

func commandFilePath(dir, name string) (string, error) {
	filename := name + commandFileSuffix
	if !filepath.IsLocal(filename) || filepath.Base(filename) != filename {
		return "", errors.New("invalid command path")
	}
	return filepath.Join(dir, filename), nil
}

func normalizeCommandDescription(description string) string {
	return strings.Join(strings.Fields(description), " ")
}

func renderCommandFile(description, prompt string) string {
	body := strings.ReplaceAll(prompt, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = strings.TrimRight(body, "\n") + "\n"
	if description == "" {
		return body
	}
	return "---\ndescription: " + strconv.Quote(description) + "\n---\n\n" + body
}

// findCommandFile locates an existing editable command file across the readable
// managed dirs so edits update legacy command/ files in place instead of
// shadowing them with a duplicate under commands/.
func findCommandFile(dirs commandDirs, name string) (string, bool, error) {
	for _, dir := range dirs.scan {
		target, err := commandFilePath(dir, name)
		if err != nil {
			return "", false, err
		}
		info, statErr := os.Lstat(target)
		if errors.Is(statErr, fs.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return "", false, fmt.Errorf("stat %s: %w", target, statErr)
		}
		if info.Mode().IsRegular() {
			return target, true, nil
		}
	}
	return "", false, nil
}

func atomicWriteCommandFile(dir, target, content string, overwrite bool) error {
	if err := os.MkdirAll(dir, commandDirPerm); err != nil {
		return fmt.Errorf("create command directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".command-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary command file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary command file: %w", err)
	}
	if err := tmp.Chmod(commandFilePerm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temporary command file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary command file: %w", err)
	}
	if overwrite {
		if err := os.Rename(tmpPath, target); err != nil {
			return fmt.Errorf("replace command file: %w", err)
		}
		return nil
	}
	// Link publishes the complete file atomically and fails with EEXIST instead
	// of overwriting, closing the check-then-rename race and dangling symlinks.
	if err := os.Link(tmpPath, target); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s: %w", target, ErrCommandExists)
		}
		return fmt.Errorf("create command file: %w", err)
	}
	return nil
}

func listCommandFiles(dirs commandDirs) (map[string]CommandEntry, error) {
	entries := make(map[string]CommandEntry)
	for _, dir := range dirs.scan {
		dirEntries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read command directory %s: %w", dir, err)
		}
		for _, dirEntry := range dirEntries {
			if !strings.HasSuffix(dirEntry.Name(), commandFileSuffix) || !dirEntry.Type().IsRegular() {
				continue
			}
			name := strings.TrimSuffix(dirEntry.Name(), commandFileSuffix)
			if !commandNamePattern.MatchString(name) {
				continue
			}
			if _, exists := entries[name]; exists {
				continue
			}
			description, prompt := parseCommandFile(filepath.Join(dir, dirEntry.Name()))
			entries[name] = CommandEntry{
				Name:        name,
				Description: description,
				Scope:       dirs.scope,
				Source:      commandSourceCustom,
				Editable:    true,
				Prompt:      prompt,
			}
		}
	}
	return entries, nil
}

func parseCommandFile(path string) (description, prompt string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", strings.TrimRight(text, "\n")
	}
	lines := strings.Split(text, "\n")
	closed := -1
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" {
			closed = i
			break
		}
		if !strings.HasPrefix(trimmed, "description:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
		if raw == "" {
			continue
		}
		if unquoted, err := strconv.Unquote(raw); err == nil {
			description = unquoted
		} else if len(raw) >= 2 && strings.HasPrefix(raw, "'") && strings.HasSuffix(raw, "'") {
			description = strings.ReplaceAll(raw[1:len(raw)-1], "''", "'")
		} else {
			description = raw
		}
	}
	if closed < 0 {
		return "", strings.TrimRight(text, "\n")
	}
	body := strings.Join(lines[closed+1:], "\n")
	body = strings.TrimPrefix(body, "\n")
	return description, strings.TrimRight(body, "\n")
}
