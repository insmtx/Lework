package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// projectMergePrefix 是项目合并映射在通用偏好表里的键前缀。
// 值为目标项目 key，用于把同一项目在不同节点上、不同 projectID 的项目卡合并。
const projectMergePrefix = "project.merge."

// loadProjectMerges 读取部署级与当前账号的项目合并映射。
//
// 部署级映射让控制面本机（local）与登录账号看到同一组合并结果；账号级映射
// 后写入可覆盖同名源 key，不修改其他账号的偏好。
func loadProjectMerges(ctx context.Context, st *store.Store, userID string) (map[string]string, error) {
	out := make(map[string]string)
	load := func(uid string) error {
		prefs, err := st.ListPreferencesFor(ctx, uid)
		if err != nil {
			return err
		}
		for key, value := range prefs {
			if !strings.HasPrefix(key, projectMergePrefix) {
				continue
			}
			source := strings.TrimSpace(strings.TrimPrefix(key, projectMergePrefix))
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

// resolveProjectMerge 沿映射把项目 key 归到最终项目卡。
//
// 配置可能被人工写成链式或成环；成环时退回起始 key，避免请求卡死。
func resolveProjectMerge(merges map[string]string, key string) string {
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
