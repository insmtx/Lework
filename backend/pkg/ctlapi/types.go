// Package ctlapi 定义 ctl 命令行与节点侧 v1 接口共享的线格式。
//
// 它只放常量与结构体，不依赖控制面或节点的具体实现，避免 CLI、控制面与
// agent 为了同一个响应形状相互引用。
package ctlapi

import (
	"encoding/json"
	"time"
)

// APIVersion 是 ctl 接口的版本前缀，出现在所有 ctl 路由与 meta 响应里。
const APIVersion = "v1"

const (
	FeatureSchedules      = "schedules"
	FeatureProjects       = "projects"
	FeatureProjectArchive = "project-archive"
	FeatureRun            = "run"
	FeatureRuns           = "runs"
	FeatureOutput         = "output"
	FeatureTasks          = "tasks"
	FeatureNodes          = "nodes"
)

const (
	CodeUnauthenticated = "unauthenticated"
	CodeForbidden       = "forbidden"
	CodeNotFound        = "not_found"
	CodeInvalidArgument = "invalid_argument"
	CodeConflict        = "conflict"
	CodeUnavailable     = "unavailable"
	CodeUnsupported     = "unsupported"
	CodeInternal        = "internal"
	CodeNodeUnclaimed   = "node_unclaimed"
	CodeProjectArchived = "project_archived"
)

// Envelope 是所有 ctl 响应的外层：schema 标识线格式版本，ok 表示成功与否。
type Envelope struct {
	Schema string          `json:"schema"`
	OK     bool            `json:"ok"`
	Data   json.RawMessage `json:"data,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error 是稳定的机器可读错误体；Code 来自上面的常量。
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Meta 描述节点对 ctl 暴露的能力，CLI 用它判断服务端版本与合作范围。
type Meta struct {
	APIVersion    string   `json:"api_version"`
	ServerVersion string   `json:"server_version"`
	NodeID        string   `json:"node_id"`
	Owner         string   `json:"owner"`
	Scopes        []string `json:"scopes"`
	Features      []string `json:"features"`
	Warnings      []string `json:"warnings"`
}

// Node 是 ctl 看到的「本节点」信息；Connected 来自最近心跳，而不是进程状态。
type Node struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	AgentVersion string    `json:"agent_version"`
	Connected    bool      `json:"connected"`
	LastSeen     time.Time `json:"last_seen"`
}

// Project 是本节点上项目索引的一行；key 是跨节点聚合用的稳定标识。
type Project struct {
	Key      string `json:"key"`
	Path     string `json:"path"`
	VCS      string `json:"vcs"`
	Archived bool   `json:"archived"`
}

// ProjectArchiveInput 是设置项目归档标记的请求体。
type ProjectArchiveInput struct {
	Archived bool `json:"archived"`
}

// Schedule 是 ctl 看到的计划视图；last_run 只有存在触发记录时非空。
type Schedule struct {
	ID              string     `json:"id"`
	ProjectKey      string     `json:"project_key"`
	Name            string     `json:"name"`
	Instruction     string     `json:"instruction"`
	Timezone        string     `json:"timezone"`
	Cadence         string     `json:"cadence"`
	DaysOfWeek      []int      `json:"days_of_week"`
	Hour            int        `json:"hour"`
	Minute          int        `json:"minute"`
	IntervalMinutes int        `json:"interval_minutes"`
	Enabled         bool       `json:"enabled"`
	NotifyMode      string     `json:"notify_mode"`
	NotifyKeyword   string     `json:"notify_keyword"`
	NextRunAt       *time.Time `json:"next_run_at"`
	LastRun         *Run       `json:"last_run"`
}

// Run 是一次触发尝试；Error 由错误码与文案拼成，便于直接展示。
type Run struct {
	ID        uint      `json:"id,omitempty"`
	Trigger   string    `json:"trigger,omitempty"`
	Status    string    `json:"status"`
	At        time.Time `json:"at"`
	NodeID    string    `json:"node_id"`
	SessionID string    `json:"session_id"`
	Error     string    `json:"error"`
}

// ScheduleOutput 是一次计划运行的产物视图。//
// 只取该次运行所用会话的最后一条助手回复，不暴露完整消息历史：日报/周报
// 场景要的是最终结果，而计划触发的会话可能包含工具调用等无关内容。
// 计划会复用同一会话，因此当次的回复无法从历史时间点回溯；所取到的是该
// 会话当前最新的助手回复。
type ScheduleOutput struct {
	RunID     uint      `json:"run_id"`
	Status    string    `json:"status"`
	At        time.Time `json:"at"`
	NodeID    string    `json:"node_id"`
	SessionID string    `json:"session_id"`
	Reply     string    `json:"reply"`
}

// Task 是 ctl 看到的 OpenCode/Codex 顶层会话。
//
// 时间用绝对时间返回；调用方按自己的时区判断「今天」，避免控制面与节点时区
// 不一致时把日期算错。
type Task struct {
	ID         string    `json:"id"`
	NodeID     string    `json:"node_id,omitempty"`
	Title      string    `json:"title"`
	ProjectKey string    `json:"project_key,omitempty"`
	Directory  string    `json:"directory,omitempty"`
	Engine     string    `json:"engine,omitempty"`
	Outcome    string    `json:"outcome,omitempty"`
	Running    bool      `json:"running,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ScheduleInput 是创建请求体，与服务端 scheduleInput 同形。
type ScheduleInput struct {
	ProjectKey      string `json:"project_key"`
	Name            string `json:"name"`
	Instruction     string `json:"instruction"`
	Timezone        string `json:"timezone"`
	Cadence         string `json:"cadence"`
	DaysOfWeek      []int  `json:"days_of_week"`
	Hour            int    `json:"hour"`
	Minute          int    `json:"minute"`
	IntervalMinutes int    `json:"interval_minutes"`
	Enabled         *bool  `json:"enabled"`
	NotifyMode      string `json:"notify_mode"`
	NotifyKeyword   string `json:"notify_keyword"`
}

// SchedulePatch 是局部更新请求体；所有可编辑字段都是指针，缺省即不改。
type SchedulePatch struct {
	Name            *string `json:"name"`
	Instruction     *string `json:"instruction"`
	Timezone        *string `json:"timezone"`
	Cadence         *string `json:"cadence"`
	DaysOfWeek      *[]int  `json:"days_of_week"`
	Hour            *int    `json:"hour"`
	Minute          *int    `json:"minute"`
	IntervalMinutes *int    `json:"interval_minutes"`
	Enabled         *bool   `json:"enabled"`
	NotifyMode      *string `json:"notify_mode"`
	NotifyKeyword   *string `json:"notify_keyword"`
}
