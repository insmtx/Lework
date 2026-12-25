package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// ScheduleCadenceDaily 表示每天固定时刻触发。
	ScheduleCadenceDaily = "daily"
	// ScheduleCadenceWeekly 表示每周指定星期几触发。
	ScheduleCadenceWeekly = "weekly"
	// ScheduleCadenceInterval 表示从锚点起按固定分钟数触发。
	ScheduleCadenceInterval = "interval"

	// ScheduleNotifyAlways 表示每次执行都推送。
	ScheduleNotifyAlways = "always"
	// ScheduleNotifyKeyword 表示只有回复命中关键词才推送。
	ScheduleNotifyKeyword = "keyword"

	// ScheduleRunPending 表示已经占位、但还没确认 prompt 入队。
	ScheduleRunPending = "pending"
	// ScheduleRunSent 表示 prompt 已提交给节点。
	ScheduleRunSent = "sent"
	// ScheduleRunFailed 表示创建会话或发 prompt 失败。
	ScheduleRunFailed = "failed"
	// ScheduleRunSkipped 表示错过触发窗口，不补跑。
	ScheduleRunSkipped = "skipped"
)

// Schedule 是一个项目定时计划：到点在该项目的在线节点上发一条 prompt。
//
// 只保存「什么时候发、发到哪、发什么」，不保存执行状态：会话是否在跑、是否
// 等待审批始终以 OpenCode 为准。NextRunAt 与 Enabled 共用 idx_schedules_due，
// 调度器每轮只需扫一遍到期且未被租用的行。
//
// LeaseOwner / LeaseUntil 是跨实例防重：领取是一条条件 UPDATE，只有租约空闲
// 或已过期时 RowsAffected 才为 1，因此两个控制面实例不会同时处理同一次触发。
type Schedule struct {
	ID          string `gorm:"primaryKey"`
	UserID      string `gorm:"index"`
	ProjectKey  string `gorm:"index"`
	Name        string
	Instruction string
	Timezone    string

	Cadence    string
	DaysOfWeek []int `gorm:"serializer:json"`
	Hour       int
	Minute     int

	IntervalMinutes int

	Enabled bool `gorm:"index:idx_schedules_due,priority:1"`

	NotifyMode    string
	NotifyKeyword string

	NodeID    string
	SessionID string

	NextRunAt *time.Time `gorm:"index:idx_schedules_due,priority:2"`
	LastRunAt *time.Time

	LeaseOwner string
	LeaseUntil *time.Time

	CreatedAt time.Time
	UpdatedAt time.Time
}

// ScheduleRun 记录一次触发尝试，不代表执行生命周期。
//
// (ScheduleID, OccurrenceKey) 唯一，配合 prompt 的幂等键形成双重防重：重复
// tick、租约过期接手或手动重试都只会拿到同一行，而不是再发一次 prompt。
// Pending 是「已占位、未确认入队」的中间态，崩溃后凭这一行判断是否需要续跑。
type ScheduleRun struct {
	ID            uint   `gorm:"primaryKey"`
	ScheduleID    string `gorm:"index;uniqueIndex:ux_schedule_run_occurrence,priority:1"`
	OccurrenceKey string `gorm:"uniqueIndex:ux_schedule_run_occurrence,priority:2"`
	Trigger       string // scheduled | manual
	UserID        string
	ProjectKey    string
	NodeID        string `gorm:"index:idx_schedule_run_session,priority:1"`
	SessionID     string `gorm:"index:idx_schedule_run_session,priority:2"`
	Directory     string
	Status        string
	ErrorCode     string
	ErrorMsg      string
	ScheduledAt   time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// CreateSchedule 插入一条计划；ID 为空时生成 sch_<16 hex>。
//
// 调用方可以自带 ID（测试与导入场景），仅在为空时才生成，避免覆盖调用方
// 明确指定的键。
func (s *Store) CreateSchedule(ctx context.Context, sch Schedule) (Schedule, error) {
	if strings.TrimSpace(sch.ID) == "" {
		id, err := newScheduleID()
		if err != nil {
			return Schedule{}, err
		}
		sch.ID = id
	}
	sch.NextRunAt = utcTimePtr(sch.NextRunAt)
	sch.LastRunAt = utcTimePtr(sch.LastRunAt)
	if err := s.db.WithContext(ctx).Create(&sch).Error; err != nil {
		return Schedule{}, fmt.Errorf("create schedule %q: %w", sch.ID, err)
	}
	return sch, nil
}

// UpdateScheduleFor 覆盖某账号名下计划的可编辑字段，返回是否命中。
//
// user_id 只作为条件，账号无法改到别人的计划；调度器自有的列（last_run_at、
// 租约、复用的节点/会话）也不从这里写：它们由领取、推进与选会话的路径维护，
// 一次 PATCH 不该把它们重置成调用方结构体里的零值。next_run_at 仍可写，
// 因为改频率后 API 会重算它。
func (s *Store) UpdateScheduleFor(ctx context.Context, userID string, sch Schedule) (bool, error) {
	sch.NextRunAt = utcTimePtr(sch.NextRunAt)
	res := s.db.WithContext(ctx).
		Model(&Schedule{}).
		Where("id = ? AND user_id = ?", sch.ID, userID).
		Select("*").
		Omit("id", "created_at", "user_id", "last_run_at", "lease_owner", "lease_until", "node_id", "session_id").
		Updates(&sch)
	if res.Error != nil {
		return false, fmt.Errorf("update schedule %q: %w", sch.ID, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// DeleteScheduleFor 删除计划及其全部触发记录，返回是否删到计划。
//
// 先删有归属校验的计划，命中后才删它的 run：反过来的话，传入别人的计划 id
// 会清掉对方的触发历史，而计划本身因为 user_id 不匹配留了下来。
// 只删 schedule_runs，不删已经创建的 OpenCode 会话：那是用户的对话，删除
// 计划不应该连聊天记录一起消失。事务保证不会留下指向已删计划的 run。
func (s *Store) DeleteScheduleFor(ctx context.Context, userID, id string) (bool, error) {
	var deleted bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND user_id = ?", id, userID).Delete(&Schedule{})
		if res.Error != nil {
			return fmt.Errorf("delete schedule: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.Where("schedule_id = ?", id).Delete(&ScheduleRun{}).Error; err != nil {
			return fmt.Errorf("delete schedule runs: %w", err)
		}
		deleted = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("delete schedule %q: %w", id, err)
	}
	return deleted, nil
}

// ListSchedulesFor 返回某账号的全部计划，按创建顺序排列；空结果返回空切片。
func (s *Store) ListSchedulesFor(ctx context.Context, userID string) ([]Schedule, error) {
	rows := make([]Schedule, 0)
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list schedules for user %q: %w", userID, err)
	}
	return rows, nil
}

// GetScheduleFor 读取某账号的一条计划；未命中时 ok 为 false 且不视为错误。
func (s *Store) GetScheduleFor(ctx context.Context, userID, id string) (Schedule, bool, error) {
	var rows []Schedule
	if err := s.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		Limit(1).
		Find(&rows).Error; err != nil {
		return Schedule{}, false, fmt.Errorf("get schedule %q: %w", id, err)
	}
	if len(rows) == 0 {
		return Schedule{}, false, nil
	}
	return rows[0], true, nil
}

// ListDueSchedules 返回已到期且没有活跃租约的计划，按到期时间升序。
//
// 租约判断用传入的 now 而不是数据库时间：多实例共享同一个时钟来源，
// 也让测试能构造过期租约。到期但在别的实例手里的计划会被跳过。
func (s *Store) ListDueSchedules(ctx context.Context, now time.Time) ([]Schedule, error) {
	rows := make([]Schedule, 0)
	err := s.db.WithContext(ctx).
		Where("enabled = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now.UTC()).
		Where("lease_until IS NULL OR lease_until < ?", now.UTC()).
		Order("next_run_at ASC, id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list due schedules: %w", err)
	}
	return rows, nil
}

// ClaimSchedule 抢占一次触发，返回是否领到。
//
// 条件是「租约空闲或已过期」，由一条 UPDATE 原子完成，因此同一时刻只有一个
// 实例能拿到。比较基准是调用时的 time.Now()：上一实例崩溃留下的过期租约会被
// 正常接手，而不是让计划永久卡住。
func (s *Store) ClaimSchedule(ctx context.Context, id, owner string, until time.Time) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&Schedule{}).
		Where("id = ? AND (lease_until IS NULL OR lease_until < ?)", id, time.Now().UTC()).
		Updates(map[string]any{"lease_owner": owner, "lease_until": until.UTC()})
	if res.Error != nil {
		return false, fmt.Errorf("claim schedule %q: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// ReleaseScheduleLease 释放自己持有的租约；租约已被别人接手时静默成功。
func (s *Store) ReleaseScheduleLease(ctx context.Context, id, owner string) error {
	res := s.db.WithContext(ctx).
		Model(&Schedule{}).
		Where("id = ? AND lease_owner = ?", id, owner).
		Updates(map[string]any{"lease_owner": "", "lease_until": nil})
	if res.Error != nil {
		return fmt.Errorf("release lease of schedule %q: %w", id, res.Error)
	}
	return nil
}

// AdvanceSchedule 推进下一次触发时间并记录本次触发，同时清空租约。
//
// 条件里带上 lease_owner：租约过期后被别的实例接手时，晚到的旧 owner 不能
// 覆盖新 owner 的租约与 next_run_at，否则同一次触发会被再跑一遍。owner 已
// 不匹配时返回 (false, nil)，这是正常的并发结果，不是错误。
//
// 清空租约与推进时间必须在同一条 UPDATE 里：分成两步时进程若在中间退出，
// 计划会带着旧时间又到期一次，或带着已推进的时间却卡在旧租约上。
func (s *Store) AdvanceSchedule(ctx context.Context, id, owner string, next time.Time, lastRun time.Time) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&Schedule{}).
		Where("id = ? AND lease_owner = ?", id, owner).
		Updates(map[string]any{
			"next_run_at": next.UTC(),
			"last_run_at": lastRun.UTC(),
			"lease_owner": "",
			"lease_until": nil,
		})
	if res.Error != nil {
		return false, fmt.Errorf("advance schedule %q: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// AdvanceScheduleSkipped 推进下一次触发时间并清空租约，不写 last_run_at。
//
// 计划因外部条件（例如项目已归档）到点跳过时使用：跳过不是一次执行，不该
// 留下触发记录或刷新末次执行时间。条件同样带 lease_owner，避免覆盖他人的租约。
func (s *Store) AdvanceScheduleSkipped(ctx context.Context, id, owner string, next time.Time) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&Schedule{}).
		Where("id = ? AND lease_owner = ?", id, owner).
		Updates(map[string]any{
			"next_run_at": next.UTC(),
			"lease_owner": "",
			"lease_until": nil,
		})
	if res.Error != nil {
		return false, fmt.Errorf("advance skipped schedule %q: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// SetScheduleSession 记录计划最近复用的节点与会话，供下次到点直接续用。
func (s *Store) SetScheduleSession(ctx context.Context, id, nodeID, sessionID string) error {
	res := s.db.WithContext(ctx).
		Model(&Schedule{}).
		Where("id = ?", id).
		Updates(map[string]any{"node_id": nodeID, "session_id": sessionID})
	if res.Error != nil {
		return fmt.Errorf("set session of schedule %q: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("set session of schedule %q: schedule not found", id)
	}
	return nil
}

// UpsertScheduleRun 按 (schedule_id, occurrence_key) 插入触发记录；已存在时
// 返回已有行且不覆盖。
//
// 不覆盖是关键：pending 行可能已经代表一次正在进行或已完成的下发，后来的
// 重复触发只能复用它，不能把状态改回 pending 再发一次 prompt。
func (s *Store) UpsertScheduleRun(ctx context.Context, run ScheduleRun) (ScheduleRun, error) {
	run.ScheduledAt = run.ScheduledAt.UTC()
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "schedule_id"}, {Name: "occurrence_key"}},
		DoNothing: true,
	}).Create(&run).Error; err != nil {
		return ScheduleRun{}, fmt.Errorf("upsert schedule run: %w", err)
	}

	var rows []ScheduleRun
	if err := s.db.WithContext(ctx).
		Where("schedule_id = ? AND occurrence_key = ?", run.ScheduleID, run.OccurrenceKey).
		Limit(1).
		Find(&rows).Error; err != nil {
		return ScheduleRun{}, fmt.Errorf("load schedule run: %w", err)
	}
	if len(rows) == 0 {
		return ScheduleRun{}, fmt.Errorf("load schedule run: schedule %q occurrence %q not found", run.ScheduleID, run.OccurrenceKey)
	}
	return rows[0], nil
}

// GetScheduleRun 按主键读取触发记录；未命中时 ok 为 false 且不当作错误。
func (s *Store) GetScheduleRun(ctx context.Context, id uint) (ScheduleRun, bool, error) {
	var run ScheduleRun
	if err := s.db.WithContext(ctx).First(&run, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ScheduleRun{}, false, nil
		}
		return ScheduleRun{}, false, fmt.Errorf("get schedule run %d: %w", id, err)
	}
	return run, true, nil
}

// MarkScheduleRun 记录一次触发尝试的最终状态与错误摘要。
func (s *Store) MarkScheduleRun(ctx context.Context, id uint, status, errorCode, errorMsg string) error {
	res := s.db.WithContext(ctx).
		Model(&ScheduleRun{}).
		Where("id = ?", id).
		Updates(map[string]any{"status": status, "error_code": errorCode, "error_msg": errorMsg})
	if res.Error != nil {
		return fmt.Errorf("mark schedule run %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("mark schedule run %d: run not found", id)
	}
	return nil
}

// SetScheduleRunSession 记录这次触发最终使用的节点、会话与工作目录。
func (s *Store) SetScheduleRunSession(ctx context.Context, id uint, nodeID, sessionID, directory string) error {
	res := s.db.WithContext(ctx).
		Model(&ScheduleRun{}).
		Where("id = ?", id).
		Updates(map[string]any{"node_id": nodeID, "session_id": sessionID, "directory": directory})
	if res.Error != nil {
		return fmt.Errorf("set session of schedule run %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("set session of schedule run %d: run not found", id)
	}
	return nil
}

// ScheduleRunBySession 判断某个会话是否由计划触发，供推送侧改写通知。
//
// 同一会话理论上只对应一条 run（复用会话时也取最新一条），按 id 倒序取第一条；
// run 或它引用的计划已被删除时都返回 false，让通知退回普通路径。
func (s *Store) ScheduleRunBySession(ctx context.Context, nodeID, sessionID string) (Schedule, bool, error) {
	var runs []ScheduleRun
	if err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ?", nodeID, sessionID).
		Order("id DESC").
		Limit(1).
		Find(&runs).Error; err != nil {
		return Schedule{}, false, fmt.Errorf("lookup run by session %q/%q: %w", nodeID, sessionID, err)
	}
	if len(runs) == 0 {
		return Schedule{}, false, nil
	}

	var schedules []Schedule
	if err := s.db.WithContext(ctx).
		Where("id = ?", runs[0].ScheduleID).
		Limit(1).
		Find(&schedules).Error; err != nil {
		return Schedule{}, false, fmt.Errorf("lookup schedule %q: %w", runs[0].ScheduleID, err)
	}
	if len(schedules) == 0 {
		return Schedule{}, false, nil
	}
	return schedules[0], true, nil
}

// ListLastRunsFor 返回每个计划最近一次触发记录，缺失的计划不出现在结果里。
func (s *Store) ListLastRunsFor(ctx context.Context, scheduleIDs []string) (map[string]ScheduleRun, error) {
	out := make(map[string]ScheduleRun, len(scheduleIDs))
	if len(scheduleIDs) == 0 {
		return out, nil
	}

	var rows []ScheduleRun
	if err := s.db.WithContext(ctx).
		Where("schedule_id IN ?", scheduleIDs).
		Order("id DESC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list last schedule runs: %w", err)
	}
	for _, row := range rows {
		if _, ok := out[row.ScheduleID]; ok {
			continue
		}
		out[row.ScheduleID] = row
	}
	return out, nil
}

// ListScheduleRunsFor 返回某个计划最近的触发记录，新的在前。
//
// 计划详情只带 last_run 不够回答「昨天跑没跑、为什么失败」，而日报/周报这类
// 场景恰恰要回看历史；limit 由调用方收窄，避免一次拉全表。
func (s *Store) ListScheduleRunsFor(ctx context.Context, scheduleID string, limit int) ([]ScheduleRun, error) {
	if limit <= 0 {
		limit = 20
	}
	var rows []ScheduleRun
	if err := s.db.WithContext(ctx).
		Where("schedule_id = ?", scheduleID).
		Order("id DESC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list schedule runs: %w", err)
	}
	return rows, nil
}

// ListProjectIndexByKey 返回见过某个项目的全部节点索引，最新出现的排在前面。
//
// 手动合并的项目把源节点行留在 project_key=源 key、card_key=目标 key；
// 目标项目的查询必须同时命中卡片别名，否则计划会漏掉源节点。
func (s *Store) ListProjectIndexByKey(ctx context.Context, projectKey string) ([]ProjectIndex, error) {
	rows := make([]ProjectIndex, 0)
	if err := s.db.WithContext(ctx).
		Where("project_key = ? OR card_key = ?", projectKey, projectKey).
		Order("last_seen DESC, node_id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list project index %q: %w", projectKey, err)
	}
	return rows, nil
}

// newScheduleID 生成 sch 前缀的随机 ID，规则与节点、设备一致。
func newScheduleID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate schedule id: %w", err)
	}
	return "sch_" + hex.EncodeToString(buf), nil
}

// utcTimePtr 把可空时间统一存成 UTC。
//
// SQLite 对 datetime 做文本比较，混入本地偏移会让「谁更早」判断失真
// （17:00+08:00 会排在 09:00+00:00 之后）。落库与比较都走 UTC 后，
// 字符串顺序才与时刻顺序一致。
func utcTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
