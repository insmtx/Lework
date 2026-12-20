package api

import (
	"net/http"
	"regexp"
	"strings"
)

var nodeCommandNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func validateNodeCommandName(w http.ResponseWriter, name string) bool {
	if !nodeCommandNamePattern.MatchString(name) {
		writeAPIError(w, http.StatusBadRequest, "invalid_request",
			"name must start with a letter or digit and contain only letters, digits, hyphens or underscores")
		return false
	}
	return true
}

// nodeCommandListParams mirrors command.list without the browser-trusted path.
type nodeCommandListParams struct {
	Engine    string `json:"engine"`
	Scope     string `json:"scope"`
	Directory string `json:"directory,omitempty"`
}

// nodeCommandSaveRequest is the PUT body; name comes from the URL path.
type nodeCommandSaveRequest struct {
	Engine      string `json:"engine"`
	Scope       string `json:"scope"`
	Directory   string `json:"directory,omitempty"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Overwrite   bool   `json:"overwrite,omitempty"`
}

// nodeCommandSaveParams is what the agent sees: the path name merged into the body.
type nodeCommandSaveParams struct {
	Engine      string `json:"engine"`
	Scope       string `json:"scope"`
	Directory   string `json:"directory,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Overwrite   bool   `json:"overwrite,omitempty"`
}

// nodeCommandDeleteParams mirrors command.delete with the path name.
type nodeCommandDeleteParams struct {
	Engine    string `json:"engine"`
	Scope     string `json:"scope"`
	Directory string `json:"directory,omitempty"`
	Name      string `json:"name"`
}

// commandNodeView finds the node and gates on the requested command RPC.
// Old agents without the method return a stable 409 instead of an agent error.
func (a *API) commandNodeView(w http.ResponseWriter, r *http.Request, method string) (string, bool) {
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
	if !supportsMethod(view, method) {
		writeAPIError(w, http.StatusConflict, "capability_unavailable",
			"node agent does not support "+method)
		return "", false
	}
	return nodeID, true
}

// normalizeCommandTarget validates the engine/scope/directory triple shared by
// list, save and delete. Directories are never resolved here: the agent owns
// config layout and workspace confinement.
func normalizeCommandTarget(
	w http.ResponseWriter, engine, scope, directory string,
) (string, string, string, bool) {
	engine = strings.TrimSpace(engine)
	switch engine {
	case "":
		engine = "opencode"
	case "opencode", "dsh", "pi", "codex":
	default:
		writeAPIError(w, http.StatusBadRequest, "invalid_request",
			"engine must be opencode, dsh, pi or codex")
		return "", "", "", false
	}
	scope = strings.TrimSpace(scope)
	if scope != "global" && scope != "project" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request",
			"scope must be global or project")
		return "", "", "", false
	}
	directory = strings.TrimSpace(directory)
	if scope == "project" && directory == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request",
			"directory is required for project scope")
		return "", "", "", false
	}
	return engine, scope, directory, true
}

func (a *API) handleNodeCommands(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.commandNodeView(w, r, "command.list")
	if !ok {
		return
	}
	query := r.URL.Query()
	engine, scope, directory, ok := normalizeCommandTarget(
		w, query.Get("engine"), query.Get("scope"), query.Get("directory"))
	if !ok {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "command.list", nodeCommandListParams{
		Engine:    engine,
		Scope:     scope,
		Directory: directory,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeCommandSave(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.commandNodeView(w, r, "command.save")
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !validateNodeCommandName(w, name) {
		return
	}
	var req nodeCommandSaveRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	engine, scope, directory, ok := normalizeCommandTarget(
		w, req.Engine, req.Scope, req.Directory)
	if !ok {
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "prompt is required")
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "command.save", nodeCommandSaveParams{
		Engine:      engine,
		Scope:       scope,
		Directory:   directory,
		Name:        name,
		Description: req.Description,
		Prompt:      req.Prompt,
		Overwrite:   req.Overwrite,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}

func (a *API) handleNodeCommandDelete(w http.ResponseWriter, r *http.Request) {
	nodeID, ok := a.commandNodeView(w, r, "command.delete")
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !validateNodeCommandName(w, name) {
		return
	}
	query := r.URL.Query()
	engine, scope, directory, ok := normalizeCommandTarget(
		w, query.Get("engine"), query.Get("scope"), query.Get("directory"))
	if !ok {
		return
	}
	result, err := a.callAgent(r.Context(), nodeID, "command.delete", nodeCommandDeleteParams{
		Engine:    engine,
		Scope:     scope,
		Directory: directory,
		Name:      name,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, result)
}
