// Package projectpref 统一项目合并映射与归档偏好的读取规则。
//
// 项目卡的合并结果同时影响 API 展示、ctl 查询与调度器判定；多处各读一遍
// 偏好容易漂移，因此集中在这里。
package projectpref

import (
	"context"
	"fmt"
	"strings"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// MergePrefix 是项目合并映射在通用偏好表里的键前缀；
// 值为目标项目 key，用于把同一项目在不同节点上的项目卡合并。
const MergePrefix = "project.merge."

// LoadMerges 读取部署级与当前账号的项目合并映射。
//
// 部署级映射让控制面本机（local）与登录账号看到同一组合并结果；账号级映射
// 后写入可覆盖同名源 key，不修改其他账号的偏好。
func LoadMerges(ctx context.Context, st *store.Store, userID string) (map[string]string, error) {
	out := make(map[string]string)
	load := func(uid string) error {
		prefs, err := st.ListPreferencesFor(ctx, uid)
		if err != nil {
			return err
		}
		for key, value := range prefs {
			if !strings.HasPrefix(key, MergePrefix) {
				continue
			}
			source := strings.TrimSpace(strings.TrimPrefix(key, MergePrefix))
			target := strings.TrimSpace(value)
			if source == "" || target == "" || source == target {
				continue
			}
			out[source] = target
		}
		return nil
	}
	if err := load(""); err != nil {
		return nil, fmt.Errorf("load deployment project merges: %w", err)
	}
	if userID != "" {
		if err := load(userID); err != nil {
			return nil, fmt.Errorf("load user project merges: %w", err)
		}
	}
	return out, nil
}

// ResolveMerge 沿映射把项目 key 归到最终项目卡。
//
// 配置可能被人工写成链式或成环；成环时退回起始 key，避免请求卡死。
func ResolveMerge(merges map[string]string, key string) string {
	if len(merges) == 0 {
		return key
	}
	start := key
	seen := make(map[string]bool, 4)
	for {
		if seen[key] {
			return start
		}
		seen[key] = true
		next, ok := merges[key]
		if !ok || next == "" {
			return key
		}
		key = next
	}
}

// ArchivedSet 把已归档的项目偏好归到合并后的项目卡 key。
func ArchivedSet(prefs []store.ProjectPreference, merges map[string]string) map[string]bool {
	out := make(map[string]bool)
	for _, pref := range prefs {
		if !pref.Archived {
			continue
		}
		out[ResolveMerge(merges, pref.ProjectKey)] = true
	}
	return out
}

// IsArchived 判断项目 key（原始或合并后）是否落在已归档项目卡上。
func IsArchived(archived map[string]bool, merges map[string]string, key string) bool {
	if len(archived) == 0 {
		return false
	}
	return archived[ResolveMerge(merges, key)]
}

// Archived 加载账号的合并映射与项目偏好后判断 key 是否已归档。
func Archived(ctx context.Context, st *store.Store, userID, key string) (bool, error) {
	merges, err := LoadMerges(ctx, st, userID)
	if err != nil {
		return false, fmt.Errorf("load project merges: %w", err)
	}
	prefs, err := st.ListProjectPreferencesFor(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("list project preferences: %w", err)
	}
	return IsArchived(ArchivedSet(prefs, merges), merges, key), nil
}
