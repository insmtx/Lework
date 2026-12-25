// Package ctlclient 是 `lework ctl` 访问控制面 /api/ctl/v1 的 HTTP 客户端。
//
// 它只依赖标准库与共享线格式，CLI 与将来的 MCP 包装共用同一套错误映射，
// 避免把信封解析与状态码兜底散落到命令层。
package ctlclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

// Version 是 X-Lework-Client 上报的客户端版本；发布构建可用 ldflags 覆盖。
var Version = "dev"

// Option 在构造时调整 Client。
type Option func(*Client)

// WithHTTPClient 让调用方注入带超时或代理的传输层；缺省使用零值 http.Client。
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// APIError 是控制面返回的机器可读错误，Code 来自 ctlapi 的固定集合。
type APIError struct {
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// IsCode 判断错误链中是否有指定错误码的 APIError，供 CLI 决定退出码。
func IsCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

// Client 是 ctl 接口的并发安全客户端；字段不导出，只能经 New 构造。
type Client struct {
	baseURL      string
	credential   string
	clientHeader string
	httpClient   *http.Client
	newErr       error
}

// New 构造客户端。baseURL 允许 http(s) 或 ws(s)，非法地址在首次请求时返回错误。
func New(baseURL, credential string, opts ...Option) *Client {
	c := &Client{
		credential:   credential,
		clientHeader: fmt.Sprintf("ctl/%s %s/%s", Version, runtime.GOOS, runtime.GOARCH),
		httpClient:   &http.Client{},
	}
	c.baseURL, c.newErr = normalizeBaseURL(baseURL)
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// normalizeBaseURL 把 agent 发布的 ws(s) 地址换成 http(s)，并去掉尾部斜杠。
func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("ctl: base URL is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("ctl: parse base URL: %w", err)
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("ctl: unsupported base URL scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("ctl: base URL %q has no host", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return strings.TrimRight(u.String(), "/"), nil
}

// do 统一处理请求头、信封解析与错误映射；2xx 之外的响应体不是信封时退回状态码。
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	if c.newErr != nil {
		return c.newErr
	}

	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("ctl: encode %s %s body: %w", method, path, err)
		}
		body = strings.NewReader(string(raw))
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("ctl: build %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.credential)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lework-Client", c.clientHeader)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("ctl: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("ctl: read %s %s response: %w", method, path, err)
	}

	var env ctlapi.Envelope
	parsed := json.Unmarshal(raw, &env) == nil
	if parsed && env.Error != nil {
		return &APIError{Code: knownCode(env.Error.Code), Message: env.Error.Message}
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out != nil && len(env.Data) > 0 {
			if err := json.Unmarshal(env.Data, out); err != nil {
				return fmt.Errorf("ctl: decode %s %s data: %w", method, path, err)
			}
		}
		return nil
	}

	return &APIError{Code: statusCode(resp.StatusCode), Message: strings.TrimSpace(string(raw))}
}

// knownCode 把未知错误码折成 internal，避免新服务端的码穿透到退出码分类。
func knownCode(code string) string {
	switch code {
	case ctlapi.CodeUnauthenticated, ctlapi.CodeForbidden, ctlapi.CodeNotFound,
		ctlapi.CodeInvalidArgument, ctlapi.CodeConflict, ctlapi.CodeProjectArchived,
		ctlapi.CodeUnavailable, ctlapi.CodeUnsupported, ctlapi.CodeInternal, ctlapi.CodeNodeUnclaimed:
		return code
	default:
		return ctlapi.CodeInternal
	}
}

// statusCode 只在响应体不是信封时兜底，把 HTTP 状态折成 ctl 错误码。
func statusCode(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return ctlapi.CodeUnauthenticated
	case status == http.StatusForbidden:
		return ctlapi.CodeForbidden
	case status == http.StatusNotFound:
		return ctlapi.CodeNotFound
	case status >= 500:
		return ctlapi.CodeUnavailable
	default:
		return ctlapi.CodeInternal
	}
}

// Meta 读取能力声明，并强制 api_version 与本客户端一致。
func (c *Client) Meta(ctx context.Context) (ctlapi.Meta, error) {
	var meta ctlapi.Meta
	if err := c.do(ctx, http.MethodGet, "/api/ctl/v1/meta", nil, &meta); err != nil {
		return ctlapi.Meta{}, err
	}
	if meta.APIVersion != ctlapi.APIVersion {
		return ctlapi.Meta{}, &APIError{
			Code:    ctlapi.CodeUnsupported,
			Message: fmt.Sprintf("server api_version %q, want %q", meta.APIVersion, ctlapi.APIVersion),
		}
	}
	return meta, nil
}

func (c *Client) Node(ctx context.Context) (ctlapi.Node, error) {
	var node ctlapi.Node
	if err := c.do(ctx, http.MethodGet, "/api/ctl/v1/node", nil, &node); err != nil {
		return ctlapi.Node{}, err
	}
	return node, nil
}

// Nodes 列出 owner 名下的全部节点。
func (c *Client) Nodes(ctx context.Context) ([]ctlapi.Node, error) {
	var nodes []ctlapi.Node
	if err := c.do(ctx, http.MethodGet, "/api/ctl/v1/nodes", nil, &nodes); err != nil {
		return nil, err
	}
	return nodes, nil
}

func (c *Client) Projects(ctx context.Context) ([]ctlapi.Project, error) {
	var projects []ctlapi.Project
	if err := c.do(ctx, http.MethodGet, "/api/ctl/v1/projects", nil, &projects); err != nil {
		return nil, err
	}
	return projects, nil
}

// SetProjectArchived 设置本节点项目的归档标记。
func (c *Client) SetProjectArchived(ctx context.Context, key string, archived bool) error {
	path := "/api/ctl/v1/projects/" + url.PathEscape(key) + "/archived"
	return c.do(ctx, http.MethodPut, path, ctlapi.ProjectArchiveInput{Archived: archived}, nil)
}

func (c *Client) ListSchedules(ctx context.Context, project string) ([]ctlapi.Schedule, error) {
	path := "/api/ctl/v1/schedules"
	if project != "" {
		path += "?" + url.Values{"project": {project}}.Encode()
	}
	var schedules []ctlapi.Schedule
	if err := c.do(ctx, http.MethodGet, path, nil, &schedules); err != nil {
		return nil, err
	}
	return schedules, nil
}

func (c *Client) GetSchedule(ctx context.Context, id string) (ctlapi.Schedule, error) {
	var schedule ctlapi.Schedule
	if err := c.do(ctx, http.MethodGet, schedulePath(id), nil, &schedule); err != nil {
		return ctlapi.Schedule{}, err
	}
	return schedule, nil
}

func (c *Client) CreateSchedule(ctx context.Context, in ctlapi.ScheduleInput) (ctlapi.Schedule, error) {
	var schedule ctlapi.Schedule
	if err := c.do(ctx, http.MethodPost, "/api/ctl/v1/schedules", in, &schedule); err != nil {
		return ctlapi.Schedule{}, err
	}
	return schedule, nil
}

func (c *Client) UpdateSchedule(ctx context.Context, id string, patch ctlapi.SchedulePatch) (ctlapi.Schedule, error) {
	var schedule ctlapi.Schedule
	if err := c.do(ctx, http.MethodPatch, schedulePath(id), patch, &schedule); err != nil {
		return ctlapi.Schedule{}, err
	}
	return schedule, nil
}

func (c *Client) DeleteSchedule(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, schedulePath(id), nil, nil)
}

func (c *Client) RunSchedule(ctx context.Context, id string) (ctlapi.Run, error) {
	var run ctlapi.Run
	if err := c.do(ctx, http.MethodPost, schedulePath(id)+"/run", nil, &run); err != nil {
		return ctlapi.Run{}, err
	}
	return run, nil
}

// ListTasks 读取本节点在时间窗内更新过的任务；零值时间表示该端不加限制。
// allNodes 为 true 时由服务端汇总 owner 名下全部节点。
func (c *Client) ListTasks(ctx context.Context, since, until time.Time, project string, allNodes bool) ([]ctlapi.Task, error) {
	query := url.Values{}
	if !since.IsZero() {
		query.Set("since", since.Format(time.RFC3339))
	}
	if !until.IsZero() {
		query.Set("until", until.Format(time.RFC3339))
	}
	if project != "" {
		query.Set("project", project)
	}
	if allNodes {
		query.Set("all_nodes", "true")
	}
	path := "/api/ctl/v1/tasks"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var tasks []ctlapi.Task
	if err := c.do(ctx, http.MethodGet, path, nil, &tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

// ListScheduleRuns 读取一个计划的触发历史，新的在前。
func (c *Client) ListScheduleRuns(ctx context.Context, id string, limit int) ([]ctlapi.Run, error) {
	path := schedulePath(id) + "/runs"
	if limit > 0 {
		path += "?" + url.Values{"limit": {strconv.Itoa(limit)}}.Encode()
	}
	var runs []ctlapi.Run
	if err := c.do(ctx, http.MethodGet, path, nil, &runs); err != nil {
		return nil, err
	}
	return runs, nil
}

// ScheduleOutput 读取一次计划运行的最终回复；runID 为 0 时取最近一次运行。
func (c *Client) ScheduleOutput(ctx context.Context, id string, runID uint) (ctlapi.ScheduleOutput, error) {
	path := schedulePath(id) + "/output"
	if runID > 0 {
		path += "?" + url.Values{"run": {strconv.FormatUint(uint64(runID), 10)}}.Encode()
	}
	var out ctlapi.ScheduleOutput
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return ctlapi.ScheduleOutput{}, err
	}
	return out, nil
}

func schedulePath(id string) string {
	return "/api/ctl/v1/schedules/" + url.PathEscape(id)
}
