package dsh

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// streamHandshakeTimeout 与 streamWriteTimeout 给建链和 open 帧写入设上限。
const (
	streamHandshakeTimeout = 10 * time.Second
	streamWriteTimeout     = 10 * time.Second
)

// EventStream 是一条 mux 流的读取接口。生产实现只有 *Stream；抽成接口是为了让
// Backend 的 follow 逻辑能在测试里注入假流，而不必起 WebSocket。
type EventStream interface {
	Next(ctx context.Context) (json.RawMessage, error)
	Close() error
}

// Stream 是一条远程 mux 流。每个流独占一条 WebSocket，Next 不可并发调用。
type Stream struct {
	conn *websocket.Conn
	// beforeRead 仅让测试确认 Next 已进入阻塞读，生产永远为 nil。
	beforeRead func()
}

// OpenStream 为一次 mux 流单独建一条 WebSocket；DSH 允许同一 endpoint 多条连接。
func (c *Client) OpenStream(ctx context.Context, endpoint string, args any) (EventStream, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse dsh url: %w", err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return nil, fmt.Errorf("dsh url scheme %q cannot open a stream", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/remote.mux"

	// 认证 cookie 在 c.http 的 jar 里，交给 dialer 带到升级请求上。
	dialer := websocket.Dialer{
		Jar:              c.http.Jar,
		HandshakeTimeout: streamHandshakeTimeout,
	}
	conn, resp, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, fmt.Errorf("dial dsh stream %s: %w", endpoint, err)
	}

	streamID, err := newStreamID()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	open := streamOpen{
		Type:     "open",
		StreamID: streamID,
		Endpoint: endpoint,
		Payload:  streamOpenPayload{Args: args},
	}
	if err := conn.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("open dsh stream %s: set write deadline: %w", endpoint, err)
	}
	if err := conn.WriteJSON(open); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("open dsh stream %s: %w", endpoint, err)
	}
	return &Stream{conn: conn}, nil
}

// Next 返回下一帧；item 返回其 value，end 返回 io.EOF，error 返回错误，cancel 跳过继续读。
func (s *Stream) Next(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("dsh stream next: %w", err)
	}
	var deadline time.Time
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	// 每帧都重设 deadline，避免上一次 Next 的期限残留到下一次。
	if err := s.conn.SetReadDeadline(deadline); err != nil {
		return nil, fmt.Errorf("dsh stream next: set read deadline: %w", err)
	}
	// ReadMessage 不感知 ctx，用即刻到期的 deadline 把阻塞的读唤醒。
	// done 保证 Next 返回前 watchdog 已退出，否则它在返回后补设的 deadline
	// 会毒化下一次 Next 的读（表现为健康的流偶发 i/o timeout）。
	stop := make(chan struct{})
	done := make(chan struct{})
	defer func() {
		close(stop)
		<-done
	}()
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			_ = s.conn.SetReadDeadline(time.Now())
		case <-stop:
		}
	}()

	for {
		if s.beforeRead != nil {
			s.beforeRead()
		}
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("dsh stream next: %w", ctxErr)
			}
			return nil, fmt.Errorf("dsh stream read: %w", err)
		}
		var frame streamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			return nil, fmt.Errorf("decode dsh stream frame: %w", err)
		}
		switch frame.Type {
		case "item":
			return frame.Value, nil
		case "end":
			return nil, io.EOF
		case "cancel":
			// 服务端取消当前订阅，连接仍可继续供后续帧使用。
			continue
		case "error":
			return nil, frame.err()
		}
	}
}

// Close 通知服务端后关闭底层连接。
func (s *Stream) Close() error {
	_ = s.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	return s.conn.Close()
}

// err 把 error 帧转成错误；服务端没给消息时给出通用描述。
func (f streamFrame) err() error {
	if f.Error != nil && f.Error.Message != "" {
		return fmt.Errorf("dsh stream: %s", f.Error.Message)
	}
	return fmt.Errorf("dsh stream: server reported an error")
}

// newStreamID 生成 8 字节随机十六进制 id；DSH 只要求同一连接内唯一。
func newStreamID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate dsh stream id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// streamOpen 是 remote.mux 的 open 帧；payload.args 直接携带调用方参数。
type streamOpen struct {
	Type     string            `json:"type"`
	StreamID string            `json:"streamId"`
	Endpoint string            `json:"endpoint"`
	Payload  streamOpenPayload `json:"payload"`
}

type streamOpenPayload struct {
	Args any `json:"args"`
}

// streamFrame 是服务端帧的并集，type 决定哪个字段有效。
type streamFrame struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}
