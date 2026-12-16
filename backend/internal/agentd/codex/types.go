// Package codex speaks the Codex app-server JSON-RPC protocol.
//
// Codex app-server is experimental, so this file is the single place that
// owns the wire shapes the agent daemon consumes. Only fields the control
// plane needs are projected; unknown fields are ignored. Schemas live in
// docs/design and are snapshotted from codex-rs app-server v2.
package codex

import (
	"encoding/json"
	"fmt"
)

// rpcRequest is an outgoing JSON-RPC request. Params is kept raw so each
// caller binds its own params struct instead of sharing a map.
type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// rpcResponse is an incoming JSON-RPC response. Exactly one of Result and
// Error is meaningful; Result stays raw for the caller to decode.
type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

// rpcError is the JSON-RPC error object.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Notification is a server-to-client notification without an id.
type Notification struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Thread is a Codex conversation. Timestamps are Unix seconds.
type Thread struct {
	ID             string `json:"id"`
	Cwd            string `json:"cwd"`
	Name           string `json:"name"`
	Preview        string `json:"preview"`
	ParentThreadID string `json:"parentThreadId"`
	ProjectID      string `json:"projectId"`
	// Model 与 ModelProvider 是线程当前使用的模型；未上报时为空。
	Model         string       `json:"model"`
	ModelProvider string       `json:"modelProvider"`
	UpdatedAt     int64        `json:"updatedAt"`
	Status        ThreadStatus `json:"status"`
	Turns         []Turn       `json:"turns"`
}

// ThreadStatus is the tagged union of notLoaded, idle, systemError and active.
// Only the discriminator is needed; active flags are ignored.
type ThreadStatus struct {
	Type string `json:"type"`
}

// Turn is one user-initiated run inside a thread.
type Turn struct {
	ID          string       `json:"id"`
	Status      string       `json:"status"`
	Items       []ThreadItem `json:"items"`
	StartedAt   int64        `json:"startedAt"`
	CompletedAt int64        `json:"completedAt"`
}

// ThreadItem is one timeline entry. The wire payload is a tagged union whose
// "content" field means different things per variant, so UnmarshalJSON picks
// the variant before decoding. Unknown variants keep ID and Type only.
type ThreadItem struct {
	ID               string       `json:"id"`
	Type             string       `json:"type"`
	Text             string       `json:"text,omitempty"`
	Command          string       `json:"command,omitempty"`
	AggregatedOutput string       `json:"aggregatedOutput,omitempty"`
	ExitCode         *int         `json:"exitCode,omitempty"`
	DurationMs       *int64       `json:"durationMs,omitempty"`
	Cwd              string       `json:"cwd,omitempty"`
	Status           string       `json:"status,omitempty"`
	Content          []UserInput  `json:"content,omitempty"`
	Summary          []string     `json:"summary,omitempty"`
	Reasoning        []string     `json:"reasoning,omitempty"`
	Changes          []FileChange `json:"changes,omitempty"`
}

// UnmarshalJSON decodes the variant named by "type" so that userMessage
// content (UserInput[]) and reasoning content (string[]) never collide.
func (it *ThreadItem) UnmarshalJSON(data []byte) error {
	var head struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return fmt.Errorf("decode thread item header: %w", err)
	}
	it.ID, it.Type = head.ID, head.Type

	switch head.Type {
	case "userMessage":
		var v struct {
			Content []UserInput `json:"content"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("decode userMessage item %q: %w", head.ID, err)
		}
		it.Content = v.Content
	case "agentMessage":
		var v struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("decode agentMessage item %q: %w", head.ID, err)
		}
		it.Text = v.Text
	case "commandExecution":
		var v struct {
			Command          string `json:"command"`
			Cwd              string `json:"cwd"`
			Status           string `json:"status"`
			AggregatedOutput string `json:"aggregatedOutput"`
			ExitCode         *int   `json:"exitCode"`
			DurationMs       *int64 `json:"durationMs"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("decode commandExecution item %q: %w", head.ID, err)
		}
		it.Command, it.Cwd, it.Status = v.Command, v.Cwd, v.Status
		it.AggregatedOutput, it.ExitCode, it.DurationMs = v.AggregatedOutput, v.ExitCode, v.DurationMs
	case "reasoning":
		var v struct {
			Summary   []string `json:"summary"`
			Content   []string `json:"content"`
			Reasoning []string `json:"reasoning"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("decode reasoning item %q: %w", head.ID, err)
		}
		it.Summary = v.Summary
		it.Reasoning = v.Content
		if len(it.Reasoning) == 0 {
			// 兼容测试/内部编码使用同一字段名的情况，wire 仍以 content 为准。
			it.Reasoning = v.Reasoning
		}
	case "fileChange":
		var v struct {
			Changes []FileChange `json:"changes"`
			Status  string       `json:"status"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("decode fileChange item %q: %w", head.ID, err)
		}
		it.Changes, it.Status = v.Changes, v.Status
	}
	return nil
}

// FileChange is one path change inside a fileChange item. The wire kind is a
// tagged object ({type: add|delete|update}); only the tag is projected.
type FileChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Diff string `json:"diff"`
}

// UnmarshalJSON accepts both the tagged-object kind used by app-server v2 and
// the plain-string kind older snapshots emit.
func (fc *FileChange) UnmarshalJSON(data []byte) error {
	var raw struct {
		Path string          `json:"path"`
		Kind json.RawMessage `json:"kind"`
		Diff string          `json:"diff"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("decode file change: %w", err)
	}
	fc.Path, fc.Diff = raw.Path, raw.Diff
	if len(raw.Kind) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw.Kind, &fc.Kind); err != nil {
		var tagged struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw.Kind, &tagged); err != nil {
			return fmt.Errorf("decode file change kind: %w", err)
		}
		fc.Kind = tagged.Type
	}
	return nil
}

// UserInput is one turn input. Only the text variant carries Text; other
// variants (image, audio, file) are accepted and ignored.
type UserInput struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// ThreadListResponse is the thread/list result.
type ThreadListResponse struct {
	Data       []Thread `json:"data"`
	NextCursor *string  `json:"nextCursor"`
}

// Model is one entry from model/list; Model is the value turn/start accepts.
type Model struct {
	ID          string `json:"id"`
	Model       string `json:"model"`
	DisplayName string `json:"displayName"`
	IsDefault   bool   `json:"isDefault"`
	Hidden      bool   `json:"hidden"`
}

// ModelListResponse is the model/list result.
type ModelListResponse struct {
	Data       []Model `json:"data"`
	NextCursor *string `json:"nextCursor"`
}

// ThreadReadResponse is the thread/read result.
type ThreadReadResponse struct {
	Thread Thread `json:"thread"`
}

// ThreadStartResponse is the thread/start result.
type ThreadStartResponse struct {
	Thread Thread `json:"thread"`
}

// TurnStartParams is the thread-scoped request body for turn/start.
type TurnStartParams struct {
	ThreadID string      `json:"threadId"`
	Input    []UserInput `json:"input"`
	// Model 为空表示沿用线程当前模型。
	Model string `json:"model,omitempty"`
}

// TurnStartResponse is the turn/start result.
type TurnStartResponse struct {
	Turn Turn `json:"turn"`
}

// ThreadSetNameParams is the thread/setName request body.
type ThreadSetNameParams struct {
	ThreadID string `json:"threadId"`
	Name     string `json:"name"`
}

// ThreadDeleteParams is the thread/delete request body.
type ThreadDeleteParams struct {
	ThreadID string `json:"threadId"`
}

// AgentMessageDelta is the item/agentMessage/delta params.
type AgentMessageDelta struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
	Delta    string `json:"delta"`
}

// ItemEvent covers item/started and item/completed; the unused timestamp
// stays zero.
type ItemEvent struct {
	ThreadID      string     `json:"threadId"`
	TurnID        string     `json:"turnId"`
	Item          ThreadItem `json:"item"`
	StartedAtMs   int64      `json:"startedAtMs"`
	CompletedAtMs int64      `json:"completedAtMs"`
}

// TurnEvent covers turn/started and turn/completed.
type TurnEvent struct {
	ThreadID string `json:"threadId"`
	Turn     Turn   `json:"turn"`
}

// ThreadEvent is the thread/started params.
type ThreadEvent struct {
	Thread Thread `json:"thread"`
}

// ThreadStatusChanged is the thread/status/changed params.
type ThreadStatusChanged struct {
	ThreadID string       `json:"threadId"`
	Status   ThreadStatus `json:"status"`
}

// ThreadNameUpdated is the thread/name/updated params. ThreadName is empty
// when the server cleared the title.
type ThreadNameUpdated struct {
	ThreadID   string `json:"threadId"`
	ThreadName string `json:"threadName"`
}

// TurnDiffUpdated is the turn/diff/updated params.
type TurnDiffUpdated struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	Diff     string `json:"diff"`
}

// CommandApprovalParams is item/commandExecution/requestApproval.
type CommandApprovalParams struct {
	ItemID   string `json:"itemId"`
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	Command  string `json:"command"`
	Cwd      string `json:"cwd"`
	Reason   string `json:"reason"`
}

// FileChangeApprovalParams is item/fileChange/requestApproval.
type FileChangeApprovalParams struct {
	ItemID    string `json:"itemId"`
	ThreadID  string `json:"threadId"`
	TurnID    string `json:"turnId"`
	GrantRoot string `json:"grantRoot"`
	Reason    string `json:"reason"`
}

// PermissionsApprovalParams is item/permissions/requestApproval.
type PermissionsApprovalParams struct {
	ItemID   string `json:"itemId"`
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	Cwd      string `json:"cwd"`
	Reason   string `json:"reason"`
}
