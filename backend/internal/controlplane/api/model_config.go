package api

import (
	"net/http"
)

// modelDefaultRequest mirrors model.default.set; a nil Model clears the
// default.
type modelDefaultRequest struct {
	Model *string `json:"model"`
}

// modelProviderRequest mirrors provider.save without the id, which comes from
// the URL path.
type modelProviderRequest struct {
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	ModelID   string `json:"model_id"`
	ModelName string `json:"model_name"`
	Key       string `json:"key"`
}

// modelCredentialRequest mirrors credential.save.
type modelCredentialRequest struct {
	ProviderID string `json:"provider_id"`
	Key        string `json:"key"`
}

// modelProviderParams is what the agent sees: the path id merged into the body.
type modelProviderParams struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	ModelID   string `json:"model_id"`
	ModelName string `json:"model_name"`
	Key       string `json:"key"`
}

// modelNodeView 找到节点并通过能力门禁。旧 agent 没有模型能力时返回稳定
// 409，节点不存在或不属于当前身份返回 404。
func (a *API) modelNodeView(w http.ResponseWriter, r *http.Request) (string, bool) {
	nodeID := r.PathValue("id")
	view, ok, err := a.findNode(r.Context(), nodeID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return "", false
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return "", false
	}
	if !supportsMethod(view, "model.snapshot") {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support model configuration")
		return "", false
	}
	return nodeID, true
}

func (a *API) handleNodeModelConfig(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.modelNodeView(w, r)
	if !ok {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "model.snapshot", nil)
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeModelDefault(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.modelNodeView(w, r)
	if !ok {
		return
	}
	var req modelDefaultRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "model.default.set", req)
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeModelProviderSave(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.modelNodeView(w, r)
	if !ok {
		return
	}
	var req modelProviderRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "provider.save", modelProviderParams{
		ID:        r.PathValue("providerID"),
		Name:      req.Name,
		BaseURL:   req.BaseURL,
		ModelID:   req.ModelID,
		ModelName: req.ModelName,
		Key:       req.Key,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeModelProviderDelete(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.modelNodeView(w, r)
	if !ok {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "provider.delete", map[string]string{
		"id": r.PathValue("providerID"),
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeModelCredentialSave(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.modelNodeView(w, r)
	if !ok {
		return
	}
	var req modelCredentialRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "credential.save", req)
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeModelCredentialDelete(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.modelNodeView(w, r)
	if !ok {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "credential.delete", map[string]string{
		"credential_id": r.PathValue("credentialID"),
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}
