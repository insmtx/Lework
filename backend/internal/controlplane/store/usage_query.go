package store

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// UsageFilter 是轮次明细的过滤条件；From 含、To 不含，时间为 UTC。
//
// NodeIDs 为空表示不限节点；调用方必须先用鉴权结果填好可见节点，
// 不能把「空」当作「全部可见」交给别人猜。
type UsageFilter struct {
	From            time.Time
	To              time.Time
	NodeIDs         []string
	ProjectKey      string
	Engine          string
	ModelProvider   string
	ModelID         string
	IncludeChildren bool
	IncludeCopied   bool
}

// applyUsageFilter 把过滤条件落到查询上，读路径与核对路径共用一份语义。
func applyUsageFilter(query *gorm.DB, filter UsageFilter) *gorm.DB {
	from := filter.From.UTC()
	query = query.Where(
		"started_at < ? AND (completed_at > ? OR started_at >= ?)",
		filter.To.UTC(), from, from,
	)
	if len(filter.NodeIDs) > 0 {
		query = query.Where("node_id IN ?", filter.NodeIDs)
	}
	if filter.ProjectKey != "" {
		query = query.Where("project_key = ?", filter.ProjectKey)
	}
	if filter.Engine != "" {
		query = query.Where("engine = ?", filter.Engine)
	}
	if filter.ModelProvider != "" {
		query = query.Where("model_provider = ?", filter.ModelProvider)
	}
	if filter.ModelID != "" && filter.ModelProvider == "" {
		query = query.Where("model_id = ?", filter.ModelID)
	}
	if !filter.IncludeChildren {
		query = query.Where("parent_id = ''")
	}
	if !filter.IncludeCopied {
		query = query.Where("copied = ?", false)
	}
	return query
}

// ListUsageTurnsRange 返回范围内的轮次，按开始时间升序。
func (s *Store) ListUsageTurnsRange(ctx context.Context, filter UsageFilter) ([]UsageTurn, error) {
	rows := make([]UsageTurn, 0)
	query := applyUsageFilter(s.db.WithContext(ctx).Model(&UsageTurn{}), filter)
	if err := query.Order("started_at ASC, node_id ASC, session_id ASC, turn_id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list usage turns: %w", err)
	}
	return rows, nil
}

// ListUsageTurnsForTree 返回一个会话及其全部后代会话的轮次，按开始时间升序。
//
// 父子关系取自 usage_sessions.parent_id；按节点隔离，避免同名会话串树。
func (s *Store) ListUsageTurnsForTree(ctx context.Context, nodeID, sessionID string) ([]UsageTurn, error) {
	var sessions []UsageSession
	if err := s.db.WithContext(ctx).
		Where("node_id = ?", nodeID).
		Find(&sessions).Error; err != nil {
		return nil, fmt.Errorf("list usage session tree %s/%s: %w", nodeID, sessionID, err)
	}
	children := make(map[string][]string)
	for _, session := range sessions {
		if session.ParentID != "" {
			children[session.ParentID] = append(children[session.ParentID], session.SessionID)
		}
	}
	ids := []string{sessionID}
	visited := map[string]struct{}{sessionID: {}}
	for i := 0; i < len(ids); i++ {
		for _, child := range children[ids[i]] {
			if _, ok := visited[child]; ok {
				continue
			}
			visited[child] = struct{}{}
			ids = append(ids, child)
		}
	}

	rows := make([]UsageTurn, 0)
	if err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id IN ?", nodeID, ids).
		Order("started_at ASC, turn_id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list usage turns tree %s/%s: %w", nodeID, sessionID, err)
	}
	return rows, nil
}

// ListUsageSessionsByNodes 返回节点范围内的会话维度行，最近活动在前。
func (s *Store) ListUsageSessionsByNodes(ctx context.Context, nodeIDs []string) ([]UsageSession, error) {
	rows := make([]UsageSession, 0)
	query := s.db.WithContext(ctx).Model(&UsageSession{})
	if len(nodeIDs) > 0 {
		query = query.Where("node_id IN ?", nodeIDs)
	}
	if err := query.Order("last_seen_at DESC, node_id ASC, session_id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list usage sessions: %w", err)
	}
	return rows, nil
}

// ListUsageTurnsPage 按 (started_at, turn_id) 游标翻一页轮次。
//
// 游标用时间戳加主键而不是 offset：同步会持续插入新轮次，offset 会漂移。
func (s *Store) ListUsageTurnsPage(
	ctx context.Context,
	nodeID, sessionID string,
	afterStarted time.Time,
	afterTurnID string,
	limit int,
) ([]UsageTurn, error) {
	if limit <= 0 {
		limit = 100
	}
	rows := make([]UsageTurn, 0, limit)
	query := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ?", nodeID, sessionID)
	if afterTurnID != "" {
		query = query.Where("(started_at > ? OR (started_at = ? AND turn_id > ?))",
			afterStarted.UTC(), afterStarted.UTC(), afterTurnID)
	}
	if err := query.Order("started_at ASC, turn_id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list usage turns page %s/%s: %w", nodeID, sessionID, err)
	}
	return rows, nil
}

// UsageDataRange 返回全库最早与最新的轮次开始时间；没有数据时两者为 nil。
//
// 用 ORDER BY + LIMIT 1 而不是 MIN/MAX：SQLite 与 PostgreSQL 对聚合出的时间
// 列扫描行为不同，逐行取时间戳最稳。
func (s *Store) UsageDataRange(ctx context.Context) (*time.Time, *time.Time, error) {
	earliest, err := s.usageBoundary(ctx, "started_at ASC")
	if err != nil {
		return nil, nil, err
	}
	latest, err := s.usageBoundary(ctx, "started_at DESC")
	if err != nil {
		return nil, nil, err
	}
	return earliest, latest, nil
}

func (s *Store) usageBoundary(ctx context.Context, order string) (*time.Time, error) {
	rows := make([]UsageTurn, 0, 1)
	if err := s.db.WithContext(ctx).Order(order).Limit(1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("usage data range: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	at := rows[0].StartedAt
	return &at, nil
}
