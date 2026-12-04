package api

import (
	"net/http"
	"strings"
)

// nodeCatalogRequest 是转发给 agent 的能力目录请求。
type nodeCatalogRequest struct {
	Directory string `json:"directory"`
}

// handleNodeCatalog 读取会话目录并转发 catalog.list。
//
// 技能与命令是 Location 级能力，目录由浏览器显式传入；旧 agent 没有该能力时
// 返回稳定的 409，避免浏览器把「不支持」误判为节点故障。
func (a *API) handleNodeCatalog(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	view, ok, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if !supportsMethod(view, "catalog.list") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support catalog.list")
		return
	}
	directory := strings.TrimSpace(r.URL.Query().Get("directory"))
	if directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "directory is required")
		return
	}

	result, err := a.callAgent(r.Context(), nodeID, "catalog.list",
		nodeCatalogRequest{Directory: directory})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}
