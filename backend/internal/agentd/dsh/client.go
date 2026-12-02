package dsh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// requestTimeout 覆盖单次一元 RPC；DSH 的 model 调用偶尔慢，但不应无限挂起。
const requestTimeout = 30 * time.Second

// Client 是 DSH web 的一元 RPC 客户端。cookie 由 jar 保存，调用方只拿到 token。
type Client struct {
	baseURL string
	http    *http.Client
	rpcID   atomic.Uint64
}

// NewClient 解析 baseURL 并准备带 cookie jar 的 HTTP 客户端。
func NewClient(rawURL string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse dsh url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("dsh url %q is not absolute", rawURL)
	}
	// 发布端点带 ?token=，但 RPC 路径必须以 origin 为基准；token 只交给
	// Authenticate 换取 cookie，留在 query 里会把 /api/<method> 拼进根路径。
	u.RawQuery = ""
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create dsh cookie jar: %w", err)
	}
	return &Client{
		baseURL: strings.TrimRight(u.String(), "/"),
		http: &http.Client{
			Jar:     jar,
			Timeout: requestTimeout,
			// 认证端点用 3xx + Set-Cookie 下发会话，jar 已收下 cookie，
			// 跟着跳转会丢掉 token 并打成死循环。
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Authenticate 用 token 换取会话 cookie。2xx/3xx 都算成功，cookie 由 jar 接管。
func (c *Client) Authenticate(ctx context.Context, token string) error {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return fmt.Errorf("parse dsh url: %w", err)
	}
	// shortcut: 只在根路径带 token；若 DSH 改认证入口，改这里。
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		// 不包装 err：它的文本包含带 token 的 URL。
		return errors.New("build dsh auth request")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error 同样会打出带 token 的 URL，只保留底层原因。
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("authenticate dsh: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 399 {
		return fmt.Errorf("authenticate dsh: unexpected status %s", resp.Status)
	}
	return nil
}

// Call 使用默认参数名 "request" 发起一元 RPC。
func (c *Client) Call(ctx context.Context, method string, args any) (json.RawMessage, error) {
	return c.CallKey(ctx, method, "request", args)
}

// CallKey 以指定参数名发起一元 RPC，返回 result.value 的原始字节。
func (c *Client) CallKey(ctx context.Context, method, argKey string, args any) (json.RawMessage, error) {
	return c.call(ctx, method, map[string]any{argKey: args})
}

// CallArgs 把 args 直接当作 payload.args；终端方法在顶层混排 agentId 与 id，
// 走不了 Call 的单参数包装。只允许传对象类型，非对象会被 DSH 拒绝。
func (c *Client) CallArgs(ctx context.Context, method string, args any) (json.RawMessage, error) {
	return c.call(ctx, method, args)
}

// call 是三种入口共用的信封与响应处理，参数体由调用方决定。
func (c *Client) call(ctx context.Context, method string, args any) (json.RawMessage, error) {
	envelope := rpcRequest{
		Type:   "client-request",
		RPCID:  strconv.FormatUint(c.rpcID.Add(1), 10),
		Method: method,
	}
	envelope.Payload.Args = args
	body, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode dsh %s request: %w", method, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build dsh %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call dsh %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("call dsh %s: unexpected status %s", method, resp.Status)
	}

	var envelopeResp rpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&envelopeResp); err != nil {
		return nil, fmt.Errorf("decode dsh %s response: %w", method, err)
	}
	if !envelopeResp.Result.OK {
		if envelopeResp.Result.Error != nil && envelopeResp.Result.Error.Message != "" {
			return nil, fmt.Errorf("dsh %s failed: %s", method, envelopeResp.Result.Error.Message)
		}
		return nil, fmt.Errorf("dsh %s failed without a message", method)
	}
	return envelopeResp.Result.Value, nil
}

// GetJSON 发起 GET 并把 2xx 响应体解码到 out。
func (c *Client) GetJSON(ctx context.Context, path string, query url.Values, out any) error {
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("build dsh %s request: %w", path, err)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("get dsh %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := checkSuccess(resp, path); err != nil {
		return err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode dsh %s: %w", path, err)
	}
	return nil
}

// PostEventsResult 把 $events 事件的执行结果回传给 DSH。
func (c *Client) PostEventsResult(ctx context.Context, clientID, eventID string, outcome any) error {
	var payload eventsResult
	payload.Args.ClientID = clientID
	payload.Args.EventID = eventID
	payload.Args.Outcome.Kind = "result"
	payload.Args.Outcome.Value = outcome
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode dsh events result: %w", err)
	}

	const path = "/api/$events/result"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build dsh events result request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("post dsh events result: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return checkSuccess(resp, path)
}

// checkSuccess 把非 2xx 响应统一转成错误，避免每个调用点重复状态判断。
func checkSuccess(resp *http.Response, path string) error {
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil
	}
	return &statusError{path: path, status: resp.StatusCode, text: resp.Status}
}

// statusError 保留状态码，调用方可用 errors.As 区分 404 这类语义。
type statusError struct {
	path   string
	status int
	text   string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("dsh %s: unexpected status %s", e.path, e.text)
}

// rpcRequest 是 DSH 的一元 RPC 信封；payload.args 由方法决定键名。
type rpcRequest struct {
	Type    string `json:"type"`
	RPCID   string `json:"rpcId"`
	Method  string `json:"method"`
	Payload struct {
		Args any `json:"args"`
	} `json:"payload"`
}

// rpcResponse 对应 server-response 信封。
type rpcResponse struct {
	Type   string `json:"type"`
	RPCID  string `json:"rpcId"`
	Result struct {
		OK    bool            `json:"ok"`
		Value json.RawMessage `json:"value"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"result"`
}

// eventsResult 对应 POST /api/$events/result 的请求体。
type eventsResult struct {
	Args struct {
		ClientID string `json:"clientId"`
		EventID  string `json:"eventId"`
		Outcome  struct {
			Kind  string `json:"kind"`
			Value any    `json:"value"`
		} `json:"outcome"`
	} `json:"args"`
}
