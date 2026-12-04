package api

import (
	"net/http"
	"path/filepath"
	"strings"
)

// routeTaskRequest 是 POST /api/tasks/route 的请求体。任务文本只在控制面
// 与节点之间透传，不落库。
type routeTaskRequest struct {
	NodeID    string `json:"node_id"`
	Directory string `json:"directory"`
	Text      string `json:"text"`
}

// routeTaskParams 对应 agentd 的 task.route：directory 是节点的默认目录。
type routeTaskParams struct {
	Directory string `json:"directory"`
	Text      string `json:"text"`
}

// handleRouteTask 让节点用本地 OpenCode 判断任务归属，并把结论原样返回。
func (a *API) handleRouteTask(w http.ResponseWriter, r *http.Request) {
	var req routeTaskRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if req.NodeID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "node_id is required")
		return
	}
	if req.Directory == "" || !filepath.IsAbs(req.Directory) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory must be absolute")
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "text is required")
		return
	}
	if !a.allowNode(w, r, req.NodeID) {
		return
	}
	view, ok, err := a.findNode(r.Context(), req.NodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "task.route") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support task.route")
		return
	}

	result, err := a.callAgent(r.Context(), req.NodeID, "task.route",
		routeTaskParams{Directory: req.Directory, Text: req.Text})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}
