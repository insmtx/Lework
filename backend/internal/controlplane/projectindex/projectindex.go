// Package projectindex 把会话的 project id / 目录解析成项目卡聚合键。
//
// 控制面 API 与用量采集器必须用同一份解析规则，否则同一会话在会话列表和
// 用量页会落到两个项目上。规则来源是实时项目列表（可选）与会话项目索引；
// OpenCode 把所有无提交的 git 仓库都报成 project id "global"，这类会话只能
// 按目录最长前缀归卡。
package projectindex

import (
	"sort"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/projectkey"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// Seed 是调用方已经解析好的高优先级映射。
//
// ByProjectID 来自实时项目列表，CanonicalKeys 是同一 canonical 的代表卡；
// 索引行只在 live 未覆盖时兜底，避免已删项目被旧索引永久复活。
type Seed struct {
	ByProjectID   map[string]string
	CanonicalKeys map[string]string
}

// Resolver 是「会话 → 项目卡 key」的解析表。
type Resolver struct {
	byProjectID    map[string]string
	canonicalCards []canonicalCard
}

type canonicalCard struct {
	canonical string
	key       string
}

// New 组合 seed 与项目索引，得到完整解析表。
func New(seed Seed, index []store.ProjectIndex) *Resolver {
	resolver := &Resolver{byProjectID: make(map[string]string, len(seed.ByProjectID)+len(index))}
	for id, key := range seed.ByProjectID {
		resolver.byProjectID[id] = key
	}
	canonicalKey := make(map[string]string, len(seed.CanonicalKeys))
	for canonical, key := range seed.CanonicalKeys {
		canonicalKey[canonical] = key
	}

	indexCard := make(map[string]indexCardPick)
	for _, row := range index {
		if row.Canonical != "" {
			pickIndexCard(indexCard, row)
		}
	}
	for canonical, pick := range indexCard {
		if _, ok := canonicalKey[canonical]; !ok {
			canonicalKey[canonical] = pick.cardKey
		}
	}

	for _, row := range index {
		if row.ProjectID == "" {
			continue
		}
		if _, exists := resolver.byProjectID[row.ProjectID]; exists {
			continue
		}
		if key, ok := canonicalKey[row.Canonical]; ok && row.Canonical != "" {
			resolver.byProjectID[row.ProjectID] = key
			continue
		}
		if row.CardKey != "" {
			resolver.byProjectID[row.ProjectID] = row.CardKey
		} else {
			resolver.byProjectID[row.ProjectID] = row.ProjectKey
		}
	}

	for canonical, key := range canonicalKey {
		if canonical == "" {
			continue
		}
		resolver.canonicalCards = append(resolver.canonicalCards, canonicalCard{canonical: canonical, key: key})
	}
	sort.Slice(resolver.canonicalCards, func(i, j int) bool {
		return len(resolver.canonicalCards[i].canonical) > len(resolver.canonicalCards[j].canonical)
	})
	return resolver
}

// Key 返回会话所属项目卡的 key；无法解析时返回 false，交给调用方兜底。
func (r *Resolver) Key(projectID, directory string) (string, bool) {
	if r == nil {
		return "", false
	}
	if projectID != "" && projectID != "global" {
		if key, ok := r.byProjectID[projectID]; ok {
			return key, true
		}
		// 其他引擎的 projectID 命名空间与 OpenCode 不同（如 Codex），索引里
		// 查不到时按目录回落，否则它们的会话永远没有 project_key。
	}
	dir := normalizePath(directory)
	if dir == "" {
		return "", false
	}
	for _, card := range r.canonicalCards {
		if CanonicalContains(card.canonical, dir) {
			return card.key, true
		}
	}
	return "", false
}

// indexCardPick 是同一 canonical 在索引里的代表卡候选。
type indexCardPick struct {
	cardKey  string
	hasCard  bool
	lastSeen time.Time
	project  string
}

// pickIndexCard 用确定性规则选代表行：显式 card_key 优先，其次 last_seen 最新，
// 最后 project_key 最小。避免两个接口因 DB 返回顺序不同选出不同代表卡。
func pickIndexCard(picks map[string]indexCardPick, row store.ProjectIndex) {
	cardKey := row.CardKey
	hasCard := cardKey != ""
	if !hasCard {
		cardKey = row.ProjectKey
	}
	project := row.ProjectKey
	if project == "" {
		project = projectkey.Key(row.ProjectID, row.Canonical)
	}
	candidate := indexCardPick{cardKey: cardKey, hasCard: hasCard, lastSeen: row.LastSeen, project: project}

	current, ok := picks[row.Canonical]
	if !ok || betterIndexCard(candidate, current) {
		picks[row.Canonical] = candidate
	}
}

func betterIndexCard(candidate, current indexCardPick) bool {
	if candidate.hasCard != current.hasCard {
		return candidate.hasCard
	}
	if !candidate.lastSeen.Equal(current.lastSeen) {
		return candidate.lastSeen.After(current.lastSeen)
	}
	return candidate.project < current.project
}

// isWindowsPath 只按路径形态判断平台：控制面可能跑在 Linux，但项目的
// canonical 来自 Windows 节点，不能依赖控制面自己的 runtime.GOOS。
func isWindowsPath(value string) bool {
	if strings.HasPrefix(value, `\\`) {
		return true
	}
	return len(value) >= 3 && isASCIILetter(value[0]) && value[1] == ':' &&
		(value[2] == '\\' || value[2] == '/')
}

func isASCIILetter(char byte) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

// normalizePath 按路径所属平台统一分隔符、末尾分隔符与大小写。
func normalizePath(value string) string {
	if isWindowsPath(value) {
		value = strings.ToLower(strings.ReplaceAll(value, `\`, "/"))
	}
	for len(value) > 1 && strings.HasSuffix(value, "/") {
		value = value[:len(value)-1]
	}
	return value
}

// CanonicalContains 判断 dir 是否在 root 之内；按路径所属平台的分隔符分段，
// 避免 /w/repo 匹配到 /w/repository，Windows 路径按大小写不敏感比较。
func CanonicalContains(root, dir string) bool {
	root = normalizePath(root)
	dir = normalizePath(dir)
	if root == "" || dir == "" {
		return false
	}
	if root == "/" {
		return strings.HasPrefix(dir, "/")
	}
	return dir == root || strings.HasPrefix(dir, root+"/")
}
