package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/sessionqueue"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// SessionQueue 是会话排队消息的服务端入口；生产由 sessionqueue.Dispatcher 满足。
type SessionQueue interface {
	Enqueue(ctx context.Context, item store.SessionQueuedPrompt) (store.SessionQueuedPrompt, error)
	List(ctx context.Context, nodeID, sessionID string) ([]store.SessionQueuedPrompt, error)
	Cancel(ctx context.Context, nodeID, sessionID, id string) error
	SendNow(ctx context.Context, nodeID, sessionID, id string) (store.SessionQueuedPrompt, error)
}

type queuePromptRequest struct {
	Text        string        `json:"text"`
	CommandName string        `json:"command_name,omitempty"`
	Directory   string        `json:"directory,omitempty"`
	Skills      []promptSkill `json:"skills,omitempty"`
}

type queuedPromptView struct {
	ID          string        `json:"id"`
	Text        string        `json:"text"`
	CommandName string        `json:"command_name,omitempty"`
	Skills      []promptSkill `json:"skills,omitempty"`
	Status      string        `json:"status"`
	Error       string        `json:"error,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	SentAt      *time.Time    `json:"sent_at,omitempty"`
}

func queuedPromptViewOf(item store.SessionQueuedPrompt) queuedPromptView {
	view := queuedPromptView{
		ID:          item.ID,
		Text:        item.Text,
		CommandName: item.CommandName,
		Status:      item.Status,
		Error:       item.Error,
		CreatedAt:   item.CreatedAt,
		SentAt:      item.SentAt,
	}
	if len(item.Skills) > 0 {
		view.Skills = make([]promptSkill, len(item.Skills))
		for i, skill := range item.Skills {
			view.Skills[i] = promptSkill{ID: skill.ID}
		}
	}
	return view
}

// handleListSessionQueue 列出会话尚未结束的排队消息。
func (a *API) handleListSessionQueue(w http.ResponseWriter, r *http.Request) {
	if a.queue == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "queue_unavailable", "session queue is unavailable")
		return
	}
	items, err := a.queue.List(r.Context(), r.PathValue("nodeID"), r.PathValue("sessionID"))
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	views := make([]queuedPromptView, 0, len(items))
	for _, item := range items {
		views = append(views, queuedPromptViewOf(item))
	}
	writeJSON(w, http.StatusOK, views)
}

// handleEnqueueSessionPrompt 把执行中提交的消息持久化进服务端队列。
func (a *API) handleEnqueueSessionPrompt(w http.ResponseWriter, r *http.Request) {
	if a.queue == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "queue_unavailable", "session queue is unavailable")
		return
	}
	var req queuePromptRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	commandName := strings.TrimSpace(req.CommandName)
	if commandName == "" && strings.TrimSpace(req.Text) == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "text is required")
		return
	}
	if commandName != "" {
		view, ok, err := a.findNode(r.Context(), r.PathValue("nodeID"))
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
	}
	skills := make([]store.QueuedPromptSkill, 0, len(req.Skills))
	for _, skill := range req.Skills {
		if strings.TrimSpace(skill.ID) == "" {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "skill id is required")
			return
		}
		skills = append(skills, store.QueuedPromptSkill{ID: skill.ID})
	}
	created, err := a.queue.Enqueue(r.Context(), store.SessionQueuedPrompt{
		NodeID:      r.PathValue("nodeID"),
		SessionID:   r.PathValue("sessionID"),
		Directory:   req.Directory,
		Text:        req.Text,
		CommandName: commandName,
		Skills:      skills,
	})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, queuedPromptViewOf(created))
}

// handleCancelSessionPrompt 取消尚未下发的排队消息。
func (a *API) handleCancelSessionPrompt(w http.ResponseWriter, r *http.Request) {
	if a.queue == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "queue_unavailable", "session queue is unavailable")
		return
	}
	err := a.queue.Cancel(r.Context(), r.PathValue("nodeID"), r.PathValue("sessionID"), r.PathValue("queueID"))
	if err != nil {
		a.writeQueueError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSendSessionPromptNow 手动发送队首的暂停/失败项，保持会话串行。
func (a *API) handleSendSessionPromptNow(w http.ResponseWriter, r *http.Request) {
	if a.queue == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "queue_unavailable", "session queue is unavailable")
		return
	}
	item, err := a.queue.SendNow(r.Context(), r.PathValue("nodeID"), r.PathValue("sessionID"), r.PathValue("queueID"))
	if err != nil {
		a.writeQueueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, queuedPromptViewOf(item))
}

func (a *API) writeQueueError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sessionqueue.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, "not_found", "queued prompt not found")
	case errors.Is(err, sessionqueue.ErrNotHead):
		writeAPIError(w, http.StatusConflict, "queue_not_head", "queued prompt is not at the head")
	case errors.Is(err, sessionqueue.ErrBusy):
		writeAPIError(w, http.StatusConflict, "session_running", "session is running")
	case errors.Is(err, sessionqueue.ErrConflict):
		writeAPIError(w, http.StatusConflict, "queue_conflict", "queued prompt is no longer available")
	default:
		a.writeAgentError(w, err)
	}
}
