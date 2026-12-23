package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAPINodeModelsForwardsEngineAndDirectory(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("dev-box", []string{"model.list"})

	got := replyOK(t, agent, conn, `{"models":[{"providerID":"p","id":"m","name":"M"}]}`)
	httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/models?engine=dsh&directory=%2Fwork", "")
	requireStatus(t, httpRec, http.StatusOK)
	if body := strings.TrimSpace(httpRec.Body.String()); body != `{"models":[{"providerID":"p","id":"m","name":"M"}]}` {
		t.Fatalf("body = %q, want raw agent result", body)
	}

	frame := waitFrame(t, got)
	if frame.Method != "model.list" {
		t.Fatalf("method = %q, want model.list", frame.Method)
	}
	params := decodeParams(t, frame)
	if params["engine"] != "dsh" || params["directory"] != "/work" {
		t.Fatalf("params = %v, want engine dsh directory /work", params)
	}

	t.Run("missing directory", func(t *testing.T) {
		httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/models?engine=dsh", "")
		requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	})

	t.Run("invalid engine", func(t *testing.T) {
		httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/models?engine=other&directory=%2Fwork", "")
		requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	})
}

func TestAPINodeModelsAcceptsWindowsDirectory(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("win-box", []string{"model.list"})

	got := replyOK(t, agent, conn, `{"models":[]}`)
	target := "/api/nodes/" + rec.ID + "/models?engine=opencode&directory=" + url.QueryEscape(`C:\repo`)
	httpRec := env.do(http.MethodGet, target, "")
	requireStatus(t, httpRec, http.StatusOK)

	frame := waitFrame(t, got)
	params := decodeParams(t, frame)
	if params["directory"] != `C:\repo` {
		t.Fatalf("directory = %q, want C:\\repo", params["directory"])
	}
}

func TestAPINodeModelsRequiresCapability(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("old-box", []string{"catalog.list"})

	httpRec := env.do(http.MethodGet, "/api/nodes/"+rec.ID+"/models?engine=dsh&directory=%2Fwork", "")
	requireErrorCode(t, httpRec, http.StatusConflict, "capability_unavailable")
}

func TestAPISessionModelForwards(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("dev-box", []string{"session.model"})

	got := replyOK(t, agent, conn, `{"providerID":"p","id":"m"}`)
	httpRec := env.do(http.MethodPost, "/api/sessions/"+rec.ID+"/ses_1/model",
		`{"provider_id":"p","model_id":"m"}`)
	requireStatus(t, httpRec, http.StatusOK)

	frame := waitFrame(t, got)
	if frame.Method != "session.model" {
		t.Fatalf("method = %q, want session.model", frame.Method)
	}
	params := decodeParams(t, frame)
	if params["session_id"] != "ses_1" || params["provider_id"] != "p" || params["model_id"] != "m" {
		t.Fatalf("params = %v", params)
	}

	t.Run("missing model id", func(t *testing.T) {
		httpRec := env.do(http.MethodPost, "/api/sessions/"+rec.ID+"/ses_1/model", `{"provider_id":"p"}`)
		requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	})
}

func TestAPICreateSessionWithModelRequiresCapability(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, _, _ := env.addNodeWithCapabilities("old-box", []string{"session.create"})

	httpRec := env.do(http.MethodPost, "/api/sessions",
		`{"node_id":"`+rec.ID+`","directory":"/work","model":{"provider_id":"p","model_id":"m"}}`)
	requireErrorCode(t, httpRec, http.StatusConflict, "capability_unavailable")
}

func TestAPICreateSessionForwardsModel(t *testing.T) {
	env := newTestEnv(t, time.Second)
	rec, agent, conn := env.addNodeWithCapabilities("dev-box", []string{"session.create", "session.model"})

	got := replyOK(t, agent, conn, `{"id":"ses_new"}`)
	httpRec := env.do(http.MethodPost, "/api/sessions",
		`{"node_id":"`+rec.ID+`","directory":"/work","engine":"dsh","model":{"provider_id":"p","model_id":"m"}}`)
	requireStatus(t, httpRec, http.StatusOK)

	frame := waitFrame(t, got)
	if frame.Method != "session.create" {
		t.Fatalf("method = %q, want session.create", frame.Method)
	}
	params := decodeParamsInto[struct {
		Directory string `json:"directory"`
		Engine    string `json:"engine"`
		Model     struct {
			ProviderID string `json:"provider_id"`
			ModelID    string `json:"model_id"`
		} `json:"model"`
	}](t, frame)
	if params.Directory != "/work" || params.Engine != "dsh" {
		t.Fatalf("params = %+v", params)
	}
	if params.Model.ProviderID != "p" || params.Model.ModelID != "m" {
		t.Fatalf("model = %+v, want provider_id p model_id m", params.Model)
	}

	t.Run("missing model id", func(t *testing.T) {
		httpRec := env.do(http.MethodPost, "/api/sessions",
			`{"node_id":"`+rec.ID+`","directory":"/work","model":{"provider_id":"p"}}`)
		requireErrorCode(t, httpRec, http.StatusBadRequest, "invalid_request")
	})
}
