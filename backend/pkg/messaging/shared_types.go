package messaging

// SessionMessageDefaultLimit 是 session.messages 省略 limit 时的默认页大小。
const SessionMessageDefaultLimit = 50

// 这些类型随控制面事件/命令在 NATS 与浏览器 SSE 之间传输。原定义在
// backend/types，旧企业版删除后由协议包就地持有，避免为 5 个字段留下
// 一个只被本包引用的领域包。

// DisabledPluginKind 标识被禁用的能力族。
type DisabledPluginKind string

const (
	// DisabledPluginKindSkill 按目录编码禁用 Skill。
	DisabledPluginKindSkill DisabledPluginKind = "skill"
	// DisabledPluginKindMCP 按插件编码禁用 MCP。
	DisabledPluginKindMCP DisabledPluginKind = "mcp"
)

// DisabledPlugin 描述一次 Run 中被排除的 Skill 或 MCP 能力。
// Code 代替数据库 ID，使没有持久化 Plugin 身份的系统 Skill 也能复用同一策略。
type DisabledPlugin struct {
	Kind DisabledPluginKind `json:"kind"`
	Code string             `json:"code"`
}

// MessageAttachment 是随消息下发的附件引用。
type MessageAttachment struct {
	FileUploadID   string `json:"file_upload_id"`
	Name           string `json:"name"`
	MimeType       string `json:"mime_type"`
	Size           int64  `json:"size"`
	AttachmentRole string `json:"attachment_role,omitempty"`
	PublicURL      string `json:"PublicURL"`
	RelativePath   string `json:"relative_path"`
}

// ObjectMetadata 是项目/任务的元数据。
type ObjectMetadata struct {
	Tags         []string               `json:"tags,omitempty"`
	Type         string                 `json:"type,omitempty"`
	Bucket       string                 `json:"bucket,omitempty"`
	Key          string                 `json:"key,omitempty"`
	Scene        string                 `json:"scene,omitempty"`
	OutputFormat string                 `json:"output_format,omitempty"`
	Extra        map[string]interface{} `json:"extra,omitempty"`
}
