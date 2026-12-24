package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
	"github.com/insmtx/lework/backend/pkg/messaging"
)

// createSessionRequest 是 POST /api/sessions 的请求体。
type createSessionRequest struct {
	NodeID    string `json:"node_id"`
	Directory string `json:"directory"`
	Engine    string `json:"engine,omitempty"`
	// Model 指定新会话的初始模型；只在节点支持 session.model 时透传。
	Model *sessionModelRequest `json:"model,omitempty"`
}

// sessionModelRequest 是会话模型相关请求的模型引用。
type sessionModelRequest struct {
	ProviderID string `json:"provider_id,omitempty"`
	ModelID    string `json:"model_id"`
}

// sessionRenameRequest 是 PATCH /api/sessions/{nodeID}/{sessionID} 的请求体。
type sessionRenameRequest struct {
	Title string `json:"title"`
}

// sessionForkRequest 是 POST .../fork 的请求体；before 为空表示复制全部历史。
type sessionForkRequest struct {
	Before string `json:"before,omitempty"`
}

// promptSkill 是请求体里的技能引用，与 OpenCode V2 的 skills 字段同形。
type promptSkill struct {
	ID string `json:"id"`
}

// promptRequest 是 POST .../prompt 的请求体。
type promptRequest struct {
	Text           string        `json:"text"`
	IdempotencyKey string        `json:"idempotency_key"`
	Skills         []promptSkill `json:"skills,omitempty"`
}

// sessionCommandRequest 是 POST .../command 的请求体；text 允许为空。
type sessionCommandRequest struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// permissionReplyRequest 是 POST .../permissions/{id}/reply 的请求体。
type permissionReplyRequest struct {
	Decision string `json:"decision"`
	Message  string `json:"message"`
}

// 以下参数结构与 agentd/handler 的协议参数一一对应，字段名不可随意更改。
type sessionListParams struct {
	Directory string `json:"directory"`
}

// sessionView 是 /api/sessions 的投影：镜像 agent 已知字段并追加 project_key。
//
// Model 用 RawMessage 保留模型对象原样；其余字段是白名单，agent 新增字段
// 必须同步这里，否则会被控制面吞掉。
type sessionView struct {
	ID         string          `json:"id"`
	Directory  string          `json:"directory,omitempty"`
	ProjectID  string          `json:"projectID,omitempty"`
	ProjectKey string          `json:"project_key,omitempty"`
	Subpath    string          `json:"subpath,omitempty"`
	ParentID   string          `json:"parentID,omitempty"`
	Title      string          `json:"title,omitempty"`
	UpdatedAt  string          `json:"updatedAt,omitempty"`
	CreatedAt  string          `json:"createdAt,omitempty"`
	Outcome    string          `json:"outcome,omitempty"`
	Running    bool            `json:"running,omitempty"`
	Engine     string          `json:"engine,omitempty"`
	Model      json.RawMessage `json:"model,omitempty"`
	// Fork 由 agent 透传新会话的分叉来源；老 agent 不返回。
	Fork json.RawMessage `json:"fork,omitempty"`
}

// annotateProjectKeys 用项目索引给会话补 project_key；无法解析的会话留空，
// 由客户端旧逻辑兜底。
func annotateProjectKeys(sessions []sessionView, rows []store.ProjectIndex, merges map[string]string) {
	alias := buildProjectAlias(nil, nil, rows)
	for i := range sessions {
		key, ok := alias.keyFor(sessionRecord{
			ProjectID: sessions[i].ProjectID,
			Directory: sessions[i].Directory,
		})
		if ok {
			sessions[i].ProjectKey = resolveProjectMerge(merges, key)
		}
	}
}

// sessionChildrenParams 对应 agentd 的 session.children：按父会话查子会话。
type sessionChildrenParams struct {
	SessionID string `json:"session_id"`
	Directory string `json:"directory,omitempty"`
}

type sessionCreateParams struct {
	Directory string               `json:"directory"`
	Engine    string               `json:"engine,omitempty"`
	Model     *sessionModelRequest `json:"model,omitempty"`
}

// modelListParams 对应 agentd 的 model.list：目录决定读取哪套引擎配置。
type modelListParams struct {
	Engine    string `json:"engine"`
	Directory string `json:"directory"`
}

// sessionModelParams 对应 agentd 的 session.model。
type sessionModelParams struct {
	SessionID  string `json:"session_id"`
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}

type sessionRenameParams struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
}

type sessionDeleteParams struct {
	SessionID string `json:"session_id"`
}

type sessionForkParams struct {
	SessionID string `json:"session_id"`
	Before    string `json:"before,omitempty"`
}

type sessionPromptParams struct {
	SessionID      string        `json:"session_id"`
	Text           string        `json:"text"`
	IdempotencyKey string        `json:"idempotency_key"`
	Skills         []promptSkill `json:"skills,omitempty"`
}

// sessionCommandParams 对应 agentd 的 session.command。
type sessionCommandParams struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	Text      string `json:"text"`
}

type sessionMessagesParams struct {
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

type permissionReplyParams struct {
	SessionID    string `json:"session_id"`
	PermissionID string `json:"permission_id"`
	Decision     string `json:"decision"`
	Message      string `json:"message"`
}

type permissionListParams struct {
	SessionID string `json:"session_id,omitempty"`
}

type sessionDiffParams struct {
	SessionID string `json:"session_id"`
	Directory string `json:"directory"`
	From      string `json:"from,omitempty"`
	To        string `json:"to,omitempty"`
	Context   int    `json:"context,omitempty"`
}

type sessionInterruptParams struct {
	SessionID string `json:"session_id"`
}

type ptyCreateRequest struct {
	Directory string   `json:"directory"`
	Cols      int      `json:"cols"`
	Rows      int      `json:"rows"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
}

type ptyCreateParams struct {
	SessionID string   `json:"session_id"`
	Directory string   `json:"directory"`
	Cols      int      `json:"cols"`
	Rows      int      `json:"rows"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
}

type ptyCloseParams struct {
	PTYID string `json:"pty_id"`
}

// handleListSessions 透传节点的 session.list 结果。
func (a *API) handleListSessions(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	nodeID := query.Get("node")
	if nodeID == "" {
		// 缺少 node 是调用方的问题，不能当成“节点离线”。
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "node is required")
		return
	}
	if !a.allowNode(w, r, nodeID) {
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "session.list",
		sessionListParams{Directory: query.Get("directory")})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	if len(result) == 0 || string(result) == "null" {
		writeRawJSON(w, http.StatusOK, result)
		return
	}
	var sessions []sessionView
	if err := json.Unmarshal(result, &sessions); err != nil {
		// 无法投影时退回原样透传，注解失败不能影响会话列表本身。
		writeRawJSON(w, http.StatusOK, result)
		return
	}
	if rows, err := a.store.ListProjectIndexByNode(r.Context(), nodeID); err == nil {
		merges, _ := loadProjectMerges(r.Context(), a.store, a.principal(r).UserID)
		annotateProjectKeys(sessions, rows, merges)
	}
	writeJSON(w, http.StatusOK, sessions)
}

// handleListSessionChildren 透传节点按父会话列子会话的结果。
func (a *API) handleListSessionChildren(w http.ResponseWriter, r *http.Request) {
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "session.children",
		sessionChildrenParams{
			SessionID: r.PathValue("sessionID"),
			Directory: r.URL.Query().Get("directory"),
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleCreateSession 校验绝对目录后转发 session.create。
func (a *API) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if req.NodeID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "node_id is required")
		return
	}
	if req.Directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	if !absoluteDirectory(req.Directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return
	}
	req.Engine = strings.TrimSpace(req.Engine)
	switch req.Engine {
	case "", "opencode", "dsh", "pi", "codex":
	default:
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "engine must be opencode, dsh, pi or codex")
		return
	}
	if !a.allowNode(w, r, req.NodeID) {
		return
	}
	// 先看能力再调用：旧 agent 缺 session.create 时，浏览器应当拿到稳定的
	// 409 与错误码，而不是等节点返回一个无法区分的 502。
	view, ok, err := a.findNode(r.Context(), req.NodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "session.create") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support session.create")
		return
	}
	// 带模型的新建必须确认节点能切换模型：旧节点只会创建会话后静默丢弃
	// 模型，用户会以为选择生效。宁可 409 暴露能力缺口。
	if req.Model != nil {
		if strings.TrimSpace(req.Model.ModelID) == "" {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "model_id is required")
			return
		}
		if !supportsMethod(view, "session.model") {
			writeAPIError(w, http.StatusConflict, "capability_unavailable",
				"node agent does not support session.model")
			return
		}
	}

	result, err := a.callAgent(r.Context(), req.NodeID, "session.create",
		sessionCreateParams{Directory: req.Directory, Engine: req.Engine, Model: req.Model})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleNodeModels 读取指定引擎与目录下的实时模型目录。
//
// 模型来自引擎配置而非控制面缓存，因此目录必填：同一节点不同项目可见的
// 模型可能不同。旧 agent 没有该能力时返回稳定的 409。
func (a *API) handleNodeModels(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	engine := strings.TrimSpace(r.URL.Query().Get("engine"))
	switch engine {
	case "":
		engine = "opencode"
	case "opencode", "dsh", "pi", "codex":
	default:
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "engine must be opencode, dsh, pi or codex")
		return
	}
	directory := strings.TrimSpace(r.URL.Query().Get("directory"))
	if directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	if !absoluteDirectory(directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return
	}

	view, ok, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "model.list") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support model.list")
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "model.list",
		modelListParams{Engine: engine, Directory: directory})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleSessionModel 切换已有会话后续回合使用的模型。
func (a *API) handleSessionModel(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("nodeID")
	var req sessionModelRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if strings.TrimSpace(req.ModelID) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "model_id is required")
		return
	}

	view, ok, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "session.model") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support session.model")
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "session.model", sessionModelParams{
		SessionID:  r.PathValue("sessionID"),
		ProviderID: req.ProviderID,
		ModelID:    req.ModelID,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleRenameSession 转发会话改名；空白标题在控制面先拒绝，避免把无效
// 值送给节点。
func (a *API) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	var req sessionRenameRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "title is required")
		return
	}

	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "session.rename",
		sessionRenameParams{
			SessionID: r.PathValue("sessionID"),
			Title:     strings.TrimSpace(req.Title),
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleDeleteSession 删除会话；控制面不持有会话副本，因此只需清空选择。
func (a *API) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "session.delete",
		sessionDeleteParams{SessionID: r.PathValue("sessionID")})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleForkSession 从某条消息之前分叉会话；控制面只透传 before 与结果。
func (a *API) handleForkSession(w http.ResponseWriter, r *http.Request) {
	var req sessionForkRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	nodeID := r.PathValue("nodeID")
	view, ok, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "session.fork") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support session.fork")
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "session.fork",
		sessionForkParams{
			SessionID: r.PathValue("sessionID"),
			Before:    strings.TrimSpace(req.Before),
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleSessionMessages 透传节点的 session.messages 分页结果。
func (a *API) handleSessionMessages(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit := 0
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "limit must be a positive integer")
			return
		}
		limit = parsed
	}
	if limit == 0 {
		limit = messaging.SessionMessageDefaultLimit
	}

	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "session.messages",
		sessionMessagesParams{
			SessionID: r.PathValue("sessionID"),
			Limit:     limit,
			Cursor:    query.Get("cursor"),
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleSessionPrompt 校验提示词与幂等键后转发 session.prompt。
func (a *API) handleSessionPrompt(w http.ResponseWriter, r *http.Request) {
	var req promptRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		// 只有空白的提示词与空提示词等价，一样拒绝；合法文本保持原样转发。
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "text is required")
		return
	}
	if req.IdempotencyKey == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "idempotency_key is required")
		return
	}

	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "session.prompt",
		sessionPromptParams{
			SessionID:      r.PathValue("sessionID"),
			Text:           req.Text,
			IdempotencyKey: req.IdempotencyKey,
			Skills:         req.Skills,
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleSessionCommand 校验命令名后转发 session.command；text 允许为空。
func (a *API) handleSessionCommand(w http.ResponseWriter, r *http.Request) {
	var req sessionCommandRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	nodeID := r.PathValue("nodeID")
	view, ok, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "session.command") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support session.command")
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "session.command",
		sessionCommandParams{
			SessionID: r.PathValue("sessionID"),
			Name:      name,
			Text:      req.Text,
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handlePermissionReply 转发权限回复。
func (a *API) handlePermissionReply(w http.ResponseWriter, r *http.Request) {
	var req permissionReplyRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	if strings.TrimSpace(req.Decision) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "decision is required")
		return
	}
	switch req.Decision {
	case "once", "always", "reject":
	default:
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "decision must be once, always or reject")
		return
	}

	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "permission.reply",
		permissionReplyParams{
			SessionID:    r.PathValue("sessionID"),
			PermissionID: r.PathValue("permissionID"),
			Decision:     req.Decision,
			Message:      req.Message,
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleListPermissions 返回会话的待审批快照；事件无重放，重连与会话切换
// 都必须靠这个快照收敛。
func (a *API) handleListPermissions(w http.ResponseWriter, r *http.Request) {
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "permission.list",
		permissionListParams{SessionID: r.PathValue("sessionID")})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// formListParams / formGlobalListParams / formReplyParams / formCancelParams 是
// 表单转发参数；global 表单用 session_id="global" 加目录区分位置。
type formListParams struct {
	SessionID string `json:"session_id"`
}

type formGlobalListParams struct {
	Directory string `json:"directory,omitempty"`
}

type formReplyParams struct {
	SessionID string         `json:"session_id"`
	FormID    string         `json:"form_id"`
	Directory string         `json:"directory,omitempty"`
	Answer    map[string]any `json:"answer"`
}

type formCancelParams struct {
	SessionID string `json:"session_id"`
	FormID    string `json:"form_id"`
	Directory string `json:"directory,omitempty"`
	Message   string `json:"message,omitempty"`
}

// sessionFormReplyRequest 是会话表单回答请求体；一张表单一次提交。
type sessionFormReplyRequest struct {
	Answer map[string]any `json:"answer"`
}

// nodeFormReplyRequest 是位置级表单回答请求体；目录由浏览器给出。
type nodeFormReplyRequest struct {
	Directory string         `json:"directory"`
	Answer    map[string]any `json:"answer"`
}

// handleListSessionForms 返回会话的待回答表单；与权限列表一样用于事件重放缺失
// 时的收敛。
func (a *API) handleListSessionForms(w http.ResponseWriter, r *http.Request) {
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "form.list",
		formListParams{SessionID: r.PathValue("sessionID")})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleReplySessionForm 提交整张会话表单。
func (a *API) handleReplySessionForm(w http.ResponseWriter, r *http.Request) {
	var req sessionFormReplyRequest
	if err := decodeRequest(w, r, &req); err != nil || len(req.Answer) == 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "answer is required")
		return
	}
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "form.reply",
		formReplyParams{
			SessionID: r.PathValue("sessionID"),
			FormID:    r.PathValue("formID"),
			Answer:    req.Answer,
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleCancelSessionForm 取消整张会话表单；message 是可选用户反馈。
func (a *API) handleCancelSessionForm(w http.ResponseWriter, r *http.Request) {
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "form.cancel",
		formCancelParams{
			SessionID: r.PathValue("sessionID"),
			FormID:    r.PathValue("formID"),
			Message:   r.URL.Query().Get("message"),
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleListNodeForms 枚举节点上的位置级表单；directory 为空时由 agent 枚举
// 全部已知目录。
func (a *API) handleListNodeForms(w http.ResponseWriter, r *http.Request) {
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "form.global_list",
		formGlobalListParams{Directory: r.URL.Query().Get("directory")})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleReplyNodeForm 提交整张位置级表单；回复必须带目录才定位得到。
func (a *API) handleReplyNodeForm(w http.ResponseWriter, r *http.Request) {
	var req nodeFormReplyRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if strings.TrimSpace(req.Directory) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	if len(req.Answer) == 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "answer is required")
		return
	}
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "form.reply",
		formReplyParams{
			SessionID: "global",
			FormID:    r.PathValue("formID"),
			Directory: req.Directory,
			Answer:    req.Answer,
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleCancelNodeForm 取消整张位置级表单。
func (a *API) handleCancelNodeForm(w http.ResponseWriter, r *http.Request) {
	directory := r.URL.Query().Get("directory")
	if strings.TrimSpace(directory) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	result, err := a.callAgent(r.Context(), r.PathValue("nodeID"), "form.cancel",
		formCancelParams{
			SessionID: "global",
			FormID:    r.PathValue("formID"),
			Directory: directory,
			Message:   r.URL.Query().Get("message"),
		})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleSessionDiff 转发 turn diff；directory 只用于 agent 侧边界校验。
func (a *API) handleSessionDiff(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	directory := query.Get("directory")
	if directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	if !absoluteDirectory(directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return
	}
	contextLines := 0
	if raw := query.Get("context"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "context must be a non-negative integer")
			return
		}
		contextLines = parsed
	}
	nodeID := r.PathValue("nodeID")
	if !a.requireNode(w, r, nodeID) {
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "session.diff", sessionDiffParams{
		SessionID: r.PathValue("sessionID"),
		Directory: directory,
		From:      query.Get("from"),
		To:        query.Get("to"),
		Context:   contextLines,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handleSessionInterrupt 停止当前运行；resume 固定为 false，I1-B 不排队
// 新的 steering 消息。
func (a *API) handleSessionInterrupt(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("nodeID")
	if !a.requireNode(w, r, nodeID) {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "session.interrupt",
		sessionInterruptParams{SessionID: r.PathValue("sessionID")})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handlePTYCreate 创建一个绑定到 session 和目录的持久终端。
func (a *API) handlePTYCreate(w http.ResponseWriter, r *http.Request) {
	var req ptyCreateRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if req.Directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}
	if !absoluteDirectory(req.Directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return
	}
	if req.Cols == 0 {
		req.Cols = 80
	}
	if req.Rows == 0 {
		req.Rows = 24
	}
	if req.Cols < 1 || req.Cols > 1000 || req.Rows < 1 || req.Rows > 1000 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid terminal size")
		return
	}
	if req.Args == nil {
		req.Args = []string{}
	}
	nodeID := r.PathValue("nodeID")
	if !a.requireNode(w, r, nodeID) {
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "pty.create", ptyCreateParams{
		SessionID: r.PathValue("sessionID"),
		Directory: req.Directory,
		Cols:      req.Cols,
		Rows:      req.Rows,
		Command:   req.Command,
		Args:      req.Args,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

// handlePTYClose 关闭一个终端；浏览器 WebSocket 断开时也会走同一条路径。
func (a *API) handlePTYClose(w http.ResponseWriter, r *http.Request) {
	ptyID := r.PathValue("ptyID")
	if ptyID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "pty_id is required")
		return
	}
	nodeID := r.PathValue("nodeID")
	if !a.requireNode(w, r, nodeID) {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "pty.close",
		ptyCloseParams{PTYID: ptyID})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}
