package pi

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// errSkipSession marks a JSONL file that is not a PI session (no session
// header). WalkDir sees unrelated files in the session directory.
var errSkipSession = errors.New("not a pi session file")

type jsonlHeader struct {
	Type          string `json:"type"`
	Version       int    `json:"version"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"`
	Cwd           string `json:"cwd"`
	ParentSession string `json:"parentSession"`
}

type jsonlEntry struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	Message   json.RawMessage `json:"message"`
	Provider  string          `json:"provider"`
	ModelID   string          `json:"modelId"`
	Name      string          `json:"name"`
	Summary   string          `json:"summary"`
}

// sessionFile is one scanned JSONL session with its derived metadata.
type sessionFile struct {
	Path  string
	Info  opencode.Session
	Model *opencode.ModelRef
}

// parseSession reads a PI session JSONL file in one pass and derives the list
// metadata. Unparseable lines are skipped so one truncated entry (for example
// a process killed mid-write) does not hide the whole session.
func parseSession(path string) (sessionFile, []storedEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return sessionFile{}, nil, err
	}
	defer file.Close()

	reader := bufio.NewReaderSize(file, 64*1024)
	var header jsonlHeader
	gotHeader := false
	for !gotHeader {
		line, readErr := readLine(reader, readBufferLimit)
		if len(line) > 0 {
			if err := json.Unmarshal(line, &header); err == nil && header.Type == "session" {
				gotHeader = true
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return sessionFile{}, nil, fmt.Errorf("read pi session %s: %w", path, readErr)
		}
	}
	if !gotHeader || header.ID == "" {
		return sessionFile{}, nil, errSkipSession
	}

	var (
		created    = parseEntryTime(header.Timestamp)
		updated    = created
		title      = ""
		firstUser  = ""
		model      *opencode.ModelRef
		entries    []storedEntry
		outcome    string
		lineNumber int
	)
	for {
		line, readErr := readLine(reader, readBufferLimit)
		if len(line) > 0 {
			lineNumber++
			var entry jsonlEntry
			if err := json.Unmarshal(line, &entry); err == nil {
				if ts := parseEntryTime(entry.Timestamp); !ts.IsZero() && ts.After(updated) {
					updated = ts
				}
				switch entry.Type {
				case "session_info":
					if name := strings.TrimSpace(entry.Name); name != "" {
						title = name
					}
				case "model_change":
					if entry.ModelID != "" {
						model = &opencode.ModelRef{ProviderID: entry.Provider, ID: entry.ModelID}
					}
				case "message":
					var msg piMessage
					if err := json.Unmarshal(entry.Message, &msg); err == nil {
						entryID := entry.ID
						if entryID == "" {
							entryID = fmt.Sprintf("%s:%d", header.ID, lineNumber)
						}
						entries = append(entries, storedEntry{id: entryID, msg: msg})
						if msg.Timestamp > 0 {
							ts := time.UnixMilli(msg.Timestamp).UTC()
							if updated.IsZero() || ts.After(updated) {
								updated = ts
							}
						}
						switch msg.Role {
						case "user":
							if firstUser == "" {
								if text := strings.TrimSpace(contentText(parseContent(msg.Content))); text != "" {
									firstUser = text
								}
							}
						case "assistant":
							if msg.Provider != "" || msg.Model != "" {
								model = &opencode.ModelRef{ProviderID: msg.Provider, ID: msg.Model}
							}
							outcome = outcomeFromStopReason(msg.StopReason)
						}
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return sessionFile{}, nil, fmt.Errorf("read pi session %s: %w", path, readErr)
		}
	}

	if title == "" {
		title = summarizeTitle(firstUser)
	}
	if created.IsZero() && !updated.IsZero() {
		created = updated
	}
	info := opencode.Session{
		ID:         header.ID,
		Directory:  header.Cwd,
		Title:      title,
		UpdatedAt:  updated,
		CreatedAt:  created,
		Outcome:    outcome,
		Engine:     engine.PI,
		Model:      model,
		StateKnown: true,
	}
	return sessionFile{Path: path, Info: info, Model: model}, entries, nil
}

func outcomeFromStopReason(reason string) string {
	switch reason {
	case "error":
		return "failed"
	case "aborted":
		return "interrupted"
	case "stop", "length", "toolUse":
		return "succeeded"
	default:
		return ""
	}
}

// summarizeTitle turns the first user prompt into a compact list title.
func summarizeTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	const maxRunes = 80
	if utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxRunes]) + "…"
}

// scanSessionFiles walks sessionDir recursively and parses every .jsonl file.
// A missing session directory is an empty list: PI may not have run yet.
func scanSessionFiles(sessionDir string) ([]sessionFile, error) {
	if sessionDir == "" {
		return []sessionFile{}, nil
	}
	if _, err := os.Stat(sessionDir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []sessionFile{}, nil
		}
		return nil, fmt.Errorf("stat pi session dir: %w", err)
	}
	files := make([]sessionFile, 0)
	walkErr := filepath.WalkDir(sessionDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		parsed, _, parseErr := parseSession(path)
		if parseErr != nil {
			if errors.Is(parseErr, errSkipSession) {
				return nil
			}
			return nil
		}
		files = append(files, parsed)
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk pi session dir: %w", walkErr)
	}
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].Info.UpdatedAt.Equal(files[j].Info.UpdatedAt) {
			return files[i].Info.ID < files[j].Info.ID
		}
		return files[i].Info.UpdatedAt.After(files[j].Info.UpdatedAt)
	})
	return files, nil
}

func sessionMatchesDirectory(directory, prefix string) bool {
	if prefix == "" {
		return true
	}
	if directory == "" {
		return false
	}
	cleanDir := filepath.Clean(directory)
	cleanPrefix := filepath.Clean(prefix)
	return cleanDir == cleanPrefix || strings.HasPrefix(cleanDir, cleanPrefix+string(filepath.Separator))
}

// underDirectory matches dsh's directory filter semantics.
func underDirectory(directory, prefix string) bool {
	return sessionMatchesDirectory(directory, prefix)
}
