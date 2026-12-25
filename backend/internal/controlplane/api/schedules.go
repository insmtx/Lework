package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/projectkey"
	"github.com/insmtx/lework/backend/internal/controlplane/projectpref"
	"github.com/insmtx/lework/backend/internal/controlplane/schedule"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// defaultScheduleTimezone 是未填时区时的默认值；显式时区必须能被时区库解析。
const defaultScheduleTimezone = "Asia/Shanghai"

// maxScheduleNameRunes 是名称上限，防止一条计划名字撑满列表。
const maxScheduleNameRunes = 100

// scheduleRunTimeout 是「立即运行」的独立上限：浏览器断开不应取消已经发出的
// prompt，而执行本身可能比普通请求慢。
const scheduleRunTimeout = 2 * time.Minute

// scheduleRunsDefaultLimit 与 scheduleRunsMaxLimit 收窄历史读取量，避免一次
// 拉回整张触发表；与 ctl 接口共用同一套边界。
const (
	scheduleRunsDefaultLimit = 20
	scheduleRunsMaxLimit     = 100
)

// ScheduleRunner 是手动触发入口；生产由调度器 Executor 满足。
//
// 只暴露一个方法，是因为 API 不该依赖执行器的内部结构：节点选择、会话复用
// 与 prompt 幂等都属于调度器，浏览器只发起一次「现在就跑」。
type ScheduleRunner interface {
	RunNow(ctx context.Context, userID, id string) (store.ScheduleRun, error)
}

// scheduleView 是浏览器看到的计划视图；last_run 只在有触发记录时非空。
type scheduleView struct {
	ID              string           `json:"id"`
	ProjectKey      string           `json:"project_key"`
	Name            string           `json:"name"`
	Instruction     string           `json:"instruction"`
	Timezone        string           `json:"timezone"`
	Cadence         string           `json:"cadence"`
	DaysOfWeek      []int            `json:"days_of_week"`
	Hour            int              `json:"hour"`
	Minute          int              `json:"minute"`
	IntervalMinutes int              `json:"interval_minutes"`
	Enabled         bool             `json:"enabled"`
	NotifyMode      string           `json:"notify_mode"`
	NotifyKeyword   string           `json:"notify_keyword"`
	NextRunAt       *time.Time       `json:"next_run_at"`
	LastRun         *scheduleRunView `json:"last_run"`
}

// scheduleRunView 是一次触发尝试的浏览器视图；error 由错误码与文案拼成。
type scheduleRunView struct {
	ID        uint      `json:"id,omitempty"`
	Trigger   string    `json:"trigger,omitempty"`
	Status    string    `json:"status"`
	At        time.Time `json:"at"`
	NodeID    string    `json:"node_id"`
	SessionID string    `json:"session_id"`
	Error     string    `json:"error"`
}

// scheduleInput 是创建请求体；指针字段让缺省与显式的 false 可区分。
type scheduleInput struct {
	ProjectKey      string `json:"project_key"`
	Name            string `json:"name"`
	Instruction     string `json:"instruction"`
	Timezone        string `json:"timezone"`
	Cadence         string `json:"cadence"`
	DaysOfWeek      []int  `json:"days_of_week"`
	Hour            int    `json:"hour"`
	Minute          int    `json:"minute"`
	IntervalMinutes int    `json:"interval_minutes"`
	Enabled         *bool  `json:"enabled"`
	NotifyMode      string `json:"notify_mode"`
	NotifyKeyword   string `json:"notify_keyword"`
}

// schedulePatch 是局部更新请求体；所有可编辑字段都是指针。
//
// project_key 本期不支持迁移（换项目会改变执行目标，属于新建计划），因此这里
// 根本不声明它，客户端发了也会被解码忽略。
type schedulePatch struct {
	Name            *string `json:"name"`
	Instruction     *string `json:"instruction"`
	Timezone        *string `json:"timezone"`
	Cadence         *string `json:"cadence"`
	DaysOfWeek      *[]int  `json:"days_of_week"`
	Hour            *int    `json:"hour"`
	Minute          *int    `json:"minute"`
	IntervalMinutes *int    `json:"interval_minutes"`
	Enabled         *bool   `json:"enabled"`
	NotifyMode      *string `json:"notify_mode"`
	NotifyKeyword   *string `json:"notify_keyword"`
}

// scheduleViewOf 把存储行映射成视图；run 为 nil 时 last_run 输出 null。
func scheduleViewOf(sch store.Schedule, run *store.ScheduleRun) scheduleView {
	days := sch.DaysOfWeek
	if days == nil {
		days = []int{}
	}
	view := scheduleView{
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
		runView := scheduleRunViewOf(*run)
		view.LastRun = &runView
	}
	return view
}

// scheduleRunViewOf 把错误码与文案拼成一行，便于列表直接展示。
func scheduleRunViewOf(run store.ScheduleRun) scheduleRunView {
	errText := run.ErrorCode
	switch {
	case run.ErrorCode != "" && run.ErrorMsg != "":
		errText = run.ErrorCode + ": " + run.ErrorMsg
	case run.ErrorMsg != "":
		errText = run.ErrorMsg
	}
	return scheduleRunView{
		ID:        run.ID,
		Trigger:   run.Trigger,
		Status:    run.Status,
		At:        run.ScheduledAt,
		NodeID:    run.NodeID,
		SessionID: run.SessionID,
		Error:     errText,
	}
}

// scheduleRunsLimit 解析历史条数；缺省取调用方默认值，越界交给调用方转成 400。
func scheduleRunsLimit(r *http.Request, def, max int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return def, nil
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 1 || parsed > max {
		return 0, fmt.Errorf("limit must be 1..%d", max)
	}
	return parsed, nil
}

// normalizeSchedule 就地校验并补默认值；创建与 PATCH 共用同一份规则。
func normalizeSchedule(sch *store.Schedule) error {
	sch.Name = strings.TrimSpace(sch.Name)
	if sch.Name == "" {
		return errors.New("name is required")
	}
	if utf8.RuneCountInString(sch.Name) > maxScheduleNameRunes {
		return errors.New("name is too long")
	}
	sch.Instruction = strings.TrimSpace(sch.Instruction)
	if sch.Instruction == "" {
		return errors.New("instruction is required")
	}

	switch sch.Cadence {
	case store.ScheduleCadenceDaily:
		sch.DaysOfWeek = nil
		sch.IntervalMinutes = 0
	case store.ScheduleCadenceWeekly:
		days, err := normalizeScheduleDays(sch.DaysOfWeek)
		if err != nil {
			return err
		}
		sch.DaysOfWeek = days
		sch.IntervalMinutes = 0
	case store.ScheduleCadenceInterval:
		if sch.IntervalMinutes < 5 || sch.IntervalMinutes > 10080 {
			return errors.New("interval_minutes must be between 5 and 10080")
		}
		if len(sch.DaysOfWeek) != 0 || sch.Hour != 0 || sch.Minute != 0 {
			return errors.New("interval cadence does not accept days_of_week, hour or minute")
		}
	default:
		return errors.New("cadence must be daily, weekly or interval")
	}

	if sch.Hour < 0 || sch.Hour > 23 {
		return errors.New("hour must be between 0 and 23")
	}
	if sch.Minute < 0 || sch.Minute > 59 {
		return errors.New("minute must be between 0 and 59")
	}

	sch.Timezone = strings.TrimSpace(sch.Timezone)
	if sch.Timezone == "" {
		sch.Timezone = defaultScheduleTimezone
	}
	if _, err := time.LoadLocation(sch.Timezone); err != nil {
		return fmt.Errorf("invalid timezone %q", sch.Timezone)
	}

	if sch.NotifyMode == "" {
		sch.NotifyMode = store.ScheduleNotifyAlways
	}
	switch sch.NotifyMode {
	case store.ScheduleNotifyAlways:
	case store.ScheduleNotifyKeyword:
		sch.NotifyKeyword = strings.TrimSpace(sch.NotifyKeyword)
		if sch.NotifyKeyword == "" {
			return errors.New("notify_keyword is required for keyword mode")
		}
	default:
		return errors.New("notify_mode must be always or keyword")
	}
	if sch.NotifyMode == store.ScheduleNotifyAlways {
		sch.NotifyKeyword = ""
	}
	return nil
}

// normalizeScheduleDays 去重并排序，逐个校验 0–6。
func normalizeScheduleDays(days []int) ([]int, error) {
	if len(days) == 0 {
		return nil, errors.New("days_of_week is required for weekly cadence")
	}
	out := make([]int, 0, len(days))
	for _, day := range days {
		if day < 0 || day > 6 {
			return nil, errors.New("days_of_week entries must be between 0 and 6")
		}
		if !slices.Contains(out, day) {
			out = append(out, day)
		}
	}
	slices.Sort(out)
	return out, nil
}

// projectVisible 判断项目 key 是否出现在当前身份可见节点的项目索引里。
//
// 索引不按账号分区，可见性必须在读取时施加；不可见的节点整行跳过，否则别人
// 节点上的项目会绕过成员过滤，让当前身份能建计划并探测到它的存在。
func (a *API) projectVisible(ctx context.Context, p authz.Principal, key string) (bool, error) {
	visible, err := authz.VisibleNodeIDs(ctx, a.store, p)
	if err != nil {
		return false, fmt.Errorf("authorize project: %w", err)
	}
	rows, err := a.store.ListProjectIndex(ctx)
	if err != nil {
		return false, fmt.Errorf("list project index: %w", err)
	}
	for _, row := range rows {
		if _, ok := visible[row.NodeID]; !ok {
			continue
		}
		if projectkey.Key(row.ProjectID, row.Canonical) == key {
			return true, nil
		}
	}
	return false, nil
}

// handleListSchedules 返回当前身份的全部计划，末次触发一并投影。
func (a *API) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal := a.principal(r)

	schedules, err := a.store.ListSchedulesFor(ctx, principal.UserID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	ids := make([]string, 0, len(schedules))
	for _, sch := range schedules {
		ids = append(ids, sch.ID)
	}
	lastRuns, err := a.store.ListLastRunsFor(ctx, ids)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}

	views := make([]scheduleView, 0, len(schedules))
	for _, sch := range schedules {
		var run *store.ScheduleRun
		if last, ok := lastRuns[sch.ID]; ok {
			run = &last
		}
		views = append(views, scheduleViewOf(sch, run))
	}
	writeJSON(w, http.StatusOK, views)
}

// handleCreateSchedule 新建一条计划；项目必须对当前身份可见。
func (a *API) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal := a.principal(r)

	var in scheduleInput
	if err := decodeRequest(w, r, &in); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	projectKey := strings.TrimSpace(in.ProjectKey)
	if projectKey == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "project_key is required")
		return
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	sch := store.Schedule{
		UserID:          principal.UserID,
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
		writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	visible, err := a.projectVisible(ctx, principal, projectKey)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !visible {
		writeAPIError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	archived, err := projectpref.Archived(ctx, a.store, principal.UserID, projectKey)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if archived {
		writeAPIError(w, http.StatusConflict, "project_archived", "project is archived")
		return
	}

	next, err := schedule.NextOccurrence(sch, time.Now())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	sch.NextRunAt = &next

	created, err := a.store.CreateSchedule(ctx, sch)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	writeJSON(w, http.StatusOK, scheduleViewOf(created, nil))
}

// handleUpdateSchedule 局部更新自己的计划；换项目不在本期范围。
func (a *API) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal := a.principal(r)
	id := r.PathValue("id")

	var patch schedulePatch
	if err := decodeRequest(w, r, &patch); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	sch, ok, err := a.store.GetScheduleFor(ctx, principal.UserID, id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "schedule not found")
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
		writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if timeChanged {
		next, err := schedule.NextOccurrence(sch, time.Now())
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
			return
		}
		sch.NextRunAt = &next
	}

	updated, err := a.store.UpdateScheduleFor(ctx, principal.UserID, sch)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !updated {
		writeAPIError(w, http.StatusNotFound, "not_found", "schedule not found")
		return
	}

	lastRuns, err := a.store.ListLastRunsFor(ctx, []string{sch.ID})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	var run *store.ScheduleRun
	if last, ok := lastRuns[sch.ID]; ok {
		run = &last
	}
	writeJSON(w, http.StatusOK, scheduleViewOf(sch, run))
}

// handleDeleteSchedule 删除自己的计划；别人名下的 id 一律 404。
func (a *API) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	deleted, err := a.store.DeleteScheduleFor(r.Context(), a.principal(r).UserID, r.PathValue("id"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !deleted {
		writeAPIError(w, http.StatusNotFound, "not_found", "schedule not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRunSchedule 立即执行一次；调度器未装配时明确回 503。
func (a *API) handleRunSchedule(w http.ResponseWriter, r *http.Request) {
	if a.schedules == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "unavailable", "scheduler unavailable")
		return
	}
	// 立即运行一旦发出就不该被浏览器取消：断页不该让已经在跑的会话半途丢弃。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), scheduleRunTimeout)
	defer cancel()
	run, err := a.schedules.RunNow(ctx, a.principal(r).UserID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, schedule.ErrScheduleNotFound) {
			writeAPIError(w, http.StatusNotFound, "not_found", "schedule not found")
			return
		}
		if errors.Is(err, schedule.ErrProjectArchived) {
			writeAPIError(w, http.StatusConflict, "project_archived", "project is archived")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	writeJSON(w, http.StatusOK, scheduleRunViewOf(run))
}

// handleListScheduleRuns 返回计划的触发历史，新的在前。
//
// 归属校验先于读取：别人名下的 id 与不存在的 id 都回 404，避免借历史接口
// 探测他人计划是否存在。
func (a *API) handleListScheduleRuns(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal := a.principal(r)

	sch, ok, err := a.store.GetScheduleFor(ctx, principal.UserID, r.PathValue("id"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "schedule not found")
		return
	}
	limit, err := scheduleRunsLimit(r, scheduleRunsDefaultLimit, scheduleRunsMaxLimit)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	rows, err := a.store.ListScheduleRunsFor(ctx, sch.ID, limit)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	views := make([]scheduleRunView, 0, len(rows))
	for _, row := range rows {
		views = append(views, scheduleRunViewOf(row))
	}
	writeJSON(w, http.StatusOK, views)
}
