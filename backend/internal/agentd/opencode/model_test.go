package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newModelTestClient serves a single canned response and records the request.
func newModelTestClient(t *testing.T, status int, body string) (*Client, *http.Request, *[]byte) {
	t.Helper()

	var got http.Request
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return New(server.URL, server.Client()), &got, &gotBody
}

func TestListProvidersUsesLocationQuery(t *testing.T) {
	client, req, _ := newModelTestClient(t, http.StatusOK,
		`{"location":{},"data":[{"id":"deepseek","name":"DeepSeek","activation":"auto","package":"@opencode/ai/providers/openai"}]}`)

	providers, err := client.ListProviders(context.Background(), "/work")
	if err != nil {
		t.Fatalf("ListProviders() error = %v", err)
	}
	if len(providers) != 1 || providers[0].ID != "deepseek" || providers[0].Name != "DeepSeek" {
		t.Fatalf("providers = %+v", providers)
	}
	if got := req.URL.Query().Get("location[directory]"); got != "/work" {
		t.Fatalf("location[directory] = %q, want /work", got)
	}
}

func TestListModelsUsesLocationQuery(t *testing.T) {
	client, req, _ := newModelTestClient(t, http.StatusOK,
		`{"location":{},"data":[{"id":"p/m","modelID":"m","providerID":"p","name":"M"}]}`)

	models, err := client.ListModels(context.Background(), "/work")
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	if len(models) != 1 || models[0].ID != "p/m" || models[0].ModelID != "m" || models[0].ProviderID != "p" {
		t.Fatalf("models = %+v", models)
	}
	if got := req.URL.Query().Get("location[directory]"); got != "/work" {
		t.Fatalf("location[directory] = %q, want /work", got)
	}
}

func TestDefaultModelAllowsNull(t *testing.T) {
	client, _, _ := newModelTestClient(t, http.StatusOK, `{"location":{},"data":null}`)

	got, err := client.DefaultModel(context.Background(), "/work")
	if err != nil {
		t.Fatalf("DefaultModel() error = %v", err)
	}
	if got != nil {
		t.Fatalf("DefaultModel() = %+v, want nil", got)
	}
}

func TestDefaultModelDecodesValue(t *testing.T) {
	client, _, _ := newModelTestClient(t, http.StatusOK,
		`{"location":{},"data":{"id":"p/m","modelID":"m","providerID":"p","name":"M"}}`)

	got, err := client.DefaultModel(context.Background(), "/work")
	if err != nil {
		t.Fatalf("DefaultModel() error = %v", err)
	}
	if got == nil || got.ID != "p/m" {
		t.Fatalf("DefaultModel() = %+v", got)
	}
}

func TestListCredentialsMapsMetadataOnly(t *testing.T) {
	client, _, _ := newModelTestClient(t, http.StatusOK,
		`{"data":[{"id":"c1","integrationID":"p","label":"lework","active":true,"value":{"type":"key","key":"sk-secret"}}]}`)

	got, err := client.ListCredentials(context.Background())
	if err != nil {
		t.Fatalf("ListCredentials() error = %v", err)
	}
	if len(got) != 1 || got[0].ID != "c1" || !got[0].Active {
		t.Fatalf("credentials = %+v", got)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "value") {
		t.Fatalf("credential metadata leaked the payload: %s", raw)
	}
}

func TestCreateCredentialOmitsKeyFromResult(t *testing.T) {
	client, req, body := newModelTestClient(t, http.StatusOK,
		`{"data":{"id":"c1","integrationID":"p","label":"lework","active":true,"value":{"type":"key","key":"sk-secret"}}}`)

	got, err := client.CreateCredential(context.Background(), CredentialInput{
		IntegrationID: "p",
		Label:         "lework",
		Value:         CredentialValue{Type: "key", Key: "sk-x"},
		Activate:      true,
	})
	if err != nil {
		t.Fatalf("CreateCredential() error = %v", err)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/api/credential" {
		t.Fatalf("request = %s %s", req.Method, req.URL.Path)
	}
	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if sent["integrationID"] != "p" || sent["label"] != "lework" || sent["activate"] != true {
		t.Fatalf("sent body = %v", sent)
	}
	value, _ := sent["value"].(map[string]any)
	if value["type"] != "key" || value["key"] != "sk-x" {
		t.Fatalf("sent value = %v", value)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "value") {
		t.Fatalf("credential result leaked the payload: %s", raw)
	}
}

func TestDeleteCredentialEscapesID(t *testing.T) {
	client, req, _ := newModelTestClient(t, http.StatusNoContent, "")

	if err := client.DeleteCredential(context.Background(), "cred/1"); err != nil {
		t.Fatalf("DeleteCredential() error = %v", err)
	}
	if req.Method != http.MethodDelete || req.URL.Path != "/api/credential/cred/1" {
		t.Fatalf("request = %s %s", req.Method, req.URL.Path)
	}
	if req.URL.RawPath != "/api/credential/cred%2F1" {
		t.Fatalf("RawPath = %q, want escaped credential id", req.URL.RawPath)
	}
}

func TestListIntegrationsDecodesMethods(t *testing.T) {
	client, req, _ := newModelTestClient(t, http.StatusOK,
		`{"location":{},"data":[{"id":"deepseek","name":"DeepSeek","methods":[{"type":"key"},{"type":"oauth"}],"connections":[]}]}`)

	got, err := client.ListIntegrations(context.Background(), "/work")
	if err != nil {
		t.Fatalf("ListIntegrations() error = %v", err)
	}
	if len(got) != 1 || got[0].ID != "deepseek" || len(got[0].Methods) != 2 || got[0].Methods[0].Type != "key" {
		t.Fatalf("integrations = %+v", got)
	}
	if req.URL.Query().Get("location[directory]") != "/work" {
		t.Fatalf("location[directory] missing: %s", req.URL.RawQuery)
	}
}

func TestConfigEntriesDecodesDocuments(t *testing.T) {
	client, req, _ := newModelTestClient(t, http.StatusOK,
		`[{"type":"document","path":"/state/opencode-managed.json","info":{}},{"type":"directory","path":"/work"}]`)

	got, err := client.ConfigEntries(context.Background(), "/work")
	if err != nil {
		t.Fatalf("ConfigEntries() error = %v", err)
	}
	if len(got) != 2 || got[0].Type != "document" || got[0].Path != "/state/opencode-managed.json" {
		t.Fatalf("entries = %+v", got)
	}
	if req.URL.Query().Get("location[directory]") != "/work" {
		t.Fatalf("location[directory] missing: %s", req.URL.RawQuery)
	}
}

func TestReloadAcceptsNoContent(t *testing.T) {
	client, req, _ := newModelTestClient(t, http.StatusNoContent, "")

	if err := client.Reload(context.Background()); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/api/location/reload" {
		t.Fatalf("request = %s %s", req.Method, req.URL.Path)
	}
}
