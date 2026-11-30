package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	handshakeTimeout  = 10 * time.Second
	writeTimeout      = 10 * time.Second
	initializeTimeout = 10 * time.Second

	// subscriptionBuffer bounds a subscriber channel. A slow subscriber drops
	// notifications instead of stalling the read loop.
	subscriptionBuffer = 256

	// reconnectMaxBackoff caps the exponential reconnect delay.
	reconnectMaxBackoff = 5 * time.Second
)

var (
	errClientClosed = errors.New("codex: client closed")
	errNotConnected = errors.New("codex: not connected")
)

// readinessTimeout bounds the pre-handshake/pre-reconnect wait so a stopped
// engine fails fast instead of wedging the agent's serial request handler. It
// is a var so tests can shrink it.
var readinessTimeout = 2 * time.Second

// ServerRequest is a request initiated by app-server, typically an approval.
// ID is the normalized form of the wire id (numeric ids keep their digits);
// Reply echoes the original raw id, so a numeric id stays numeric on the wire.
type ServerRequest struct {
	ID     string
	Method string
	Params json.RawMessage
	Reply  func(result any) error
}

// Error lets Call return the JSON-RPC error object directly.
func (e *rpcError) Error() string {
	return fmt.Sprintf("codex rpc error %d: %s", e.Code, e.Message)
}

// rpcOutcome is delivered once per Call: either a response or a transport error.
type rpcOutcome struct {
	resp *rpcResponse
	err  error
}

// rpcEnvelope is the union of request, response and notification frames. The
// presence of method distinguishes notification/server request from response;
// the presence of id distinguishes server request from notification.
type rpcEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// rpcServerResponse is an outgoing reply to a server request. Result is
// marshaled as-is so callers pass typed result structs, never maps.
type rpcServerResponse struct {
	ID     json.RawMessage `json:"id"`
	Result any             `json:"result"`
}

type initializeParams struct {
	ClientInfo   clientInfo   `json:"clientInfo"`
	Capabilities capabilities `json:"capabilities"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type capabilities struct {
	ExperimentalAPI bool `json:"experimentalApi"`
}

// connState is one WebSocket connection. Requests other than initialize may
// only be written after ready is closed; done is closed when the supervisor
// retires the connection.
type connState struct {
	conn  *websocket.Conn
	ready chan struct{}
	done  chan struct{}

	// readyDone is guarded by Client.mu so only one handshake closes ready.
	readyDone bool
}

// Client is a long-lived JSON-RPC connection to codex app-server.
//
// One read loop owns every inbound frame; writes are serialized by writeMu.
// A dropped socket fails outstanding calls and triggers an internal reconnect,
// so an app-server restart never tears down the node's control-plane session.
type Client struct {
	url   string
	token string

	// reconnectInitial is the first reconnect delay in nanoseconds. It is an
	// atomic so tests can shorten it without racing the supervisor goroutine.
	reconnectInitial atomic.Int64

	writeMu sync.Mutex
	initMu  sync.Mutex

	mu              sync.Mutex
	state           *connState
	closed          bool
	pending         map[int64]chan rpcOutcome
	nextID          int64
	serverIDs       map[string]json.RawMessage
	onServerRequest func(ServerRequest)
	onReconnect     func()
	subs            map[uint64]chan Notification
	nextSub         uint64
	// changed is closed and replaced on every connection state change so
	// callers waiting for a connection can wake up.
	changed chan struct{}

	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
	wg        sync.WaitGroup
}

// Dial opens the WebSocket and starts the read/supervise goroutines. It does
// not send initialize; the owner calls Initialize once it has registered its
// subscribers and callbacks.
func Dial(ctx context.Context, url, token string) (*Client, error) {
	c := &Client{
		url:       url,
		token:     token,
		pending:   make(map[int64]chan rpcOutcome),
		serverIDs: make(map[string]json.RawMessage),
		subs:      make(map[uint64]chan Notification),
		changed:   make(chan struct{}),
		done:      make(chan struct{}),
	}
	c.reconnectInitial.Store(int64(200 * time.Millisecond))

	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	state, ok := c.setConn(conn)
	if !ok {
		_ = conn.Close()
		return nil, errClientClosed
	}
	c.wg.Add(1)
	go c.supervise(state)
	return c, nil
}

// Initialize completes the app-server handshake on the current connection.
// Exactly one handshake is sent per connection: concurrent callers (including
// the supervisor's post-reconnect handshake) share it. On a transport failure
// it waits for the next connection and retries; a JSON-RPC rejection is
// returned as-is.
func (c *Client) Initialize(ctx context.Context) error {
	for {
		state, err := c.waitState(ctx)
		if err != nil {
			return err
		}

		err = c.initializeState(ctx, state)
		if err == nil {
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("codex initialize: %w", ctxErr)
		}
		var rpcErr *rpcError
		if errors.As(err, &rpcErr) {
			return err
		}

		select {
		case <-state.done:
		case <-ctx.Done():
			return fmt.Errorf("codex initialize: %w", ctx.Err())
		case <-c.done:
			return errClientClosed
		}
	}
}

// Call sends a request and waits for the matching response. It is safe for
// concurrent callers; pending calls are removed when ctx is canceled. A Call
// made while a connection is handshaking waits for initialize to complete.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	return c.call(ctx, method, params, result, nil)
}

// Subscribe returns a buffered notification channel. Cancel ctx to drop the
// subscription; Close closes every remaining channel.
func (c *Client) Subscribe(ctx context.Context) (<-chan Notification, error) {
	ch := make(chan Notification, subscriptionBuffer)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errClientClosed
	}
	c.nextSub++
	gen := c.nextSub
	c.subs[gen] = ch
	c.mu.Unlock()

	go func() {
		select {
		case <-ctx.Done():
		case <-c.done:
		}
		c.removeSubscription(gen, ch)
	}()
	return ch, nil
}

// OnServerRequest registers the single callback for server-initiated requests.
// The callback runs on its own goroutine because it may call back into Call,
// which needs the read loop to stay free.
func (c *Client) OnServerRequest(callback func(ServerRequest)) {
	c.mu.Lock()
	c.onServerRequest = callback
	c.mu.Unlock()
}

// OnReconnect registers the single callback run after every automatic
// reconnect completes its initialize handshake. It is not called for the first
// connection. The callback runs on the supervisor goroutine, so it must not
// block on the connection; it is meant to replay state, not to make calls.
func (c *Client) OnReconnect(callback func()) {
	c.mu.Lock()
	c.onReconnect = callback
	c.mu.Unlock()
}

// Reply answers a server request by its normalized id. The original raw id is
// reused so numbers are not coerced to strings. The id is forgotten only after
// a successful write, so a failed reply can be retried.
func (c *Client) Reply(id string, result any) error {
	c.mu.Lock()
	raw, ok := c.serverIDs[id]
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("codex: reply to unknown server request %q", id)
	}

	ctx, cancel := context.WithTimeout(context.Background(), readinessTimeout)
	defer cancel()
	if err := c.writeJSON(ctx, rpcServerResponse{ID: raw, Result: result}); err != nil {
		return err
	}

	c.mu.Lock()
	delete(c.serverIDs, id)
	c.mu.Unlock()
	return nil
}

// Close shuts the client down and closes subscriber channels. It is safe to
// call more than once.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		for gen, ch := range c.subs {
			delete(c.subs, gen)
			close(ch)
		}
		state := c.state
		c.state = nil
		c.notifyLocked()
		c.mu.Unlock()

		close(c.done)
		c.failPending(errClientClosed)
		if state != nil {
			c.closeErr = state.conn.Close()
		}
	})
	c.wg.Wait()
	return c.closeErr
}

func (c *Client) dial(ctx context.Context) (*websocket.Conn, error) {
	header := http.Header{}
	if c.token != "" {
		header.Set("Authorization", "Bearer "+c.token)
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = handshakeTimeout

	conn, resp, err := dialer.DialContext(ctx, c.url, header)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, fmt.Errorf("dial codex app-server: %w", err)
	}
	return conn, nil
}

// supervise owns one connection's lifetime: a read goroutine, then reconnect
// with exponential backoff. On every reconnect it sends initialize again,
// before publishing readiness so ordinary calls cannot overtake it.
func (c *Client) supervise(state *connState) {
	defer c.wg.Done()

	first := true
	for {
		conn := state.conn
		var readErr error
		done := make(chan struct{})
		go func() {
			readErr = c.readLoop(conn)
			close(done)
		}()

		if !first {
			ctx, cancel := context.WithTimeout(context.Background(), initializeTimeout)
			err := c.initializeState(ctx, state)
			cancel()
			if err != nil {
				// Unblock the read loop so the outer loop can reconnect.
				_ = conn.Close()
			} else {
				// The connection is live again; let the owner replay state
				// that the restart dropped.
				c.notifyReconnect()
			}
		}
		first = false

		<-done
		_ = conn.Close()
		c.retire(state)
		if c.isClosed() {
			return
		}
		c.failPending(fmt.Errorf("codex: connection lost: %w", readErr))

		next, err := c.reconnect()
		if err != nil {
			c.failPending(err)
			return
		}
		nextState, ok := c.setConn(next)
		if !ok {
			// Close won the race; do not install or leak the fresh socket.
			_ = next.Close()
			c.failPending(errClientClosed)
			return
		}
		state = nextState
	}
}

func (c *Client) readLoop(conn *websocket.Conn) error {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		c.handleMessage(data)
	}
}

func (c *Client) handleMessage(data []byte) {
	var env rpcEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return
	}
	hasID := len(env.ID) > 0 && string(env.ID) != "null"
	switch {
	case env.Method != "" && hasID:
		c.handleServerRequest(env)
	case env.Method != "":
		c.publish(Notification{Method: env.Method, Params: env.Params})
	case hasID:
		c.deliverResponse(env)
	}
}

func (c *Client) deliverResponse(env rpcEnvelope) {
	var id int64
	if err := json.Unmarshal(env.ID, &id); err != nil {
		return
	}

	c.mu.Lock()
	ch := c.pending[id]
	if ch != nil {
		delete(c.pending, id)
	}
	c.mu.Unlock()

	if ch != nil {
		ch <- rpcOutcome{resp: &rpcResponse{ID: env.ID, Result: env.Result, Error: env.Error}}
	}
}

func (c *Client) publish(note Notification) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ch := range c.subs {
		select {
		case ch <- note:
		default:
			// Slow subscriber: drop this notification rather than block reads.
		}
	}
}

func (c *Client) handleServerRequest(env rpcEnvelope) {
	id := normalizeRequestID(env.ID)

	c.mu.Lock()
	c.serverIDs[id] = append(json.RawMessage(nil), env.ID...)
	callback := c.onServerRequest
	c.mu.Unlock()
	if callback == nil {
		return
	}

	req := ServerRequest{
		ID:     id,
		Method: env.Method,
		Params: env.Params,
		Reply:  func(result any) error { return c.Reply(id, result) },
	}
	go callback(req)
}

// normalizeRequestID turns a raw wire id into the key used by ServerRequest.ID
// and Reply. JSON strings lose their quotes; numbers keep their digits.
func normalizeRequestID(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

func (c *Client) call(ctx context.Context, method string, params, result any, state *connState) error {
	var rawParams json.RawMessage
	if params != nil {
		encoded, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("codex %s: marshal params: %w", method, err)
		}
		rawParams = encoded
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errClientClosed
	}
	id := c.nextID
	c.nextID++
	outcome := make(chan rpcOutcome, 1)
	c.pending[id] = outcome
	c.mu.Unlock()
	defer c.removePending(id)

	req := rpcRequest{ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: rawParams}
	var err error
	if state != nil {
		// Handshake path: write straight to the chosen connection, bypassing
		// the readiness gate this same handshake is going to open.
		data, marshalErr := json.Marshal(req)
		if marshalErr != nil {
			return fmt.Errorf("codex %s: marshal frame: %w", method, marshalErr)
		}
		err = c.writeOn(ctx, state.conn, data)
	} else {
		err = c.writeJSON(ctx, req)
	}
	if err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return fmt.Errorf("codex %s: %w", method, ctx.Err())
	case out := <-outcome:
		if out.err != nil {
			return fmt.Errorf("codex %s: %w", method, out.err)
		}
		if out.resp.Error != nil {
			return fmt.Errorf("codex %s: %w", method, out.resp.Error)
		}
		if result != nil && len(out.resp.Result) > 0 {
			if err := json.Unmarshal(out.resp.Result, result); err != nil {
				return fmt.Errorf("codex %s: decode result: %w", method, err)
			}
		}
		return nil
	}
}

// initializeState sends the handshake at most once per connection. initMu
// makes the owner's explicit Initialize and the supervisor's reconnect
// handshake share a single writer.
func (c *Client) initializeState(ctx context.Context, state *connState) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()

	c.mu.Lock()
	current := c.state == state
	ready := current && state.readyDone
	c.mu.Unlock()
	if ready {
		return nil
	}
	if !current {
		return errNotConnected
	}

	if err := c.call(ctx, "initialize", initializeParams{
		ClientInfo: clientInfo{Name: "lework-agent", Version: "0.1.0"},
		Capabilities: capabilities{
			ExperimentalAPI: false,
		},
	}, nil, state); err != nil {
		return err
	}
	c.markReady(state)
	return nil
}

func (c *Client) markReady(state *connState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != state || state.readyDone {
		return
	}
	state.readyDone = true
	close(state.ready)
}

// waitState waits until a connection exists. It is used by Initialize when the
// owner races a reconnect that has not finished dialing yet.
func (c *Client) waitState(ctx context.Context) (*connState, error) {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return nil, errClientClosed
		}
		state := c.state
		changed := c.changed
		c.mu.Unlock()

		if state != nil {
			return state, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return nil, errClientClosed
		}
	}
}

// waitReady blocks until the current connection has completed its handshake
// and returns that connection. Ordinary requests must never overtake it.
func (c *Client) waitReady(ctx context.Context) (*websocket.Conn, error) {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return nil, errClientClosed
		}
		state := c.state
		changed := c.changed
		c.mu.Unlock()

		if state == nil {
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-c.done:
				return nil, errClientClosed
			}
		}

		select {
		case <-state.ready:
			c.mu.Lock()
			current := c.state == state
			c.mu.Unlock()
			if current {
				return state.conn, nil
			}
			// The handshake completed but the connection was retired; wait
			// for the replacement instead of writing to a dead socket.
		case <-state.done:
			// Retired before it became ready; pick up the next connection.
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return nil, errClientClosed
		}
	}
}

func (c *Client) writeJSON(ctx context.Context, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("codex: marshal frame: %w", err)
	}
	// Only the readiness gate is bounded; the write itself keeps writeTimeout.
	readyCtx, cancel := context.WithTimeout(ctx, readinessTimeout)
	conn, err := c.waitReady(readyCtx)
	cancel()
	if err != nil {
		return err
	}
	return c.writeOn(ctx, conn, data)
}

func (c *Client) writeOn(ctx context.Context, conn *websocket.Conn, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	deadline := time.Now().Add(writeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return fmt.Errorf("codex: set write deadline: %w", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		// A write failure means the socket is unusable: fail everyone waiting
		// so no caller can block forever on a dead connection.
		c.connectionLost(conn)
		return fmt.Errorf("codex: write frame: %w", err)
	}
	return nil
}

func (c *Client) connectionLost(conn *websocket.Conn) {
	c.failPending(errNotConnected)
	_ = conn.Close()
}

func (c *Client) reconnect() (*websocket.Conn, error) {
	backoff := time.Duration(c.reconnectInitial.Load())
	if backoff <= 0 {
		backoff = 200 * time.Millisecond
	}
	for {
		timer := time.NewTimer(backoff)
		select {
		case <-c.done:
			timer.Stop()
			return nil, errClientClosed
		case <-timer.C:
		}

		ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
		conn, err := c.dial(ctx)
		cancel()
		if err == nil {
			return conn, nil
		}

		backoff *= 2
		if backoff > reconnectMaxBackoff {
			backoff = reconnectMaxBackoff
		}
	}
}

func (c *Client) removePending(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// failPending wakes every caller waiting on the current connection. It also
// forgets server-request ids: an approval cannot be answered across a restart.
func (c *Client) failPending(err error) {
	c.mu.Lock()
	pending := c.pending
	c.pending = make(map[int64]chan rpcOutcome)
	c.serverIDs = make(map[string]json.RawMessage)
	c.mu.Unlock()

	for _, ch := range pending {
		select {
		case ch <- rpcOutcome{err: err}:
		default:
		}
	}
}

func (c *Client) removeSubscription(gen uint64, ch chan Notification) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if current, ok := c.subs[gen]; ok && current == ch {
		delete(c.subs, gen)
		close(ch)
	}
}

// setConn publishes a new connection before it is ready. The returned state is
// used by the supervisor to send the handshake; ordinary writes wait on it.
func (c *Client) setConn(conn *websocket.Conn) (*connState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, false
	}
	state := &connState{
		conn:  conn,
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}
	c.state = state
	c.notifyLocked()
	return state, true
}

// retire drops a dead connection and wakes anyone waiting on it.
func (c *Client) retire(state *connState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == state {
		c.state = nil
	}
	close(state.done)
	c.notifyLocked()
}

func (c *Client) notifyLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Client) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// notifyReconnect invokes the registered reconnect callback outside Client.mu
// so the callback may subscribe or publish without deadlocking.
func (c *Client) notifyReconnect() {
	c.mu.Lock()
	callback := c.onReconnect
	c.mu.Unlock()
	if callback != nil {
		callback()
	}
}
