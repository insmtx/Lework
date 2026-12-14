package store

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UsageSession 是会话级用量维度表：只存身份、归属、最近活动和对账用的
// 引擎自报汇总，不存消息正文，也不缓存轮次聚合（Sum 永远现场算）。
type UsageSession struct {
	NodeID    string `gorm:"primaryKey;column:node_id"`
	SessionID string `gorm:"primaryKey;column:session_id"`
	ParentID  string `gorm:"column:parent_id;index"`
	ProjectID string `gorm:"column:project_id;index"`
	// ProjectKey 是控制面聚合键（与 ProjectIndex 一致），不是 OpenCode 原始 id。
	ProjectKey    string `gorm:"column:project_key;index"`
	Directory     string
	Title         string
	Engine        string `gorm:"index"`
	ModelProvider string `gorm:"column:model_provider"`
	ModelID       string `gorm:"column:model_id;index"`

	SourceCreatedAt time.Time `gorm:"column:source_created_at"`
	SourceUpdatedAt time.Time `gorm:"column:source_updated_at"`
	FirstTurnAt     *time.Time
	LastTurnAt      *time.Time
	// LastMessageAt 是增量同步的 watermark。
	LastMessageAt *time.Time `gorm:"column:last_message_at"`
	// LastPrompt* 用于跨页把页首 assistant 配回最近的 user 消息。
	LastPromptMessageID *string    `gorm:"column:last_prompt_message_id"`
	LastPromptAt        *time.Time `gorm:"column:last_prompt_at"`
	// Fork* 记录复制边界，边界之前的轮次标记为 copied。
	ForkedFrom            string    `gorm:"column:forked_from"`
	ForkBoundaryType      string    `gorm:"column:fork_boundary_type"`
	ForkBoundaryMessageID string    `gorm:"column:fork_boundary_message_id"`
	LastSeenAt            time.Time `gorm:"column:last_seen_at;index"`
	SyncedAt              time.Time `gorm:"column:synced_at"`

	// Reported* 是引擎自报的会话级汇总，只用于核对；引擎不提供时为空。
	ReportedCostMicros       *int64 `gorm:"column:reported_cost_micros"`
	ReportedCostCurrency     string `gorm:"column:reported_cost_currency"`
	ReportedInputTokens      *int64 `gorm:"column:reported_input_tokens"`
	ReportedOutputTokens     *int64 `gorm:"column:reported_output_tokens"`
	ReportedReasoningTokens  *int64 `gorm:"column:reported_reasoning_tokens"`
	ReportedCacheReadTokens  *int64 `gorm:"column:reported_cache_read_tokens"`
	ReportedCacheWriteTokens *int64 `gorm:"column:reported_cache_write_tokens"`

	CreatedAt time.Time
	UpdatedAt time.Time
}

// UsageTurn 是一行一个已完成轮次：OpenCode 一条 assistant 消息，Codex 一个
// Turn。主键带 session_id，fork 复用 message id 时不会跨会话覆盖。
type UsageTurn struct {
	NodeID     string `gorm:"primaryKey;column:node_id"`
	SessionID  string `gorm:"primaryKey;column:session_id;index:idx_usage_turn_session"`
	TurnID     string `gorm:"primaryKey;column:turn_id"`
	MessageID  string `gorm:"column:message_id;index"`
	ParentID   string `gorm:"column:parent_id;index"`
	ProjectKey string `gorm:"column:project_key;index:idx_usage_turn_project_time,priority:1"`

	PromptMessageID *string    `gorm:"column:prompt_message_id"`
	PromptAt        *time.Time `gorm:"column:prompt_at"`
	StartedAt       time.Time  `gorm:"column:started_at;index:idx_usage_turn_project_time,priority:2"`
	CompletedAt     time.Time  `gorm:"column:completed_at"`
	DurationMS      int64      `gorm:"column:duration_ms"`
	// Copied 表示 fork 复制来的历史，不是在当前会话实际执行的。
	Copied bool `gorm:"column:copied;index"`

	ModelProvider string `gorm:"column:model_provider;index"`
	ModelID       string `gorm:"column:model_id;index"`
	Engine        string `gorm:"index"`
	Finish        string
	Outcome       string

	InputTokens      *int64 `gorm:"column:input_tokens"`
	OutputTokens     *int64 `gorm:"column:output_tokens"`
	ReasoningTokens  *int64 `gorm:"column:reasoning_tokens"`
	CacheReadTokens  *int64 `gorm:"column:cache_read_tokens"`
	CacheWriteTokens *int64 `gorm:"column:cache_write_tokens"`
	CostMicros       *int64 `gorm:"column:cost_micros"`
	CostCurrency     string `gorm:"column:cost_currency"`

	CreatedAt time.Time
	UpdatedAt time.Time
}

// UsageSyncState 记录每个节点最近一次同步的结果，供状态页判断新鲜度。
type UsageSyncState struct {
	NodeID         string `gorm:"primaryKey;column:node_id"`
	LastStartedAt  time.Time
	LastFinishedAt *time.Time
	LastError      string
	SessionsSeen   int
	SessionsFailed int
	// ListTruncated 表示会话列举达到 agent 上限，历史可能不全。
	ListTruncated bool `gorm:"column:list_truncated"`
}

// UsageLease 是采集器的全局单行租约；LeaseUntil 为 nil 表示无人持有。
type UsageLease struct {
	Name       string     `gorm:"primaryKey;column:name"`
	Owner      string     `gorm:"column:owner"`
	LeaseUntil *time.Time `gorm:"column:lease_until"`
}

// usageSessionUpdateColumns 排除 CreatedAt，重复同步不会重置创建时间。
var usageSessionUpdateColumns = []string{
	"parent_id", "project_id", "project_key", "directory", "title", "engine",
	"model_provider", "model_id", "source_created_at", "source_updated_at",
	"first_turn_at", "last_turn_at", "last_message_at", "last_prompt_message_id",
	"last_prompt_at", "forked_from", "fork_boundary_type", "fork_boundary_message_id",
	"last_seen_at", "synced_at", "reported_cost_micros", "reported_cost_currency",
	"reported_input_tokens", "reported_output_tokens", "reported_reasoning_tokens",
	"reported_cache_read_tokens", "reported_cache_write_tokens", "updated_at",
}

var usageTurnUpdateColumns = []string{
	"message_id", "parent_id", "project_key", "prompt_message_id", "prompt_at",
	"started_at", "completed_at", "duration_ms", "copied", "model_provider",
	"model_id", "engine", "finish", "outcome", "input_tokens", "output_tokens",
	"reasoning_tokens", "cache_read_tokens", "cache_write_tokens", "cost_micros",
	"cost_currency", "updated_at",
}

// utcPtr 统一可空时间的时区，避免 SQLite/PostgreSQL 下比较漂移。
func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// UpsertUsageSession 幂等写入会话维度；重复同步只更新可变字段。
func (s *Store) UpsertUsageSession(ctx context.Context, row UsageSession) error {
	row.SourceCreatedAt = row.SourceCreatedAt.UTC()
	row.SourceUpdatedAt = row.SourceUpdatedAt.UTC()
	row.FirstTurnAt = utcPtr(row.FirstTurnAt)
	row.LastTurnAt = utcPtr(row.LastTurnAt)
	row.LastMessageAt = utcPtr(row.LastMessageAt)
	row.LastPromptAt = utcPtr(row.LastPromptAt)
	row.LastSeenAt = row.LastSeenAt.UTC()
	row.SyncedAt = row.SyncedAt.UTC()
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "node_id"}, {Name: "session_id"}},
		DoUpdates: clause.AssignmentColumns(usageSessionUpdateColumns),
	}).Create(&row).Error; err != nil {
		return fmt.Errorf("upsert usage session %s/%s: %w", row.NodeID, row.SessionID, err)
	}
	return nil
}

// GetUsageSession 读取单个会话维度；未命中时 ok 为 false 且不当作错误。
func (s *Store) GetUsageSession(ctx context.Context, nodeID, sessionID string) (UsageSession, bool, error) {
	var rows []UsageSession
	err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ?", nodeID, sessionID).
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return UsageSession{}, false, fmt.Errorf("get usage session %s/%s: %w", nodeID, sessionID, err)
	}
	if len(rows) == 0 {
		return UsageSession{}, false, nil
	}
	return rows[0], true, nil
}

// ListUsageTurns 返回一个会话的全部轮次，按开始时间升序。
//
// 只用于核对与测试；聚合查询按维度现场 GROUP BY，不依赖这个读法。
func (s *Store) ListUsageTurns(ctx context.Context, nodeID, sessionID string) ([]UsageTurn, error) {
	rows := make([]UsageTurn, 0)
	if err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ?", nodeID, sessionID).
		Order("started_at ASC, turn_id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list usage turns %s/%s: %w", nodeID, sessionID, err)
	}
	return rows, nil
}

// UpsertUsageTurns 批量幂等写入轮次；空切片是合法的无操作。
// 同一批次内重复的主键会在 PostgreSQL 上触发「cannot affect row a second
// time」，因此先按主键去重（后者覆盖前者）；非法的时长会整批拒绝，避免把
// 负时长或倒序时间写进库。
func (s *Store) UpsertUsageTurns(ctx context.Context, rows []UsageTurn) error {
	if len(rows) == 0 {
		return nil
	}
	deduped := make([]UsageTurn, 0, len(rows))
	index := make(map[[3]string]int, len(rows))
	for _, row := range rows {
		if row.DurationMS < 0 {
			return fmt.Errorf("upsert usage turn %s/%s: negative duration %d", row.SessionID, row.TurnID, row.DurationMS)
		}
		if row.CompletedAt.Before(row.StartedAt) {
			return fmt.Errorf("upsert usage turn %s/%s: completed before started", row.SessionID, row.TurnID)
		}
		key := [3]string{row.NodeID, row.SessionID, row.TurnID}
		if at, ok := index[key]; ok {
			deduped[at] = row
			continue
		}
		index[key] = len(deduped)
		deduped = append(deduped, row)
	}
	for i := range deduped {
		deduped[i].StartedAt = deduped[i].StartedAt.UTC()
		deduped[i].CompletedAt = deduped[i].CompletedAt.UTC()
		deduped[i].PromptAt = utcPtr(deduped[i].PromptAt)
	}
	// prompt 只能保留不能清空：增量窗口以 assistant 开头时本轮解析不到 prompt，
	// 直接覆盖会把上次已配对的对话写回 NULL，造成对话耗时反复漂移。
	// 已有行必须带表名限定：PostgreSQL 在 DO UPDATE 里把未限定列视为歧义。
	assignments := clause.Set{
		{Column: clause.Column{Name: "prompt_message_id"}, Value: gorm.Expr("COALESCE(excluded.prompt_message_id, usage_turns.prompt_message_id)")},
		{Column: clause.Column{Name: "prompt_at"}, Value: gorm.Expr("COALESCE(excluded.prompt_at, usage_turns.prompt_at)")},
	}
	for _, assignment := range clause.AssignmentColumns(usageTurnUpdateColumns) {
		if assignment.Column.Name == "prompt_message_id" || assignment.Column.Name == "prompt_at" {
			continue
		}
		assignments = append(assignments, assignment)
	}
	// PostgreSQL 单条语句最多 65535 个绑定参数；一次会话的历史轮次可能上万，
	// 必须分批，否则 extended protocol 直接拒绝整批写入。
	const usageTurnBatch = 500
	for start := 0; start < len(deduped); start += usageTurnBatch {
		end := min(start+usageTurnBatch, len(deduped))
		batch := deduped[start:end]
		if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "node_id"}, {Name: "session_id"}, {Name: "turn_id"},
			},
			DoUpdates: assignments,
		}).Create(&batch).Error; err != nil {
			return fmt.Errorf("upsert usage turns: %w", err)
		}
	}
	return nil
}

// SaveUsageSyncState 覆盖式记录节点同步状态，一个节点一行。
func (s *Store) SaveUsageSyncState(ctx context.Context, row UsageSyncState) error {
	row.LastStartedAt = row.LastStartedAt.UTC()
	if row.LastFinishedAt != nil {
		finished := row.LastFinishedAt.UTC()
		row.LastFinishedAt = &finished
	}
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "node_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"last_started_at", "last_finished_at", "last_error",
			"sessions_seen", "sessions_failed", "list_truncated",
		}),
	}).Create(&row).Error; err != nil {
		return fmt.Errorf("save usage sync state %s: %w", row.NodeID, err)
	}
	return nil
}

// ListUsageSyncStates 返回全部节点的同步状态，按 node_id 排序便于稳定展示。
func (s *Store) ListUsageSyncStates(ctx context.Context) ([]UsageSyncState, error) {
	var rows []UsageSyncState
	if err := s.db.WithContext(ctx).Order("node_id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list usage sync states: %w", err)
	}
	return rows, nil
}

// AcquireUsageLease 抢占全局租约。条件更新是原子的，多实例下只有一个能拿到；
// 行不存在时先建一行空租约，之后走正常抢占。
func (s *Store) AcquireUsageLease(ctx context.Context, name, owner string, until time.Time) (bool, error) {
	db := s.db.WithContext(ctx)
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&UsageLease{Name: name}).Error; err != nil {
		return false, fmt.Errorf("ensure usage lease %q: %w", name, err)
	}
	until = until.UTC()
	res := db.Model(&UsageLease{}).
		Where("name = ? AND (lease_until IS NULL OR lease_until < ?)", name, time.Now().UTC()).
		Updates(map[string]any{"owner": owner, "lease_until": &until})
	if res.Error != nil {
		return false, fmt.Errorf("acquire usage lease %q: %w", name, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// RenewUsageLease 只允许当前持有者续租；被别人接手后返回 false。
func (s *Store) RenewUsageLease(ctx context.Context, name, owner string, until time.Time) (bool, error) {
	until = until.UTC()
	res := s.db.WithContext(ctx).Model(&UsageLease{}).
		Where("name = ? AND owner = ?", name, owner).
		Updates(map[string]any{"lease_until": &until})
	if res.Error != nil {
		return false, fmt.Errorf("renew usage lease %q: %w", name, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// ReleaseUsageLease 主动让出租约；owner 不匹配时不做任何事。
func (s *Store) ReleaseUsageLease(ctx context.Context, name, owner string) error {
	res := s.db.WithContext(ctx).Model(&UsageLease{}).
		Where("name = ? AND owner = ?", name, owner).
		Updates(map[string]any{"owner": "", "lease_until": nil})
	if res.Error != nil {
		return fmt.Errorf("release usage lease %q: %w", name, res.Error)
	}
	return nil
}

// GetUsageLease 读取租约当前状态；未建行时 ok 为 false。
func (s *Store) GetUsageLease(ctx context.Context, name string) (UsageLease, bool, error) {
	var rows []UsageLease
	err := s.db.WithContext(ctx).Where("name = ?", name).Limit(1).Find(&rows).Error
	if err != nil {
		return UsageLease{}, false, fmt.Errorf("get usage lease %q: %w", name, err)
	}
	if len(rows) == 0 {
		return UsageLease{}, false, nil
	}
	return rows[0], true, nil
}
