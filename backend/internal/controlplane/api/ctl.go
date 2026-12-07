package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/schedule"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

// ctlScopes 是节点凭证可用的作用域，与 authz.CtlAllowed 的白名单保持一致。
var ctlScopes = []string{
	string(authz.CtlNodeRead),
	string(authz.CtlProjectRead),
	string(authz.CtlScheduleRead),
	string(authz.CtlScheduleWrite),
	string(authz.CtlScheduleRun),
}

// ctlFeatures 是本次发布向 CLI 声明可用的功能集合。
var ctlFeatures = []string{
	ctlapi.FeatureSchedules,
	ctlapi.FeatureProjects,
	ctlapi.FeatureRun,
}

// RegisterCtl 挂载节点凭证认证的 ctl 路由。
//
// 由 Register 统一调用，生产与测试装配因此拿到同一组路由；ctl 路由不经
// 浏览器身份中间件，自行校验节点 Bearer 凭证。
func (a *API) RegisterCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ctl/v1/meta", a.ctl(a.handleCtlMeta))
	mux.HandleFunc("GET /api/ctl/v1/node", a.ctl(a.handleCtlNode))
	mux.HandleFunc("GET /api/ctl/v1/projects", a.ctl(a.handleCtlProjects))
	mux.HandleFunc("GET /api/ctl/v1/schedules", a.ctl(a.handleCtlSchedules))
	mux.HandleFunc("GET /api/ctl/v1/schedules/{id}", a.ctl(a.handleCtlScheduleGet))
	mux.HandleFunc("POST /api/ctl/v1/schedules", a.ctl(a.handleCtlScheduleCreate))
	mux.HandleFunc("PATCH /api/ctl/v1/schedules/{id}", a.ctl(a.handleCtlScheduleUpdate))
	mux.HandleFunc("DELETE /api/ctl/v1/schedules/{id}", a.ctl(a.handleCtlScheduleDelete))
	mux.HandleFunc("POST /api/ctl/v1/schedules/{id}/run", a.ctl(a.handleCtlScheduleRun))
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
	writeCtlData(w, ctlapi.Node{
		ID:           rec.ID,
		Name:         rec.Name,
		OS:           rec.OS,
		Arch:         rec.Arch,
		AgentVersion: rec.AgentVersion,
		Connected:    a.nodeConnected(rec),
		LastSeen:     rec.LastSeen,
	})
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
	out := make([]ctlapi.Project, 0, len(rows))
	for _, row := range rows {
		if row.NodeID != p.NodeID {
			continue
		}
		if row.CardKey != "" && row.ProjectKey != row.CardKey {
			continue // 别名行由代表行代表，避免同一路径出现两次
		}
		out = append(out, ctlapi.Project{Key: row.ProjectKey, Path: row.Canonical, VCS: row.VCS})
	}
	writeCtlData(w, out)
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
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	writeCtlData(w, ctlRunOf(run))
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
