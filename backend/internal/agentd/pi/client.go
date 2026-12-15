package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// readBufferLimit bounds one JSONL protocol line. PI tool outputs can be
	// large, so the reader grows up to this cap instead of using Scanner's 64K.
	readBufferLimit = 64 << 20
	// closeGrace gives PI time to exit cleanly after stdin closes.
	closeGrace = 2 * time.Second
)

// SpawnConfig describes one PI RPC child process.
type SpawnConfig struct {
	Binary        string
	SessionDir    string
	SessionPath   string
	Directory     string
	ExtensionPath string
	Env           []string
	NoSession     bool
}

// Callbacks are invoked by the stdout reader goroutine. Implementations must
// not block, otherwise protocol responses are delayed behind event handling.
type Callbacks struct {
	OnEvent func(json.RawMessage)
	OnUI    func(json.RawMessage)
}

// command is the union of fields the backend sends on stdin. Separate typed
// structs would require injecting the correlation id per command type.
type command struct {
	ID                string `json:"id,omitempty"`
	Type              string `json:"type"`
	Message           string `json:"message,omitempty"`
	StreamingBehavior string `json:"streamingBehavior,omitempty"`
	Provider          string `json:"provider,omitempty"`
	ModelID           string `json:"modelId,omitempty"`
	Name              string `json:"name,omitempty"`
	SessionPath       string `json:"sessionPath,omitempty"`
}

type uiResponse struct {
	Type      string          `json:"type"`
	ID        json.RawMessage `json:"id"`
	Confirmed *bool           `json:"confirmed,omitempty"`
	Value     *string         `json:"value,omitempty"`
	Cancelled bool            `json:"cancelled,omitempty"`
}

type responseFrame struct {
	Type    string          `json:"type"`
	ID      json.RawMessage `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   json.RawMessage `json:"error"`
}

type callOutcome struct {
	data json.RawMessage
	err  error
}

// Client is one PI RPC child process. It correlates command responses by id
// and fans out unsolicited events and extension UI requests to callbacks.
type Client struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser

	writeMu sync.Mutex
	nextID  atomic.Int64

	mu      sync.Mutex
	pending map[string]chan callOutcome
	closed  bool
	err     error
	done    chan struct{}

	finishOnce sync.Once
	stderr     *tailBuffer
	callbacks  Callbacks
}

// Spawn starts a PI RPC process. The returned client owns the process.
func Spawn(ctx context.Context, cfg SpawnConfig, callbacks Callbacks) (*Client, error) {
	binary := cfg.Binary
	if binary == "" {
		binary = "pi"
	}
	args := []string{"--mode", "rpc"}
	if cfg.SessionDir != "" {
		args = append(args, "--session-dir", cfg.SessionDir)
	}
	if cfg.SessionPath != "" {
		args = append(args, "--session", cfg.SessionPath)
	}
	if cfg.NoSession {
		args = append(args, "--no-session")
	}
	// The approval extension is mandatory: PI has no built-in per-tool
	// approval, so spawning without it would silently bypass the boundary.
	if strings.TrimSpace(cfg.ExtensionPath) == "" {
		return nil, errors.New("pi: approval extension path is required")
	}
	if _, err := os.Stat(cfg.ExtensionPath); err != nil {
		return nil, fmt.Errorf("pi: approval extension unavailable: %w", err)
	}
	// Explicit -e still loads when discovery is disabled, so only the
	// lework approval extension can prompt the user.
	args = append(args, "--no-extensions", "-e", cfg.ExtensionPath)

	// The session process outlives the request that created it, so ctx is only
	// accepted for signature symmetry and deliberately not bound to the child.
	cmd := exec.Command(binary, args...)
	if cfg.Directory != "" {
		cmd.Dir = cfg.Directory
	}
	if len(cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), cfg.Env...)
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("pi: open stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("pi: open stdout: %w", err)
	}
	stderr := &tailBuffer{limit: 4096}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("pi: start %s: %w", binary, err)
	}

	c := &Client{
		cmd:       cmd,
		stdin:     stdin,
		stdout:    stdout,
		pending:   make(map[string]chan callOutcome),
		done:      make(chan struct{}),
		stderr:    stderr,
		callbacks: callbacks,
	}
	go c.readLoop()
	go c.waitLoop()
	return c, nil
}

// Done is closed when the process exits or its stdout stream ends.
func (c *Client) Done() <-chan struct{} {
	return c.done
}

// Close asks PI to exit by closing stdin, then kills it after a grace period.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()

	_ = c.stdin.Close()
	select {
	case <-c.done:
		return nil
	case <-time.After(closeGrace):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		select {
		case <-c.done:
		case <-time.After(time.Second):
		}
		return nil
	}
}

// Call sends one command and waits for its correlated response. The response
// data is decoded into out when out is non-nil.
func (c *Client) Call(ctx context.Context, cmd command, out any) error {
	id := strconv.FormatInt(c.nextID.Add(1), 10)
	cmd.ID = id
	line, err := json.Marshal(cmd)
	if err != nil {
		return fmt.Errorf("pi: encode %s: %w", cmd.Type, err)
	}
	line = append(line, '\n')

	ch := make(chan callOutcome, 1)
	c.mu.Lock()
	if c.closed {
		err := c.closedErrorLocked()
		c.mu.Unlock()
		return err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.writeLine(line); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("pi: write %s: %w", cmd.Type, err)
	}

	select {
	case outcome := <-ch:
		if outcome.err != nil {
			return outcome.err
		}
		if out != nil && len(outcome.data) > 0 {
			if err := json.Unmarshal(outcome.data, out); err != nil {
				return fmt.Errorf("pi: decode %s response: %w", cmd.Type, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case <-c.done:
		// The response may have arrived just before the process closed.
		select {
		case outcome := <-ch:
			if outcome.err != nil {
				return outcome.err
			}
			if out != nil && len(outcome.data) > 0 {
				if err := json.Unmarshal(outcome.data, out); err != nil {
					return fmt.Errorf("pi: decode %s response: %w", cmd.Type, err)
				}
			}
			return nil
		default:
		}
		return c.exitError()
	}
}

// RespondUI writes an extension_ui_response line. It has no correlated response.
func (c *Client) RespondUI(resp uiResponse) error {
	resp.Type = "extension_ui_response"
	line, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("pi: encode extension_ui_response: %w", err)
	}
	return c.writeLine(append(line, '\n'))
}

func (c *Client) writeLine(line []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errors.New("pi: client closed")
	}
	if _, err := c.stdin.Write(line); err != nil {
		return err
	}
	return nil
}

func (c *Client) readLoop() {
	reader := bufio.NewReaderSize(c.stdout, 64*1024)
	for {
		line, err := readLine(reader, readBufferLimit)
		if len(line) > 0 {
			c.handleLine(line)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.finish(fmt.Errorf("pi: read stdout: %w", err))
			}
			return
		}
	}
}

// readLine reads one LF-delimited line and strips an optional trailing CR.
func readLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(buf)+len(chunk) <= limit {
			buf = append(buf, chunk...)
		} else if buf != nil {
			return buf, fmt.Errorf("pi: protocol line exceeds %d bytes", limit)
		} else {
			return nil, fmt.Errorf("pi: protocol line exceeds %d bytes", limit)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
	line := bytes.TrimRight(buf, "\n")
	line = bytes.TrimRight(line, "\r")
	return line, nil
}

func (c *Client) handleLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}
	var frame struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(trimmed, &frame); err != nil {
		return
	}
	switch frame.Type {
	case "response":
		c.handleResponse(trimmed)
	case "extension_ui_request":
		if c.callbacks.OnUI != nil {
			c.callbacks.OnUI(append(json.RawMessage(nil), trimmed...))
		}
	default:
		if frame.Type != "" && c.callbacks.OnEvent != nil {
			c.callbacks.OnEvent(append(json.RawMessage(nil), trimmed...))
		}
	}
}

func (c *Client) handleResponse(line []byte) {
	var resp responseFrame
	if err := json.Unmarshal(line, &resp); err != nil {
		return
	}
	id := normalizeID(resp.ID)
	if id == "" {
		return
	}
	c.mu.Lock()
	ch, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if !ok {
		return
	}
	if !resp.Success {
		msg := responseErrorText(resp.Error)
		if msg == "" {
			msg = "command failed"
		}
		commandName := resp.Command
		if commandName == "" {
			commandName = "rpc"
		}
		ch <- callOutcome{err: fmt.Errorf("pi %s: %s", commandName, msg)}
		return
	}
	ch <- callOutcome{data: resp.Data}
}

func normalizeID(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err == nil {
		return text
	}
	return string(trimmed)
}

func responseErrorText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err == nil {
		return text
	}
	var detail struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &detail); err == nil {
		if detail.Message != "" {
			return detail.Message
		}
		if detail.Error != "" {
			return detail.Error
		}
	}
	return string(trimmed)
}

func (c *Client) waitLoop() {
	err := c.cmd.Wait()
	if err == nil {
		err = errors.New("pi: process exited")
	}
	c.finish(err)
}

func (c *Client) finish(err error) {
	c.finishOnce.Do(func() {
		c.mu.Lock()
		c.err = err
		c.closed = true
		pending := c.pending
		c.pending = make(map[string]chan callOutcome)
		c.mu.Unlock()
		for _, ch := range pending {
			ch <- callOutcome{err: c.processError(err)}
		}
		close(c.done)
	})
}

func (c *Client) closedErrorLocked() error {
	return c.processError(c.err)
}

func (c *Client) exitError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.processError(c.err)
}

func (c *Client) processError(err error) error {
	if err == nil {
		err = errors.New("process exited")
	}
	tail := strings.TrimSpace(c.stderr.String())
	if tail == "" {
		return fmt.Errorf("pi: process unavailable: %w", err)
	}
	return fmt.Errorf("pi: process unavailable: %w: %s", err, tail)
}

// tailBuffer keeps the last limit bytes written to stderr for diagnostics.
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
