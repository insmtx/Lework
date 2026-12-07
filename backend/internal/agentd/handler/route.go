package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/opencode"
)

// TaskRouteParams is the input for task.route. Text is the user's task; the
// directory is the node's "my directory" the task would land in by default.
type TaskRouteParams struct {
	Directory string `json:"directory"`
	Text      string `json:"text"`
}

// TaskRouteResult tells the caller where a new session belongs. Target is
// inbox, project or new; Directory is set only for project, Name for project
// and new. Anything the agent cannot verify is downgraded to inbox.
type TaskRouteResult struct {
	Target    string `json:"target"`
	Directory string `json:"directory,omitempty"`
	Name      string `json:"name,omitempty"`
}

const (
	routePromptTextLimit = 4000
	routeMessagesLimit   = 20
	routeTimeout         = 8 * time.Second
	routeInbox           = "inbox"
	routeProject         = "project"
	routeNew             = "new"
)

// routerDirectory is where hidden routing sessions live. It is inside the first
// workspace root so OpenCode can serve it, and filtered out of every listing.
func (h *Handler) routerDirectory() string {
	if len(h.workspaceRoots) == 0 {
		return filepath.Join(os.TempDir(), "lework-route")
	}
	return filepath.Join(h.workspaceRoots[0], ".lework", "route")
}

// trackRouterSession marks a session as internal. The runner uses
// IsRouterSession to drop its events instead of forwarding them to the UI.
func (h *Handler) trackRouterSession(sessionID string) {
	h.routerMu.Lock()
	h.routerSessions[sessionID] = struct{}{}
	h.routerMu.Unlock()
}

func (h *Handler) untrackRouterSession(sessionID string) {
	h.routerMu.Lock()
	delete(h.routerSessions, sessionID)
	h.routerMu.Unlock()
}

// IsRouterSession reports whether sessionID belongs to the hidden router.
func (h *Handler) IsRouterSession(sessionID string) bool {
	h.routerMu.Lock()
	defer h.routerMu.Unlock()
	_, ok := h.routerSessions[sessionID]
	return ok
}

// routeTask asks a throwaway OpenCode session where a task belongs. Every
// failure falls back to inbox: routing is an optimization, never a gate.
func (h *Handler) routeTask(ctx context.Context, p TaskRouteParams) TaskRouteResult {
	inbox := TaskRouteResult{Target: routeInbox}
	if strings.TrimSpace(p.Text) == "" {
		return inbox
	}
	ctx, cancel := context.WithTimeout(ctx, routeTimeout)
	defer cancel()

	projects, err := h.opencode.ListProjects(ctx)
	if err != nil {
		return inbox
	}
	candidates := filterRouteCandidates(projects, p.Directory, h.routerDirectory())
	if len(candidates) == 0 {
		return inbox
	}

	routerDir := h.routerDirectory()
	if err := os.MkdirAll(routerDir, 0o700); err != nil {
		return inbox
	}
	session, err := h.opencode.CreateSession(ctx, routerDir)
	if err != nil || session.ID == "" {
		return inbox
	}
	h.trackRouterSession(session.ID)
	defer func() {
		// 删除失败不影响已经给出的答案；清理用独立的短超时，避免超时后
		// WithoutCancel 丢掉全部时限而卡住返回。
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cleanupCancel()
		_ = h.opencode.DeleteSession(cleanupCtx, session.ID)
		h.untrackRouterSession(session.ID)
	}()

	if _, err := h.opencode.Prompt(
		ctx,
		session.ID,
		routePrompt(p.Text, p.Directory, candidates),
		nil,
	); err != nil {
		return inbox
	}
	if err := h.opencode.Wait(ctx, session.ID); err != nil {
		return inbox
	}
	page, err := h.opencode.Messages(ctx, session.ID, routeMessagesLimit, "")
	if err != nil {
		return inbox
	}
	reply, ok := lastAssistantText(page.Messages)
	if !ok {
		return inbox
	}
	return parseRouteDecision(reply, candidates)
}

// filterRouteCandidates drops directories the model must never be offered:
// the default inbox itself and the agent's internal router directory.
func filterRouteCandidates(projects []opencode.Project, excluded ...string) []opencode.Project {
	skip := make(map[string]struct{}, len(excluded))
	for _, dir := range excluded {
		if dir == "" {
			continue
		}
		skip[filepath.Clean(dir)] = struct{}{}
	}
	out := make([]opencode.Project, 0, len(projects))
	for _, project := range projects {
		if project.Canonical == "" {
			continue
		}
		if _, ok := skip[filepath.Clean(project.Canonical)]; ok {
			continue
		}
		out = append(out, project)
	}
	return out
}

// routePrompt asks for one strict JSON object. The wording keeps the model
// from inventing directories; the parser rejects anything not in candidates.
func routePrompt(text, inboxDir string, candidates []opencode.Project) string {
	trimmed := []rune(strings.TrimSpace(text))
	if len(trimmed) > routePromptTextLimit {
		trimmed = trimmed[:routePromptTextLimit]
	}

	var b strings.Builder
	b.WriteString("你是任务分派器。判断用户这条任务应该放在哪里。\n")
	b.WriteString("只输出一个 JSON 对象，不要解释，不要使用任何工具。\n\n")
	fmt.Fprintf(&b, "默认目录（我的目录）：%s\n\n", inboxDir)
	b.WriteString("已有项目：\n")
	for _, project := range candidates {
		fmt.Fprintf(&b, "- %s: %s\n", filepath.Base(project.Canonical), project.Canonical)
	}
	b.WriteString("\n可选结论：\n")
	b.WriteString(`{"target":"inbox"}  临时小事，留在默认目录` + "\n")
	b.WriteString(`{"target":"project","directory":"<上面某个项目的路径>"}  属于已有项目` + "\n")
	b.WriteString(`{"target":"new","name":"<单段目录名>"}  需要单独建项目` + "\n\n")
	b.WriteString("拿不准就选 inbox。\n\n")
	fmt.Fprintf(&b, "用户任务：%s", string(trimmed))
	return b.String()
}

// parseRouteDecision trusts only the JSON body and only directories that came
// from the project list, so a bad model reply cannot redirect a session.
func parseRouteDecision(reply string, candidates []opencode.Project) TaskRouteResult {
	start := strings.Index(reply, "{")
	end := strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return TaskRouteResult{Target: routeInbox}
	}
	var raw struct {
		Target    string `json:"target"`
		Directory string `json:"directory"`
		Name      string `json:"name"`
	}
	if err := json.Unmarshal([]byte(reply[start:end+1]), &raw); err != nil {
		return TaskRouteResult{Target: routeInbox}
	}

	switch raw.Target {
	case routeInbox:
		return TaskRouteResult{Target: routeInbox}
	case routeProject:
		want := filepath.Clean(raw.Directory)
		for _, candidate := range candidates {
			if filepath.Clean(candidate.Canonical) == want {
				return TaskRouteResult{
					Target:    routeProject,
					Directory: candidate.Canonical,
					Name:      filepath.Base(candidate.Canonical),
				}
			}
		}
	case routeNew:
		name := strings.TrimSpace(raw.Name)
		if validateProjectName(name) == nil {
			return TaskRouteResult{Target: routeNew, Name: name}
		}
	}
	return TaskRouteResult{Target: routeInbox}
}

// lastAssistantText skips the trailing idle turn. A failed idle outcome means
// the turn produced no trustworthy answer, so callers fall back to inbox.
func lastAssistantText(messages []opencode.Message) (string, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		if message.Role == "idle" {
			if message.Outcome != "" && message.Outcome != "succeeded" {
				return "", false
			}
			continue
		}
		if message.Role == "assistant" && strings.TrimSpace(message.Text) != "" {
			return message.Text, true
		}
	}
	return "", false
}
