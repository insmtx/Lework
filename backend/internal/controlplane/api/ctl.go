package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/node"
	"github.com/insmtx/lework/backend/internal/controlplane/projectpref"
	"github.com/insmtx/lework/backend/internal/controlplane/schedule"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

// ctlScopes 是节点凭证可用的作用域，与 authz.CtlAllowed 的白名单保持一致。
var ctlScopes = []string{
	string(authz.CtlNodeRead),
	string(authz.CtlProjectRead),
	string(authz.CtlProjectWrite),
	string(authz.CtlTaskRead),
	string(authz.CtlScheduleRead),
	string(authz.CtlScheduleWrite),
	string(authz.CtlScheduleRun),
}

// ctlFeatures 是本次发布向 CLI 声明可用的功能集合。
var ctlFeatures = []string{
	ctlapi.FeatureSchedules,
	ctlapi.FeatureProjects,
	ctlapi.FeatureProjectArchive,
	ctlapi.FeatureRun,
	ctlapi.FeatureRuns,
	ctlapi.FeatureOutput,
	ctlapi.FeatureTasks,
	ctlapi.FeatureNodes,
}

// RegisterCtl 挂载节点凭证认证的 ctl 路由。
//
// 由 Register 统一调用，生产与测试装配因此拿到同一组路由；ctl 路由不经
// 浏览器身份中间件，自行校验节点 Bearer 凭证。
func (a *API) RegisterCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ctl/v1/meta", a.ctl(a.handleCtlMeta))
	mux.HandleFunc("GET /api/ctl/v1/node", a.ctl(a.handleCtlNode))
	mux.HandleFunc("GET /api/ctl/v1/nodes", a.ctl(a.handleCtlNodes))
	mux.HandleFunc("GET /api/ctl/v1/projects", a.ctl(a.handleCtlProjects))
	mux.HandleFunc("PUT /api/ctl/v1/projects/{key}/archived", a.ctl(a.handleCtlProjectArchived))
	mux.HandleFunc("GET /api/ctl/v1/tasks", a.ctl(a.handleCtlTasks))
	mux.HandleFunc("GET /api/ctl/v1/schedules", a.ctl(a.handleCtlSchedules))
	mux.HandleFunc("GET /api/ctl/v1/schedules/{id}", a.ctl(a.handleCtlScheduleGet))
	mux.HandleFunc("POST /api/ctl/v1/schedules", a.ctl(a.handleCtlScheduleCreate))
	mux.HandleFunc("PATCH /api/ctl/v1/schedules/{id}", a.ctl(a.handleCtlScheduleUpdate))
	mux.HandleFunc("DELETE /api/ctl/v1/schedules/{id}", a.ctl(a.handleCtlScheduleDelete))
	mux.HandleFunc("POST /api/ctl/v1/schedules/{id}/run", a.ctl(a.handleCtlScheduleRun))
	mux.HandleFunc("GET /api/ctl/v1/schedules/{id}/runs", a.ctl(a.handleCtlScheduleRuns))
	mux.HandleFunc("GET /api/ctl/v1/schedules/{id}/output", a.ctl(a.handleCtlScheduleOutput))
}

// ctlBearer 只接受 Bearer；ctl 路由不使用 cookie 或 enrollment token。
func ctlBearer(r *http.Request) (string, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	raw = strings.TrimSpace(raw)
	return raw, ok && raw != ""
}

// ctl 用节点凭证解析身份后再交给业务 handler；失败区分未认领与凭证无效。
func (a *API) ctl(fn func(http.ResponseWriter, *http.Request, authz.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, ok := ctlBearer(r)
		if !ok {
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeUnauthenticated, "node credential required")
			return
		}
		p, ok, err := authz.ResolveNodeCredential(r.Context(), a.store, raw)
		switch {
		case errors.Is(err, authz.ErrNodeUnclaimed):
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeNodeUnclaimed, "node has no owner")
			return
		case err != nil:
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		case !ok:
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeUnauthenticated, "invalid credential")
			return
		}
		fn(w, r, p)
	}
}

// handleCtlMeta 汇报节点身份与可用能力。
func (a *API) handleCtlMeta(w http.ResponseWriter, _ *http.Request, p authz.Principal) {
	writeCtlData(w, ctlapi.Meta{
		APIVersion:    ctlapi.APIVersion,
		ServerVersion: a.authCfg.ServerVersion,
		NodeID:        p.NodeID,
		Owner:         p.UserID,
		Scopes:        ctlScopes,
		Features:      ctlFeatures,
		Warnings:      []string{},
	})
}

// handleCtlNode 返回本节点信息；节点在读与登录之间被删除时按不存在处理。
func (a *API) handleCtlNode(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlNodeRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	rec, ok, err := a.store.NodeByID(r.Context(), p.NodeID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "node not found")
		return
	}
	writeCtlData(w, ctlNodeOf(rec, a.nodeConnected(rec)))
}

// handleCtlNodes 列出 owner 账号名下的全部节点；只返回公开元数据，不含凭证。
func (a *API) handleCtlNodes(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlNodeRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	records, err := a.store.ListNodesForUser(r.Context(), p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	out := make([]ctlapi.Node, 0, len(records))
	for _, rec := range records {
		out = append(out, ctlNodeOf(rec, a.nodeConnected(rec)))
	}
	writeCtlData(w, out)
}

func ctlNodeOf(rec store.Node, connected bool) ctlapi.Node {
	return ctlapi.Node{
		ID:           rec.ID,
		Name:         rec.Name,
		OS:           rec.OS,
		Arch:         rec.Arch,
		AgentVersion: rec.AgentVersion,
		Connected:    connected,
		LastSeen:     rec.LastSeen,
	}
}

// handleCtlProjects 只返回本节点索引里的项目；索引不按节点分区，过滤在这里做。
func (a *API) handleCtlProjects(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlProjectRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	rows, err := a.store.ListProjectIndex(r.Context())
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	merges, err := loadProjectMerges(r.Context(), a.store, p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	prefs, err := a.store.ListProjectPreferencesFor(r.Context(), p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	archived := projectpref.ArchivedSet(prefs, merges)
	out := make([]ctlapi.Project, 0, len(rows))
	for _, row := range rows {
		if row.NodeID != p.NodeID {
			continue
		}
		if row.CardKey != "" && row.ProjectKey != row.CardKey &&
			resolveProjectMerge(merges, row.ProjectKey) != row.CardKey {
			continue // 别名行由代表行代表，避免同一路径出现两次
		}
		key := row.CardKey
		if key == "" {
			key = row.ProjectKey
		}
		key = resolveProjectMerge(merges, key)
		out = append(out, ctlapi.Project{
			Key:      key,
			Path:     row.Canonical,
			VCS:      row.VCS,
			Archived: projectpref.IsArchived(archived, merges, key),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return !out[i].Archived && out[j].Archived
	})
	writeCtlData(w, out)
}

// handleCtlProjectArchived 设置本节点项目的归档标记，保存到节点 owner 的偏好。
func (a *API) handleCtlProjectArchived(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlProjectWrite) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	key := r.PathValue("key")
	if strings.TrimSpace(key) == "" {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "project key is required")
		return
	}
	var in ctlapi.ProjectArchiveInput
	if err := decodeRequest(w, r, &in); err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "invalid request body")
		return
	}
	rows, err := a.store.ListProjectIndexByNode(r.Context(), p.NodeID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	merges, err := loadProjectMerges(r.Context(), a.store, p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	target := ""
	for _, row := range rows {
		rawCard := row.CardKey
		if rawCard == "" {
			rawCard = row.ProjectKey
		}
		card := resolveProjectMerge(merges, rawCard)
		if row.ProjectKey == key || rawCard == key || card == key ||
			resolveProjectMerge(merges, row.ProjectKey) == key {
			target = card
			break
		}
	}
	if target == "" {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "project not found")
		return
	}
	if err := a.store.SetProjectArchivedFor(r.Context(), p.UserID, target, in.Archived); err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCtlTasks 列出本节点（all_nodes=true 时为 owner 名下全部节点）在时间窗内
// 更新过的顶层会话。
//
// 时间窗用绝对时间（RFC3339），由调用方按自己的时区算好「今天」；控制面不做
// 时区推断，否则跨时区的 CLI 会拿到偏移一天的列表。
func (a *API) handleCtlTasks(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlTaskRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	query := r.URL.Query()
	since, err := ctlTimeBound(query.Get("since"))
	if err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "since must be RFC3339")
		return
	}
	until, err := ctlTimeBound(query.Get("until"))
	if err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "until must be RFC3339")
		return
	}
	allNodes := false
	if raw := strings.TrimSpace(query.Get("all_nodes")); raw != "" {
		allNodes, err = strconv.ParseBool(raw)
		if err != nil {
			writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "all_nodes must be a boolean")
			return
		}
	}

	project := strings.TrimSpace(query.Get("project"))
	nodeIDs := []string{p.NodeID}
	if allNodes {
		nodes, err := a.store.ListNodesForUser(r.Context(), p.UserID)
		if err != nil {
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		}
		nodeIDs = make([]string, 0, len(nodes))
		for _, rec := range nodes {
			nodeIDs = append(nodeIDs, rec.ID)
		}
	}
	type taskNode struct {
		id   string
		rows []store.ProjectIndex
	}
	targets := make([]taskNode, 0, len(nodeIDs))
	var allRows []store.ProjectIndex
	for _, id := range nodeIDs {
		rows, err := a.store.ListProjectIndexByNode(r.Context(), id)
		if err != nil {
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		}
		targets = append(targets, taskNode{id: id, rows: rows})
		allRows = append(allRows, rows...)
	}
	merges, err := loadProjectMerges(r.Context(), a.store, p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	prefs, err := a.store.ListProjectPreferencesFor(r.Context(), p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	archived := projectpref.ArchivedSet(prefs, merges)
	if project != "" && !ctlProjectKnown(allRows, project, merges) {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "project not found")
		return
	}

	tasks := make([]ctlapi.Task, 0)
	succeeded := 0
	var lastErr error
	for _, target := range targets {
		result, err := a.callAgent(r.Context(), target.id, "session.list", sessionListParams{})
		if err != nil {
			if !allNodes {
				writeCtlAgentError(w, err)
				return
			}
			lastErr = err
			continue
		}
		var views []sessionView
		if len(result) > 0 && string(result) != "null" {
			if err := json.Unmarshal(result, &views); err != nil {
				writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
				return
			}
		}
		succeeded++
		annotateProjectKeys(views, target.rows, merges)
		for _, view := range views {
			if view.ParentID != "" {
				continue // 子代理会话属于父任务内部执行，不是独立任务
			}
			if project != "" && view.ProjectKey != project {
				continue
			}
			if project == "" && projectpref.IsArchived(archived, merges, view.ProjectKey) {
				continue // 日常任务列表隐藏归档项目；显式按项目查询仍可参考
			}
			updated, _ := time.Parse(time.RFC3339, view.UpdatedAt)
			if !ctlInWindow(updated, since, until) {
				continue
			}
			created, _ := time.Parse(time.RFC3339, view.CreatedAt)
			tasks = append(tasks, ctlapi.Task{
				ID:         view.ID,
				NodeID:     target.id,
				Title:      view.Title,
				ProjectKey: view.ProjectKey,
				Directory:  view.Directory,
				Engine:     view.Engine,
				Outcome:    view.Outcome,
				Running:    view.Running,
				CreatedAt:  created,
				UpdatedAt:  updated,
			})
		}
	}
	if allNodes && len(targets) > 0 && succeeded == 0 && lastErr != nil {
		writeCtlAgentError(w, lastErr)
		return
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].UpdatedAt.IsZero() != tasks[j].UpdatedAt.IsZero() {
			return tasks[j].UpdatedAt.IsZero()
		}
		return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt)
	})
	writeCtlData(w, tasks)
}

// ctlTimeBound 解析可选的时间窗边界；空值表示该端不限。
func ctlTimeBound(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, raw)
}

// ctlInWindow 判断时间是否落在 [since, until)；零值边界表示不限。
func ctlInWindow(at, since, until time.Time) bool {
	if !since.IsZero() && at.Before(since) {
		return false
	}
	if !until.IsZero() && !at.Before(until) {
		return false
	}
	return true
}

func ctlProjectKnown(rows []store.ProjectIndex, key string, merges map[string]string) bool {
	for _, row := range rows {
		if row.ProjectKey == key || row.CardKey == key || resolveProjectMerge(merges, row.ProjectKey) == key {
			return true
		}
	}
	return false
}

// handleCtlSchedules 列出 owner 名下的计划，可按项目 key 过滤；last_run 一次查询补全。
func (a *API) handleCtlSchedules(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	rows, err := a.store.ListSchedulesFor(r.Context(), p.UserID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	visible := make([]store.Schedule, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, sch := range rows {
		if project != "" && sch.ProjectKey != project {
			continue
		}
		onNode, err := a.projectVisibleOnNode(r.Context(), p.NodeID, sch.ProjectKey)
		if err != nil {
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		}
		if !onNode {
			continue
		}
		visible = append(visible, sch)
		ids = append(ids, sch.ID)
	}
	runs, err := a.store.ListLastRunsFor(r.Context(), ids)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	out := make([]ctlapi.Schedule, 0, len(visible))
	for _, sch := range visible {
		var run *store.ScheduleRun
		if row, ok := runs[sch.ID]; ok {
			run = &row
		}
		out = append(out, ctlScheduleOf(sch, run))
	}
	writeCtlData(w, out)
}

// handleCtlScheduleGet 按 id 读 owner 名下的计划；不属于该账号的一律 404。
func (a *API) handleCtlScheduleGet(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	sch, ok, err := a.store.GetScheduleFor(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	onNode, err := a.projectVisibleOnNode(r.Context(), p.NodeID, sch.ProjectKey)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !onNode {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	runs, err := a.store.ListLastRunsFor(r.Context(), []string{sch.ID})
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	var run *store.ScheduleRun
	if row, ok := runs[sch.ID]; ok {
		run = &row
	}
	writeCtlData(w, ctlScheduleOf(sch, run))
}

// handleCtlScheduleCreate 新建一条属于节点 owner 的计划；项目须在本节点索引里。
func (a *API) handleCtlScheduleCreate(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleWrite) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	var in ctlapi.ScheduleInput
	if err := decodeRequest(w, r, &in); err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "invalid request body")
		return
	}
	projectKey := strings.TrimSpace(in.ProjectKey)
	if projectKey == "" {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "project_key is required")
		return
	}
	onNode, err := a.projectVisibleOnNode(r.Context(), p.NodeID, projectKey)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !onNode {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "project not found")
		return
	}
	archived, err := projectpref.Archived(r.Context(), a.store, p.UserID, projectKey)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if archived {
		writeCtlError(w, http.StatusConflict, ctlapi.CodeProjectArchived, "project is archived")
		return
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	sch := store.Schedule{
		UserID:          p.UserID,
		ProjectKey:      projectKey,
		Name:            in.Name,
		Instruction:     in.Instruction,
		Timezone:        in.Timezone,
		Cadence:         in.Cadence,
		DaysOfWeek:      in.DaysOfWeek,
		Hour:            in.Hour,
		Minute:          in.Minute,
		IntervalMinutes: in.IntervalMinutes,
		Enabled:         enabled,
		NotifyMode:      in.NotifyMode,
		NotifyKeyword:   in.NotifyKeyword,
	}
	if err := normalizeSchedule(&sch); err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, err.Error())
		return
	}
	next, err := schedule.NextOccurrence(sch, time.Now())
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	sch.NextRunAt = &next
	created, err := a.store.CreateSchedule(r.Context(), sch)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	writeCtlData(w, ctlScheduleOf(created, nil))
}

// handleCtlScheduleUpdate 局部更新 owner 名下的计划；项目不可改，且须仍在本节点。
func (a *API) handleCtlScheduleUpdate(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleWrite) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	var patch ctlapi.SchedulePatch
	if err := decodeRequest(w, r, &patch); err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "invalid request body")
		return
	}
	sch, ok, err := a.store.GetScheduleFor(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	onNode, err := a.projectVisibleOnNode(r.Context(), p.NodeID, sch.ProjectKey)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !onNode {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}

	timeChanged := false
	if patch.Name != nil {
		sch.Name = *patch.Name
	}
	if patch.Instruction != nil {
		sch.Instruction = *patch.Instruction
	}
	if patch.Timezone != nil {
		sch.Timezone = *patch.Timezone
		timeChanged = true
	}
	if patch.Cadence != nil {
		sch.Cadence = *patch.Cadence
		timeChanged = true
	}
	if patch.DaysOfWeek != nil {
		sch.DaysOfWeek = *patch.DaysOfWeek
		timeChanged = true
	}
	if patch.Hour != nil {
		sch.Hour = *patch.Hour
		timeChanged = true
	}
	if patch.Minute != nil {
		sch.Minute = *patch.Minute
		timeChanged = true
	}
	if patch.IntervalMinutes != nil {
		sch.IntervalMinutes = *patch.IntervalMinutes
		timeChanged = true
	}
	if patch.Enabled != nil {
		// 停用期间 next_run_at 保留原值；重新启用时才从当前时刻重算。
		if !sch.Enabled && *patch.Enabled {
			timeChanged = true
		}
		sch.Enabled = *patch.Enabled
	}
	if patch.NotifyMode != nil {
		sch.NotifyMode = *patch.NotifyMode
	}
	if patch.NotifyKeyword != nil {
		sch.NotifyKeyword = *patch.NotifyKeyword
	}

	if err := normalizeSchedule(&sch); err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, err.Error())
		return
	}
	if timeChanged {
		next, err := schedule.NextOccurrence(sch, time.Now())
		if err != nil {
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		}
		sch.NextRunAt = &next
	}
	updated, err := a.store.UpdateScheduleFor(r.Context(), p.UserID, sch)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !updated {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	runs, err := a.store.ListLastRunsFor(r.Context(), []string{sch.ID})
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	var run *store.ScheduleRun
	if row, ok := runs[sch.ID]; ok {
		run = &row
	}
	writeCtlData(w, ctlScheduleOf(sch, run))
}

// handleCtlScheduleDelete 删除 owner 名下的计划；先校验可见性再看是否命中。
func (a *API) handleCtlScheduleDelete(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleWrite) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	sch, ok, err := a.store.GetScheduleFor(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	onNode, err := a.projectVisibleOnNode(r.Context(), p.NodeID, sch.ProjectKey)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !onNode {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	deleted, err := a.store.DeleteScheduleFor(r.Context(), p.UserID, sch.ID)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !deleted {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCtlScheduleRun 立即执行一次；计划须在本节点可见，调度器缺席时回 503。
func (a *API) handleCtlScheduleRun(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleRun) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	if a.schedules == nil {
		writeCtlError(w, http.StatusServiceUnavailable, ctlapi.CodeUnavailable, "scheduler unavailable")
		return
	}
	sch, ok, err := a.store.GetScheduleFor(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	onNode, err := a.projectVisibleOnNode(r.Context(), p.NodeID, sch.ProjectKey)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !onNode {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	// 立即运行一旦发出就不该被客户端取消，与浏览器端点保持同样的语义。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), scheduleRunTimeout)
	defer cancel()
	run, err := a.schedules.RunNow(ctx, p.UserID, sch.ID)
	if err != nil {
		if errors.Is(err, schedule.ErrScheduleNotFound) {
			writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
			return
		}
		if errors.Is(err, schedule.ErrProjectArchived) {
			writeCtlError(w, http.StatusConflict, ctlapi.CodeProjectArchived, "project is archived")
			return
		}
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	writeCtlData(w, ctlRunOf(run))
}

// ctlRunsDefaultLimit 与 ctlRunsMaxLimit 收窄触发历史的单次读取量。
const (
	ctlRunsDefaultLimit = 10
	ctlRunsMaxLimit     = 100
	// ctlOutputMessages 只取最近若干条消息，足够覆盖最后一轮回复。
	ctlOutputMessages = 50
)

// ctlScheduleVisible 读取 owner 名下、且在本节点有项目的计划。
func (a *API) ctlScheduleVisible(ctx context.Context, p authz.Principal, id string) (store.Schedule, bool, error) {
	sch, ok, err := a.store.GetScheduleFor(ctx, p.UserID, id)
	if err != nil || !ok {
		return store.Schedule{}, ok, err
	}
	onNode, err := a.projectVisibleOnNode(ctx, p.NodeID, sch.ProjectKey)
	if err != nil {
		return store.Schedule{}, false, err
	}
	return sch, onNode, nil
}

// handleCtlScheduleRuns 返回计划的触发历史，新的在前；用于核对日报/周报是否跑过。
func (a *API) handleCtlScheduleRuns(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	sch, ok, err := a.ctlScheduleVisible(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}
	limit, err := scheduleRunsLimit(r, ctlRunsDefaultLimit, ctlRunsMaxLimit)
	if err != nil {
		writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, err.Error())
		return
	}
	rows, err := a.store.ListScheduleRunsFor(r.Context(), sch.ID, limit)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	out := make([]ctlapi.Run, 0, len(rows))
	for _, row := range rows {
		out = append(out, ctlRunOf(row))
	}
	writeCtlData(w, out)
}

// handleCtlScheduleOutput 读取一次运行所用会话的最后一条助手回复。
//
// 只允许读取本节点执行、owner 名下的计划产物：节点凭证不能借计划去翻看其他
// 节点或任意会话的内容。run 缺省取最近一次触发。计划会复用会话，因此取到的
// 是会话当前最新回复，而不是运行当时的快照。
func (a *API) handleCtlScheduleOutput(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	if !authz.CtlAllowed(p, authz.CtlScheduleRead) {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "forbidden")
		return
	}
	sch, ok, err := a.ctlScheduleVisible(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	if !ok {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule not found")
		return
	}

	var run store.ScheduleRun
	if raw := strings.TrimSpace(r.URL.Query().Get("run")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			writeCtlError(w, http.StatusBadRequest, ctlapi.CodeInvalidArgument, "run must be a schedule run id")
			return
		}
		found, ok, err := a.store.GetScheduleRun(r.Context(), uint(parsed))
		if err != nil {
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		}
		if !ok || found.ScheduleID != sch.ID {
			writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule run not found")
			return
		}
		run = found
	} else {
		rows, err := a.store.ListScheduleRunsFor(r.Context(), sch.ID, 1)
		if err != nil {
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		}
		if len(rows) == 0 {
			writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "schedule has no runs")
			return
		}
		run = rows[0]
	}

	if run.SessionID == "" {
		writeCtlError(w, http.StatusNotFound, ctlapi.CodeNotFound, "run has no session")
		return
	}
	if run.NodeID != p.NodeID {
		writeCtlError(w, http.StatusForbidden, ctlapi.CodeForbidden, "run belongs to another node")
		return
	}

	raw, err := a.callAgent(r.Context(), run.NodeID, "session.messages", struct {
		SessionID string `json:"session_id"`
		Limit     int    `json:"limit"`
	}{SessionID: run.SessionID, Limit: ctlOutputMessages})
	if err != nil {
		writeCtlAgentError(w, err)
		return
	}
	writeCtlData(w, ctlapi.ScheduleOutput{
		RunID:     run.ID,
		Status:    run.Status,
		At:        run.ScheduledAt,
		NodeID:    run.NodeID,
		SessionID: run.SessionID,
		Reply:     lastAssistantReply(raw),
	})
}

// writeCtlAgentError 把节点转发错误折成稳定的 ctl 错误码。
func writeCtlAgentError(w http.ResponseWriter, err error) {
	var remote *node.RemoteError
	switch {
	case errors.Is(err, node.ErrNodeOffline), errors.Is(err, node.ErrConnectionClosed),
		errors.Is(err, context.DeadlineExceeded):
		writeCtlError(w, http.StatusServiceUnavailable, ctlapi.CodeUnavailable, "node is offline")
	case errors.As(err, &remote):
		message := remote.Message
		if message == "" {
			message = "agent returned an error"
		}
		writeCtlError(w, http.StatusBadGateway, ctlapi.CodeUnavailable, message)
	default:
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
	}
}

// lastAssistantReply 取最后一条助手回复，并保留原有换行与列表格式。
//
// push.AssistantReply 会把空白压成一行，适合 120 字通知；日报/周报贴到终端
// 时不能这样，否则 Markdown 结构全丢。这里只做兼容解析，不改写正文。
type ctlReplyPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type ctlReplyMessage struct {
	Role  string         `json:"role"`
	Text  string         `json:"text"`
	Parts []ctlReplyPart `json:"parts"`
}

func lastAssistantReply(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var messages []ctlReplyMessage
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		if err := json.Unmarshal(raw, &messages); err != nil {
			return ""
		}
	} else {
		var page struct {
			Messages []ctlReplyMessage `json:"messages"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return ""
		}
		messages = page.Messages
	}
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Role != "assistant" {
			continue
		}
		if text := strings.TrimSpace(msg.Text); text != "" {
			return text
		}
		return strings.TrimSpace(joinCtlReplyParts(msg.Parts))
	}
	return ""
}

// joinCtlReplyParts 优先只拼 type=="text" 的片段；旧负载可能不带 type，只有在
// 找不到任何带类型正文时才退回这些片段。
func joinCtlReplyParts(parts []ctlReplyPart) string {
	var typed, untyped []string
	for _, part := range parts {
		if strings.TrimSpace(part.Text) == "" {
			continue
		}
		switch part.Type {
		case "text":
			typed = append(typed, part.Text)
		case "":
			untyped = append(untyped, part.Text)
		}
	}
	if len(typed) > 0 {
		return strings.Join(typed, "")
	}
	return strings.Join(untyped, "")
}

// projectVisibleOnNode 判断项目是否出现在该节点的索引里；计划只对本节点可见。
func (a *API) projectVisibleOnNode(ctx context.Context, nodeID, projectKey string) (bool, error) {
	rows, err := a.store.ListProjectIndexByKey(ctx, projectKey)
	if err != nil {
		return false, fmt.Errorf("判断项目可见性: %w", err)
	}
	for _, row := range rows {
		if row.NodeID == nodeID {
			return true, nil
		}
	}
	return false, nil
}

// ctlScheduleOf 把存储行映射成 ctl 视图；run 为 nil 时 last_run 输出 null。
func ctlScheduleOf(sch store.Schedule, run *store.ScheduleRun) ctlapi.Schedule {
	days := sch.DaysOfWeek
	if days == nil {
		days = []int{}
	}
	view := ctlapi.Schedule{
		ID:              sch.ID,
		ProjectKey:      sch.ProjectKey,
		Name:            sch.Name,
		Instruction:     sch.Instruction,
		Timezone:        sch.Timezone,
		Cadence:         sch.Cadence,
		DaysOfWeek:      days,
		Hour:            sch.Hour,
		Minute:          sch.Minute,
		IntervalMinutes: sch.IntervalMinutes,
		Enabled:         sch.Enabled,
		NotifyMode:      sch.NotifyMode,
		NotifyKeyword:   sch.NotifyKeyword,
		NextRunAt:       sch.NextRunAt,
	}
	if run != nil {
		runView := ctlRunOf(*run)
		view.LastRun = &runView
	}
	return view
}

// ctlRunOf 把错误码与文案拼成一行，与浏览器视图保持一致。
func ctlRunOf(run store.ScheduleRun) ctlapi.Run {
	errText := run.ErrorCode
	switch {
	case run.ErrorCode != "" && run.ErrorMsg != "":
		errText = run.ErrorCode + ": " + run.ErrorMsg
	case run.ErrorMsg != "":
		errText = run.ErrorMsg
	}
	return ctlapi.Run{
		ID:        run.ID,
		Trigger:   run.Trigger,
		Status:    run.Status,
		At:        run.ScheduledAt,
		NodeID:    run.NodeID,
		SessionID: run.SessionID,
		Error:     errText,
	}
}

// writeCtlData 用统一信封写成功响应；载荷无法编码属于服务端错误。
func writeCtlData(w http.ResponseWriter, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, ctlapi.Envelope{Schema: ctlapi.APIVersion, OK: true, Data: raw})
}

// writeCtlError 写出 ctl 统一的错误封套。
func writeCtlError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ctlapi.Envelope{
		Schema: ctlapi.APIVersion,
		OK:     false,
		Error:  &ctlapi.Error{Code: code, Message: message},
	})
}
