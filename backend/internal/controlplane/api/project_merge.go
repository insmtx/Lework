package api

import (
	"context"

	"github.com/insmtx/lework/backend/internal/controlplane/projectpref"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// loadProjectMerges 委托共享包读取项目合并映射；保留本函数供 api 内调用与测试。
func loadProjectMerges(ctx context.Context, st *store.Store, userID string) (map[string]string, error) {
	return projectpref.LoadMerges(ctx, st, userID)
}

// resolveProjectMerge 委托共享包解析合并链。
func resolveProjectMerge(merges map[string]string, key string) string {
	return projectpref.ResolveMerge(merges, key)
}
