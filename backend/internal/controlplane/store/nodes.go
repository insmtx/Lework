package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// 本文件集中实现「一台节点从账号里消失」的存储语义。

// ErrNodeNotOwner 表示调用者不是该节点的 owner。
//
// 与 ErrNodeNotFound 分开：接口层需要 403/404 的区分只发生在「调用者确实是
// 成员但不是 owner」这一种情况，其余一律 404，避免把节点存在性泄漏给非成员。
var ErrNodeNotOwner = errors.New("node not owned by user")

// DeleteNodeForOwner 在一个事务里删除节点及其衍生的全部数据。
//
// 不删 devices：推送按「设备主人是否仍是事件节点的成员」过滤，成员行没了
// 自然收不到；删设备会波及账号在其他节点上的推送。
// project_preferences 只清空 primary_node_id、保留 alias 行：别名是用户给
// 项目起的名字，不该因为节点消失而丢失；也不自动改选另一台，那会伪造一次
// 「人工选择」。
func (s *Store) DeleteNodeForOwner(ctx context.Context, nodeID, userID string) error {
	if strings.TrimSpace(nodeID) == "" || strings.TrimSpace(userID) == "" {
		return errors.New("node id and user id are required")
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var roles []string
		if err := tx.Model(&NodeMember{}).
			Where("node_id = ? AND user_id = ?", nodeID, userID).
			Limit(1).Pluck("role", &roles).Error; err != nil {
			return fmt.Errorf("lookup node role: %w", err)
		}
		if len(roles) == 0 {
			// 非成员与节点不存在对外都是 404。
			return ErrNodeNotFound
		}
		if roles[0] != NodeRoleOwner {
			return ErrNodeNotOwner
		}

		// 成员 ID 要在删行之前取出来：目录偏好按账号命名空间存放，
		// 删完成员行就不知道还有谁需要清理。
		members := make([]NodeMember, 0)
		if err := tx.Where("node_id = ?", nodeID).Find(&members).Error; err != nil {
			return fmt.Errorf("list node members: %w", err)
		}

		if err := tx.Where("node_id = ?", nodeID).Delete(&NodeMember{}).Error; err != nil {
			return fmt.Errorf("delete node members: %w", err)
		}
		if err := tx.Where("node_id = ?", nodeID).Delete(&NodeClaim{}).Error; err != nil {
			return fmt.Errorf("delete node claims: %w", err)
		}
		if err := tx.Where("node_id = ?", nodeID).Delete(&ProjectIndex{}).Error; err != nil {
			return fmt.Errorf("delete project index: %w", err)
		}
		if err := tx.Model(&ProjectPreference{}).
			Where("primary_node_id = ?", nodeID).
			Where("project_key LIKE ?", "u/%").
			UpdateColumn("primary_node_id", "").Error; err != nil {
			return fmt.Errorf("clear project primary node: %w", err)
		}
		for _, m := range members {
			if err := tx.Where("key = ?", userPrefix(m.UserID)+"inbox.dir."+nodeID).
				Delete(&Preference{}).Error; err != nil {
				return fmt.Errorf("delete inbox preference: %w", err)
			}
			if err := tx.Where("key = ?", userPrefix(m.UserID)+nodeAliasKeyPrefix+nodeID).
				Delete(&Preference{}).Error; err != nil {
				return fmt.Errorf("delete node alias: %w", err)
			}
			if err := tx.Where("key = ?", userPrefix(m.UserID)+nodeColorKeyPrefix+nodeID).
				Delete(&Preference{}).Error; err != nil {
				return fmt.Errorf("delete node color: %w", err)
			}
		}
		// 历史命名空间（改造前没有账号前缀）的同名偏好也一并清掉：
		// 节点已经不存在，任何残留键都只会在下次同 ID 出现时变成幽灵值。
		if err := tx.Where("key = ?", "inbox.dir."+nodeID).Delete(&Preference{}).Error; err != nil {
			return fmt.Errorf("delete legacy inbox preference: %w", err)
		}
		if err := tx.Where("key = ?", nodeAliasKeyPrefix+nodeID).Delete(&Preference{}).Error; err != nil {
			return fmt.Errorf("delete legacy node alias: %w", err)
		}
		if err := tx.Where("key = ?", nodeColorKeyPrefix+nodeID).Delete(&Preference{}).Error; err != nil {
			return fmt.Errorf("delete legacy node color: %w", err)
		}

		res := tx.Where("id = ?", nodeID).Delete(&Node{})
		if res.Error != nil {
			return fmt.Errorf("delete node: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrNodeNotFound
		}
		return nil
	})
}

// DeleteUnclaimedNode 删除一台没有任何归属行的节点。
//
// 管理员能看到这类历史遗留节点，也必须能清理它们；但一旦节点已有成员行，
// 删除就只允许 owner 走 DeleteNodeForOwner——管理员不能把别人的节点从列表里
// 抹掉。这里对已归属节点返回 ErrNodeNotFound，保持与「不是你的节点」同一个
// 对外结果，不泄漏节点存在性。
func (s *Store) DeleteUnclaimedNode(ctx context.Context, nodeID string) error {
	if strings.TrimSpace(nodeID) == "" {
		return errors.New("node id is required")
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var members int64
		if err := tx.Model(&NodeMember{}).Where("node_id = ?", nodeID).Count(&members).Error; err != nil {
			return fmt.Errorf("count node members: %w", err)
		}
		if members > 0 {
			return ErrNodeNotFound
		}

		if err := tx.Where("node_id = ?", nodeID).Delete(&NodeClaim{}).Error; err != nil {
			return fmt.Errorf("delete node claims: %w", err)
		}
		if err := tx.Where("node_id = ?", nodeID).Delete(&ProjectIndex{}).Error; err != nil {
			return fmt.Errorf("delete project index: %w", err)
		}
		if err := tx.Model(&ProjectPreference{}).
			Where("primary_node_id = ?", nodeID).
			Where("project_key LIKE ?", "u/%").
			UpdateColumn("primary_node_id", "").Error; err != nil {
			return fmt.Errorf("clear project primary node: %w", err)
		}
		// 没有成员行，所以只可能残留历史命名空间（无账号前缀）的偏好。
		for _, key := range []string{"inbox.dir.", nodeAliasKeyPrefix, nodeColorKeyPrefix} {
			if err := tx.Where("key = ?", key+nodeID).Delete(&Preference{}).Error; err != nil {
				return fmt.Errorf("delete legacy preference: %w", err)
			}
		}

		res := tx.Where("id = ?", nodeID).Delete(&Node{})
		if res.Error != nil {
			return fmt.Errorf("delete node: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrNodeNotFound
		}
		return nil
	})
}
