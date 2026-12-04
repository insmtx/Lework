// Package ctlapi 定义 ctl 命令行与节点侧 v1 接口共享的线格式。
//
// 它只放常量与结构体，不依赖控制面或节点的具体实现，避免 CLI、控制面与
// agent 为了同一个响应形状相互引用。
package ctlapi

import "encoding/json"

// APIVersion 是 ctl 接口的版本前缀，出现在所有 ctl 路由与 meta 响应里。
const APIVersion = "v1"

const (
	FeatureSchedules = "schedules"
	FeatureProjects  = "projects"
	FeatureRun       = "run"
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
