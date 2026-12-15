package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync/atomic"
	"time"
)

// 排队消息的状态。pending 等待上一轮结束，sending 正在下发，sent 已提交，
// paused 因为上一轮失败/中断而暂停等待用户决定，failed 下发失败。
const (
	QueuedPromptPending  = "pending"
	QueuedPromptSending  = "sending"
	QueuedPromptSent     = "sent"
	QueuedPromptPaused   = "paused"
	QueuedPromptFailed   = "failed"
	QueuedPromptCanceled = "canceled"
)

// QueuedPromptSkill 是排队消息里保留的技能引用；字段形状与 OpenCode V2 一致。
type QueuedPromptSkill struct {
	ID string `json:"id"`
}

// SessionQueuedPrompt 是会话执行中排队的一条消息。
//
// 附件在入队前已经上传，队列只保存最终文本、命令名与技能引用；Status 与
// IdempotencyKey 一起保证多实例派发时每条消息最多提交一次。
type SessionQueuedPrompt struct {
	ID             string `gorm:"primaryKey"`
	NodeID         string `gorm:"index:idx_session_queue_session,priority:1;index:idx_session_queue_order,priority:1"`
	SessionID      string `gorm:"index:idx_session_queue_session,priority:2;index:idx_session_queue_order,priority:2"`
	Directory      string
	Text           string
	CommandName    string
	Skills         []QueuedPromptSkill `gorm:"serializer:json"`
	IdempotencyKey string              `gorm:"uniqueIndex"`
	Status         string              `gorm:"index:idx_session_queue_status"`
	// Armed 表示该会话的上一轮已确认成功，队首可以自动派发；事件与对账
	// 都只给队首 armed，发送后后续消息必须重新等待下一轮成功。
	Armed     bool
	Error     string
	CreatedAt time.Time `gorm:"index:idx_session_queue_order,priority:3"`
	UpdatedAt time.Time
	SentAt    *time.Time
}

var queuedPromptSeq int64

// newQueuedPromptID 生成按进程内单调递增、跨实例仍大致按时间排序的 ID。
//
// 排序依赖 created_at + id：同一纳秒连续入队时单靠时间会并列，用原子序号
// 兜底保证同一实例内的先后顺序稳定。
func newQueuedPromptID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate queued prompt id: %w", err)
	}
	n := time.Now().UnixNano()
	for {
		prev := atomic.LoadInt64(&queuedPromptSeq)
		if n <= prev {
			n = prev + 1
		}
		if atomic.CompareAndSwapInt64(&queuedPromptSeq, prev, n) {
			break
		}
	}
	return fmt.Sprintf("sq_%020d%s", n, hex.EncodeToString(buf[:])), nil
}

// EnqueueSessionPrompt 写入一条待发排队消息；ID 与幂等键为空时自动生成。
func (s *Store) EnqueueSessionPrompt(ctx context.Context, item SessionQueuedPrompt) (SessionQueuedPrompt, error) {
	if item.ID == "" {
		id, err := newQueuedPromptID()
		if err != nil {
			return SessionQueuedPrompt{}, err
		}
		item.ID = id
	}
	if item.IdempotencyKey == "" {
		item.IdempotencyKey = "session-queue/" + item.ID
	}
	now := time.Now().UTC()
	item.Status = QueuedPromptPending
	item.Armed = false
	item.Error = ""
	item.CreatedAt = now
	item.UpdatedAt = now
	item.SentAt = nil
	if err := s.db.WithContext(ctx).Create(&item).Error; err != nil {
		return SessionQueuedPrompt{}, fmt.Errorf("enqueue session prompt %q: %w", item.ID, err)
	}
	return item, nil
}

// ListActiveSessionPrompts 返回会话尚未结束的排队项，按入队顺序排列。
func (s *Store) ListActiveSessionPrompts(ctx context.Context, nodeID, sessionID string) ([]SessionQueuedPrompt, error) {
	rows := make([]SessionQueuedPrompt, 0)
	err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ? AND status IN ?",
			nodeID, sessionID,
			[]string{QueuedPromptPending, QueuedPromptSending, QueuedPromptPaused, QueuedPromptFailed}).
		Order("created_at ASC, id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list active session prompts for %q/%q: %w", nodeID, sessionID, err)
	}
	return rows, nil
}

// HeadSessionPrompt 返回会话队列里最靠前的未结束项。
//
// 失败的队首也会返回：它阻止后面的 pending 越过它自动发送，必须由用户
// 手动发送或取消。
func (s *Store) HeadSessionPrompt(ctx context.Context, nodeID, sessionID string) (SessionQueuedPrompt, bool, error) {
	var rows []SessionQueuedPrompt
	err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ? AND status IN ?",
			nodeID, sessionID,
			[]string{QueuedPromptPending, QueuedPromptSending, QueuedPromptPaused, QueuedPromptFailed}).
		Order("created_at ASC, id ASC").
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return SessionQueuedPrompt{}, false, fmt.Errorf("head session prompt for %q/%q: %w", nodeID, sessionID, err)
	}
	if len(rows) == 0 {
		return SessionQueuedPrompt{}, false, nil
	}
	return rows[0], true, nil
}

// GetSessionPrompt 按会话与 ID 读取一条排队项。
func (s *Store) GetSessionPrompt(ctx context.Context, nodeID, sessionID, id string) (SessionQueuedPrompt, bool, error) {
	var rows []SessionQueuedPrompt
	err := s.db.WithContext(ctx).
		Where("node_id = ? AND session_id = ? AND id = ?", nodeID, sessionID, id).
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return SessionQueuedPrompt{}, false, fmt.Errorf("get session prompt %q: %w", id, err)
	}
	if len(rows) == 0 {
		return SessionQueuedPrompt{}, false, nil
	}
	return rows[0], true, nil
}

// ListPendingSessionKeys 返回仍有 pending 消息的会话，供对账扫描使用。
func (s *Store) ListPendingSessionKeys(ctx context.Context) ([]SessionQueueKey, error) {
	rows := make([]SessionQueueKey, 0)
	err := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Select("DISTINCT node_id, session_id").
		Where("status = ?", QueuedPromptPending).
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list pending session queue keys: %w", err)
	}
	return rows, nil
}

// SessionQueueKey 标识一个有等待派发消息的会话。
type SessionQueueKey struct {
	NodeID    string
	SessionID string
}

// ArmSessionPrompt 把等待中的排队项置为已确认成功。
//
// 条件更新保证同一行只被置位一次；多实例同时收到成功事件时只有一个返回
// true，但两边都会继续尝试抢占 sending，由 MarkSessionPromptSending 兜底。
func (s *Store) ArmSessionPrompt(ctx context.Context, id string) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("id = ? AND status = ? AND armed = ?", id, QueuedPromptPending, false).
		Updates(map[string]any{
			"armed":      true,
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return false, fmt.Errorf("arm session prompt %q: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// MarkSessionPromptSending 用条件更新抢占一条排队项，避免多实例重复发送。
func (s *Store) MarkSessionPromptSending(ctx context.Context, id, fromStatus string, now time.Time) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("id = ? AND status = ?", id, fromStatus).
		Updates(map[string]any{
			"status":     QueuedPromptSending,
			"armed":      false,
			"error":      "",
			"updated_at": now.UTC(),
		})
	if res.Error != nil {
		return false, fmt.Errorf("claim session prompt %q: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// MarkSessionPromptSent 把正在下发的排队项标为已发送。
func (s *Store) MarkSessionPromptSent(ctx context.Context, id string, now time.Time) (bool, error) {
	now = now.UTC()
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("id = ? AND status = ?", id, QueuedPromptSending).
		Updates(map[string]any{
			"status":     QueuedPromptSent,
			"armed":      false,
			"error":      "",
			"sent_at":    &now,
			"updated_at": now,
		})
	if res.Error != nil {
		return false, fmt.Errorf("mark session prompt %q sent: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// MarkSessionPromptFailed 把指定状态的排队项标为失败并记录原因。
func (s *Store) MarkSessionPromptFailed(ctx context.Context, id, fromStatus, message string) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("id = ? AND status = ?", id, fromStatus).
		Updates(map[string]any{
			"status":     QueuedPromptFailed,
			"armed":      false,
			"error":      message,
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return false, fmt.Errorf("mark session prompt %q failed: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// PauseSessionPrompts 把会话下所有等待中的消息改为暂停，并记录原因。
func (s *Store) PauseSessionPrompts(ctx context.Context, nodeID, sessionID, message string) (int64, error) {
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("node_id = ? AND session_id = ? AND status = ?", nodeID, sessionID, QueuedPromptPending).
		Updates(map[string]any{
			"status":     QueuedPromptPaused,
			"armed":      false,
			"error":      message,
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return 0, fmt.Errorf("pause session prompts for %q/%q: %w", nodeID, sessionID, res.Error)
	}
	return res.RowsAffected, nil
}

// ResumePausedSessionPrompts 在用户手动发送了暂停队首后，把后续暂停项
// 恢复为等待状态，让它们在下一轮成功后按顺序继续自动派发。
func (s *Store) ResumePausedSessionPrompts(ctx context.Context, nodeID, sessionID string) (int64, error) {
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("node_id = ? AND session_id = ? AND status = ?", nodeID, sessionID, QueuedPromptPaused).
		Updates(map[string]any{
			"status":     QueuedPromptPending,
			"armed":      false,
			"error":      "",
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return 0, fmt.Errorf("resume session prompts for %q/%q: %w", nodeID, sessionID, res.Error)
	}
	return res.RowsAffected, nil
}

// CancelSessionPrompt 取消一条尚未下发的排队项，返回是否命中。
func (s *Store) CancelSessionPrompt(ctx context.Context, nodeID, sessionID, id string) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("id = ? AND node_id = ? AND session_id = ? AND status IN ?",
			id, nodeID, sessionID,
			[]string{QueuedPromptPending, QueuedPromptPaused, QueuedPromptFailed}).
		Updates(map[string]any{
			"status":     QueuedPromptCanceled,
			"armed":      false,
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return false, fmt.Errorf("cancel session prompt %q: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// FailStaleSessionPrompts 把超时仍停在 sending 的项判为失败。
//
// 控制面在下发过程中崩溃时，行会停在 sending；不清理会永久堵住该会话队列。
// 判定为失败而不是重新入队，避免对没有幂等键的命令造成重复提交。
func (s *Store) FailStaleSessionPrompts(ctx context.Context, before time.Time, message string) ([]SessionQueuedPrompt, error) {
	rows := make([]SessionQueuedPrompt, 0)
	if err := s.db.WithContext(ctx).
		Where("status = ? AND updated_at < ?", QueuedPromptSending, before.UTC()).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("find stale session prompts: %w", err)
	}
	if len(rows) == 0 {
		return rows, nil
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
		rows[i].Status = QueuedPromptFailed
		rows[i].Error = message
	}
	if err := s.db.WithContext(ctx).
		Model(&SessionQueuedPrompt{}).
		Where("status = ? AND id IN ?", QueuedPromptSending, ids).
		Updates(map[string]any{
			"status":     QueuedPromptFailed,
			"armed":      false,
			"error":      message,
			"updated_at": time.Now().UTC(),
		}).Error; err != nil {
		return nil, fmt.Errorf("fail stale session prompts: %w", err)
	}
	return rows, nil
}
