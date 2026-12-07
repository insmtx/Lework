package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/internal/controlplane/projectkey"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// projectNodeView 是项目在某个节点上的出现情况。
//
// 客户端用它解释项目卡为什么灰：Online 为 false 时，项目元数据来自索引，
// 会话列表不可读；LastSeen 用于排序与提示。
type projectNodeView struct {
	NodeID   string    `json:"node_id"`
	Online   bool      `json:"online"`
	LastSeen time.Time `json:"last_seen"`
	// Canonical 是该节点上的检出路径。同一 git 项目在不同机器上路径可能
	// 不同，客户端新建会话时必须用目标节点自己的路径，不能用顶层的聚合值。
	Canonical string `json:"canonical,omitempty"`
}

// projectView 是浏览器看到的项目聚合视图。
//
// Key 是聚合键，不能直接当 ProjectID 用（无提交仓库的 id 都是 "global"）。
type projectView struct {
	Key           string            `json:"key"`
	ID            string            `json:"id"`
	Canonical     string            `json:"canonical"`
	VCS           string            `json:"vcs,omitempty"`
	PrimaryNodeID string            `json:"primary_node_id,omitempty"`
	Alias         string            `json:"alias,omitempty"`
	Nodes         []projectNodeView `json:"nodes"`
	LastSeen      time.Time         `json:"last_seen"`
	// Activity 是该项目的最近动态，取不到时为 nil；客户端据此决定是否渲染。
	Activity *projectActivity `json:"activity,omitempty"`
}

// projectActivity 是项目最近动态的展示提示，不是事实来源。
//
// SessionCount 是各在线节点上属于该项目的顶层会话数之和；RecentTitle 取最近
// 一条有标题的会话，避免刚创建的空标题会话把已有标题顶掉。
type projectActivity struct {
	SessionCount int        `json:"session_count"`
	RecentTitle  string     `json:"recent_title,omitempty"`
	RecentAt     *time.Time `json:"recent_at,omitempty"`
}

// sessionRecord 是 agent 的 session.list 返回项；只投影聚合动态需要的字段。
type sessionRecord struct {
	ID        string    `json:"id"`
	Directory string    `json:"directory,omitempty"`
	ProjectID string    `json:"projectID,omitempty"`
	Title     string    `json:"title,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

// projectRecord 是 agent 的 project.list 返回项；只投影控制面需要的字段。
type projectRecord struct {
	ID        string      `json:"id"`
	Canonical string      `json:"canonical"`
	VCS       string      `json:"vcs,omitempty"`
	Time      projectTime `json:"time,omitempty"`
}

// projectTime 是 OpenCode 记录的毫秒时间戳。
type projectTime struct {
	Created int64 `json:"created,omitempty"`
	Updated int64 `json:"updated,omitempty"`
	Active  int64 `json:"active,omitempty"`
}

// activity 返回优先用于判断「当前记录」的最近活动时间。
func (p projectRecord) activity() int64 {
	if p.Time.Active != 0 {
		return p.Time.Active
	}
	if p.Time.Updated != 0 {
		return p.Time.Updated
	}
	return p.Time.Created
}

// dedupeNodeProjects 合并同一节点上 canonical 相同的项目记录。
//
// OpenCode 会为同一个目录保留多个 project id（仓库重建、根提交被改写后旧
// 记录仍在），按 id 聚合会让同一目录在同一节点上出现多张项目卡。保留承载
// 会话最多的那条；会话数相同时保留最近活跃的一条，再优先非 global 的真实
// 项目 id，最后按 id 稳定排序。
func dedupeNodeProjects(projects []projectRecord, activity map[string]projectActivity) []projectRecord {
	out := make([]projectRecord, 0, len(projects))
	byCanonical := make(map[string]int, len(projects))
	for _, project := range projects {
		if project.Canonical == "" {
			out = append(out, project)
			continue
		}
		i, ok := byCanonical[project.Canonical]
		if !ok {
			byCanonical[project.Canonical] = len(out)
			out = append(out, project)
			continue
		}
		if projectPreferred(project, out[i], activity) {
			out[i] = project
		}
	}
	return out
}

// projectPreferred 判断 candidate 是否比 current 更应代表该目录。
//
// 会话归属优先：真实会话的 projectID 不随重复记录漂移，承载会话更多的那条才
// 是界面上的项目卡；time_active 会被 worktree 子会话等其他路径刷到重复记录
// 上，只能作为次要判据。
func projectPreferred(candidate, current projectRecord, activity map[string]projectActivity) bool {
	candidateSessions := activity[projectKeyOf(candidate.ID, candidate.Canonical)].SessionCount
	currentSessions := activity[projectKeyOf(current.ID, current.Canonical)].SessionCount
	if candidateSessions != currentSessions {
		return candidateSessions > currentSessions
	}
	if candidate.activity() != current.activity() {
		return candidate.activity() > current.activity()
	}
	if (candidate.ID == "global") != (current.ID == "global") {
		return candidate.ID != "global"
	}
	return candidate.ID > current.ID
}

// projectActivityTimeout 限制会话列表拉取；项目列表本身不能被它拖到默认的
// 30 秒请求超时。
const projectActivityTimeout = 5 * time.Second

// projectActivityTTL 是每个节点动态的缓存时长。手机端每个控制面事件都会触发
// 项目刷新，没有这层缓存会把 session.list 打成高频调用。
const projectActivityTTL = 15 * time.Second

type sessionEntry struct {
	expires  time.Time
	sessions []sessionRecord
}

// sessionCache 按节点缓存最近一次 session.list 的原始会话。
//
// 只缓存原始列表而不是聚合结果：别名表随 live 项目与索引变化，聚合必须在
// 每次请求时用当前别名表重算。失败结果也缓存，避免不支持的旧 agent 被反复重试。
type sessionCache struct {
	ttl     time.Duration
	mu      sync.Mutex
	entries map[string]sessionEntry
	flight  singleflight.Group
}

func newSessionCache(ttl time.Duration) *sessionCache {
	return &sessionCache{ttl: ttl, entries: make(map[string]sessionEntry)}
}

func (c *sessionCache) get(nodeID string, now time.Time) ([]sessionRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[nodeID]
	if !ok || now.After(entry.expires) {
		return nil, false
	}
	return entry.sessions, true
}

func (c *sessionCache) put(nodeID string, sessions []sessionRecord, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.entries[nodeID] = sessionEntry{expires: now.Add(c.ttl), sessions: sessions}
}

// canonicalContains 判断 dir 是否在 root 之内；按 / 分段，避免 /w/repo 匹配
// 到 /w/repository。
func canonicalContains(root, dir string) bool {
	root = strings.TrimRight(root, "/")
	dir = strings.TrimRight(dir, "/")
	if root == "" || dir == "" {
		return false
	}
	return dir == root || strings.HasPrefix(dir, root+"/")
}

// canonicalCard 是一条「目录 → 代表卡 key」的映射，用于 global / 空 projectID
// 按目录最长前缀落卡。
type canonicalCard struct {
	canonical string
	key       string
}

// projectAlias 是「会话 → 项目卡 key」的解析表。
//
// 来源同时包含 live 项目与项目索引：live 覆盖新会话，索引兜底已从 project.list
// 消失、但仍有会话引用的项目。projectID 精确命中优先；global 与空 projectID
// 只能按目录最长前缀匹配。
type projectAlias struct {
	byProjectID    map[string]string
	canonicalCards []canonicalCard
}

// buildProjectAlias 组合 live 项目与索引，得到完整别名表。
//
// liveReps 是 dedupeNodeProjects 的结果，决定同一 canonical 的代表卡；索引行
// 只在 live 未覆盖该 canonical 时兜底，避免已删项目被旧索引永久复活。
func buildProjectAlias(live, liveReps []projectRecord, index []store.ProjectIndex) projectAlias {
	alias := projectAlias{byProjectID: make(map[string]string)}
	canonicalKey := make(map[string]string)

	for _, rep := range liveReps {
		if rep.Canonical == "" {
			continue
		}
		canonicalKey[rep.Canonical] = projectKeyOf(rep.ID, rep.Canonical)
	}
	for _, raw := range live {
		if raw.Canonical == "" {
			alias.byProjectID[raw.ID] = projectKeyOf(raw.ID, raw.Canonical)
			continue
		}
		key, ok := canonicalKey[raw.Canonical]
		if !ok {
			key = projectKeyOf(raw.ID, raw.Canonical)
		}
		alias.byProjectID[raw.ID] = key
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
		if _, exists := alias.byProjectID[row.ProjectID]; exists {
			continue
		}
		if key, ok := canonicalKey[row.Canonical]; ok && row.Canonical != "" {
			alias.byProjectID[row.ProjectID] = key
			continue
		}
		if row.CardKey != "" {
			alias.byProjectID[row.ProjectID] = row.CardKey
		} else {
			alias.byProjectID[row.ProjectID] = row.ProjectKey
		}
	}

	for canonical, key := range canonicalKey {
		if canonical == "" {
			continue
		}
		alias.canonicalCards = append(alias.canonicalCards, canonicalCard{canonical: canonical, key: key})
	}
	sort.Slice(alias.canonicalCards, func(i, j int) bool {
		return len(alias.canonicalCards[i].canonical) > len(alias.canonicalCards[j].canonical)
	})
	return alias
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
		project = projectKeyOf(row.ProjectID, row.Canonical)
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

// keyFor 返回会话所属项目卡的 key；无法解析时返回 false，交给客户端旧逻辑兜底。
func (a projectAlias) keyFor(session sessionRecord) (string, bool) {
	if session.ProjectID != "" && session.ProjectID != "global" {
		key, ok := a.byProjectID[session.ProjectID]
		return key, ok
	}
	directory := strings.TrimRight(session.Directory, "/")
	if directory == "" {
		return "", false
	}
	for _, card := range a.canonicalCards {
		if canonicalContains(card.canonical, directory) {
			return card.key, true
		}
	}
	return "", false
}

// cardKeyByRawKey 把每个原始 projectKey 映射到它所属 canonical 的代表卡 key。
//
// 用于把去重前记录写进索引：别名行也带着代表卡 key，后续 /api/sessions 才能
// 把任意历史 projectID 落回同一张卡。
func cardKeyByRawKey(live, liveReps []projectRecord) map[string]string {
	repKeyByCanonical := make(map[string]string, len(liveReps))
	for _, rep := range liveReps {
		if rep.Canonical == "" {
			continue
		}
		repKeyByCanonical[rep.Canonical] = projectKeyOf(rep.ID, rep.Canonical)
	}
	out := make(map[string]string, len(live))
	for _, raw := range live {
		key := projectKeyOf(raw.ID, raw.Canonical)
		if card, ok := repKeyByCanonical[raw.Canonical]; ok && raw.Canonical != "" {
			out[key] = card
		} else {
			out[key] = key
		}
	}
	return out
}

// sessionProjectKey 返回会话在本次 project.list 结果里对应的聚合键。
//
// 有真实 projectID 时按 ID 匹配；global 与没有 projectID 的引擎（dsh）只能
// 按目录前缀匹配，取最长的 canonical 避免落到父目录项目。
func sessionProjectKey(session sessionRecord, projects []projectRecord) (string, bool) {
	if session.ProjectID != "" && session.ProjectID != "global" {
		for _, project := range projects {
			if project.ID == session.ProjectID {
				return projectkey.Key(project.ID, project.Canonical), true
			}
		}
		return "", false
	}

	best := projectRecord{}
	for _, project := range projects {
		if project.Canonical == "" || !canonicalContains(project.Canonical, session.Directory) {
			continue
		}
		if len(project.Canonical) > len(best.Canonical) {
			best = project
		}
	}
	if best.Canonical == "" {
		return "", false
	}
	return projectkey.Key(best.ID, best.Canonical), true
}

// aggregateRawActivity 按 live 项目的原始 projectID 聚合会话数。
//
// 仅供 dedupeNodeProjects 选代表卡：别名合并会丢掉单个 projectID 的计数，
// 而代表卡规则依赖「谁真正承载会话」。
func aggregateRawActivity(projects []projectRecord, sessions []sessionRecord) map[string]projectActivity {
	out := make(map[string]projectActivity)
	for _, session := range sessions {
		key, ok := sessionProjectKey(session, projects)
		if !ok {
			continue
		}
		activity := out[key]
		activity.SessionCount++
		if session.Title != "" && (activity.RecentAt == nil || session.UpdatedAt.After(*activity.RecentAt)) {
			at := session.UpdatedAt
			activity.RecentTitle = session.Title
			activity.RecentAt = &at
		}
		out[key] = activity
	}
	return out
}

// aggregateProjectActivity 按别名表把会话聚合成按卡片 key 索引的动态。
func aggregateProjectActivity(alias projectAlias, sessions []sessionRecord) map[string]projectActivity {
	out := make(map[string]projectActivity)
	for _, session := range sessions {
		key, ok := alias.keyFor(session)
		if !ok {
			continue
		}
		activity := out[key]
		activity.SessionCount++
		if session.Title != "" && (activity.RecentAt == nil || session.UpdatedAt.After(*activity.RecentAt)) {
			at := session.UpdatedAt
			activity.RecentTitle = session.Title
			activity.RecentAt = &at
		}
		out[key] = activity
	}
	return out
}

// listNodeSessions 返回一个节点最近的会话列表，优先读缓存。
//
// 同一节点的并发请求用 singleflight 合并；失败也写缓存，避免旧 agent 不支持
// session.list 时每个项目刷新都重试。
func (a *API) listNodeSessions(ctx context.Context, nodeID string) []sessionRecord {
	if a.sessionCache == nil {
		return nil
	}
	if cached, ok := a.sessionCache.get(nodeID, time.Now()); ok {
		return cached
	}

	value, _, _ := a.sessionCache.flight.Do(nodeID, func() (any, error) {
		if cached, ok := a.sessionCache.get(nodeID, time.Now()); ok {
			return cached, nil
		}
		sessions := a.fetchNodeSessions(ctx, nodeID)
		a.sessionCache.put(nodeID, sessions, time.Now())
		return sessions, nil
	})
	sessions, _ := value.([]sessionRecord)
	return sessions
}

// fetchNodeSessions 拉取一个节点的会话；失败返回 nil，调用方按「没有会话」降级。
func (a *API) fetchNodeSessions(ctx context.Context, nodeID string) []sessionRecord {
	// 单个客户端断开不应取消共享拉取并把空结果缓存 15 秒。
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), projectActivityTimeout)
	defer cancel()
	raw, err := a.callAgent(callCtx, nodeID, "session.list", sessionListParams{})
	if err != nil || len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var sessions []sessionRecord
	if err := json.Unmarshal(raw, &sessions); err != nil {
		return nil
	}
	return sessions
}

// indexForNode 过滤出某节点的索引行，供别名表兜底。
func indexForNode(rows []store.ProjectIndex, nodeID string) []store.ProjectIndex {
	out := make([]store.ProjectIndex, 0, len(rows))
	for _, row := range rows {
		if row.NodeID == nodeID {
			out = append(out, row)
		}
	}
	return out
}

// representativeIndexRow 找到某节点上某张卡的代表索引行。
//
// 优先 ProjectKey==CardKey 的真实代表行，再按最近、再按 key 最小，保证同一份
// 索引在多次请求里选出的卡身份稳定。
func representativeIndexRow(rows []store.ProjectIndex, nodeID, cardKey string) (store.ProjectIndex, bool) {
	var best store.ProjectIndex
	found := false
	for _, row := range rows {
		if row.NodeID != nodeID {
			continue
		}
		rowCard := row.CardKey
		if rowCard == "" {
			rowCard = row.ProjectKey
		}
		if rowCard != cardKey {
			continue
		}
		if !found || indexRowPreferred(row, best, cardKey) {
			best = row
			found = true
		}
	}
	return best, found
}

func indexRowPreferred(candidate, current store.ProjectIndex, cardKey string) bool {
	candidateRep := candidate.ProjectKey == cardKey
	currentRep := current.ProjectKey == cardKey
	if candidateRep != currentRep {
		return candidateRep
	}
	if !candidate.LastSeen.Equal(current.LastSeen) {
		return candidate.LastSeen.After(current.LastSeen)
	}
	return candidate.ProjectKey < current.ProjectKey
}

type projectListResponse struct {
	Projects []projectView `json:"projects"`
}

type nodeProjectsResponse struct {
	Projects []projectRecord `json:"projects"`
}

type setPrimaryNodeRequest struct {
	NodeID string `json:"node_id"`
}

type createProjectRequest struct {
	Name string `json:"name"`
}

type createProjectResponse struct {
	Canonical string `json:"canonical"`
}

type setPreferenceRequest struct {
	Value string `json:"value"`
}

type preferencesResponse struct {
	Values map[string]string `json:"values"`
}

// projectKeyOf 见 projectkey.Key；保留本函数以免改调用点。
func projectKeyOf(id, canonical string) string {
	return projectkey.Key(id, canonical)
}

// handleCreateProject creates an empty project directory on one node.
//
// The control plane forwards rather than pre-validating the full name: the
// agent owns the filesystem rules. Trimming and rejecting an empty name here
// keeps an obviously bad request from waking a sleeping node.
func (a *API) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	var req createProjectRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if _, ok, err := a.findNode(r.Context(), nodeID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	} else if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}

	raw, err := a.callAgent(r.Context(), nodeID, "project.create", createProjectRequest{Name: name})
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	var result createProjectResponse
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &result); err != nil {
			writeAPIError(w, http.StatusBadGateway, "agent_error", "invalid project create response from agent")
			return
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// handleNodeProjects 透传单个节点的项目列表，供调试与离线诊断使用。
func (a *API) handleNodeProjects(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	if _, ok, err := a.findNode(r.Context(), nodeID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	} else if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}

	raw, err := a.callAgent(r.Context(), nodeID, "project.list", nil)
	if err != nil {
		a.writeAgentError(w, err)
		return
	}
	projects := make([]projectRecord, 0)
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &projects); err != nil {
			writeAPIError(w, http.StatusBadGateway, "agent_error", "invalid project list from agent")
			return
		}
	}
	writeJSON(w, http.StatusOK, nodeProjectsResponse{Projects: projects})
}

// handleListProjects 聚合当前身份可见节点的项目。
//
// 在线节点实时拉取，失败只降级该节点；离线节点与拉取失败的节点用项目
// 索引兜底，保证重启或断网后项目卡仍在。结果写回索引失败不影响响应——
// 读接口不应因为一次缓存写失败而 500。
//
// 节点集合走 listVisibleNodes：项目卡会带出节点 ID、项目路径与在线状态，
// 按设计 §9 只投影「我有权限的节点」。项目索引是全实例共享的派生缓存
// （ProjectIndex 不按账号分区），可见性在读取时施加——既不会把别人的行投影
// 给当前身份，也不会为看不见的节点写缓存。
func (a *API) handleListProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal := a.principal(r)
	nodes, err := a.listVisibleNodes(ctx, principal)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	index, err := a.store.ListProjectIndex(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	prefs, err := a.store.ListProjectPreferencesFor(ctx, principal.UserID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}

	type nodeResult struct {
		node        nodeView
		rawProjects []projectRecord
		projects    []projectRecord
		cardKeys    map[string]string
		activity    map[string]projectActivity
		ok          bool
	}
	results := make([]nodeResult, len(nodes))
	var wg sync.WaitGroup
	for i, view := range nodes {
		results[i].node = view
		if !view.Connected || !supportsMethod(view, "project.list") {
			continue
		}
		wg.Add(1)
		go func(i int, nodeID string) {
			defer wg.Done()
			raw, callErr := a.callAgent(ctx, nodeID, "project.list", nil)
			if callErr != nil {
				return
			}
			var projects []projectRecord
			if len(raw) > 0 && string(raw) != "null" {
				if err := json.Unmarshal(raw, &projects); err != nil {
					return
				}
			}
			sessions := a.listNodeSessions(ctx, nodeID)
			reps := dedupeNodeProjects(projects, aggregateRawActivity(projects, sessions))
			results[i].rawProjects = projects
			results[i].projects = reps
			results[i].cardKeys = cardKeyByRawKey(projects, reps)
			results[i].activity = aggregateProjectActivity(
				buildProjectAlias(projects, reps, indexForNode(index, nodeID)), sessions)
			results[i].ok = true
		}(i, view.ID)
	}
	wg.Wait()

	aggregated := make(map[string]*projectView)
	seenNode := make(map[string]bool)
	online := make(map[string]bool, len(nodes))
	visibleNodes := make(map[string]struct{}, len(nodes))
	for _, view := range nodes {
		online[view.ID] = view.Connected
		visibleNodes[view.ID] = struct{}{}
	}

	now := time.Now()
	indexRows := make([]store.ProjectIndex, 0)
	for _, result := range results {
		if !result.ok {
			continue
		}
		seenNode[result.node.ID] = true
		for _, project := range result.projects {
			key := projectKeyOf(project.ID, project.Canonical)
			addProjectNode(aggregated, key, project, result.node.ID, true, result.node.LastSeen)
		}
		for _, raw := range result.rawProjects {
			key := projectKeyOf(raw.ID, raw.Canonical)
			indexRows = append(indexRows, store.ProjectIndex{
				ProjectKey: key,
				NodeID:     result.node.ID,
				ProjectID:  raw.ID,
				Canonical:  raw.Canonical,
				VCS:        raw.VCS,
				CardKey:    result.cardKeys[key],
				LastSeen:   now,
			})
		}
		for cardKey, activity := range result.activity {
			if view, ok := aggregated[cardKey]; ok {
				addProjectActivity(view, activity)
				continue
			}
			// 项目已从 project.list 消失但仍有会话引用它：用索引补一张在线卡。
			row, ok := representativeIndexRow(index, result.node.ID, cardKey)
			if !ok {
				continue
			}
			addProjectNode(aggregated, cardKey, projectRecord{
				ID:        row.ProjectID,
				Canonical: row.Canonical,
				VCS:       row.VCS,
			}, result.node.ID, true, row.LastSeen)
			if view, ok := aggregated[cardKey]; ok {
				addProjectActivity(view, activity)
			}
		}
	}

	// 索引兜底：只补在线节点本次没成功拉取的情形；在线且成功的节点以
	// 实时结果为准，避免已删除的项目被索引永久复活。索引里属于别人节点的
	// 行在这里直接跳过，否则项目路径与节点 ID 会绕过成员过滤泄漏出去。
	// 同一节点同一目录可能因历史遗留存在多行，ListProjectIndex 已按 last_seen
	// 倒序，保留先出现的一条即可。
	seenLegacyCanonical := make(map[string]bool)
	seenCardKey := make(map[string]bool)
	for _, row := range index {
		if _, ok := visibleNodes[row.NodeID]; !ok {
			continue
		}
		if seenNode[row.NodeID] {
			continue
		}
		if row.CardKey == "" {
			// 改造前的索引行没有代表卡：沿用按 canonical 去重的旧语义。
			if row.Canonical != "" {
				dirKey := row.NodeID + "\x00" + row.Canonical
				if seenLegacyCanonical[dirKey] {
					continue
				}
				seenLegacyCanonical[dirKey] = true
			}
			addProjectNode(aggregated, row.ProjectKey, projectRecord{
				ID:        row.ProjectID,
				Canonical: row.Canonical,
				VCS:       row.VCS,
			}, row.NodeID, online[row.NodeID], row.LastSeen)
			continue
		}
		if row.ProjectKey != row.CardKey {
			continue // 别名行由代表行代表，不能在离线兜底里重复出卡
		}
		dirKey := row.NodeID + "\x00" + row.CardKey
		if seenCardKey[dirKey] {
			continue
		}
		seenCardKey[dirKey] = true
		addProjectNode(aggregated, row.CardKey, projectRecord{
			ID:        row.ProjectID,
			Canonical: row.Canonical,
			VCS:       row.VCS,
		}, row.NodeID, online[row.NodeID], row.LastSeen)
	}

	for _, pref := range prefs {
		if view, ok := aggregated[pref.ProjectKey]; ok {
			view.PrimaryNodeID = pref.PrimaryNodeID
			view.Alias = pref.Alias
		}
	}

	projects := make([]projectView, 0, len(aggregated))
	for _, view := range aggregated {
		projects = append(projects, *view)
	}
	sort.Slice(projects, func(i, j int) bool {
		if !projects[i].LastSeen.Equal(projects[j].LastSeen) {
			return projects[i].LastSeen.After(projects[j].LastSeen)
		}
		return projects[i].Key < projects[j].Key
	})

	// 索引写回失败只影响下次离线时的展示，不阻断本次响应。indexRows 只可能
	// 来自本次实际拉取成功的可见节点，因此这里不会替看不见的节点写缓存。
	_ = a.store.UpsertProjectIndex(ctx, indexRows)

	writeJSON(w, http.StatusOK, projectListResponse{Projects: projects})
}

// addProjectNode 把一个节点上的项目合并进聚合视图。
func addProjectNode(
	aggregated map[string]*projectView,
	key string,
	project projectRecord,
	nodeID string,
	online bool,
	lastSeen time.Time,
) {
	view, ok := aggregated[key]
	if !ok {
		view = &projectView{
			Key:       key,
			ID:        project.ID,
			Canonical: project.Canonical,
			VCS:       project.VCS,
			Nodes:     make([]projectNodeView, 0, 2),
		}
		aggregated[key] = view
	}
	if lastSeen.After(view.LastSeen) {
		view.LastSeen = lastSeen
	}
	for _, existing := range view.Nodes {
		if existing.NodeID == nodeID {
			return
		}
	}
	view.Nodes = append(view.Nodes, projectNodeView{
		NodeID:    nodeID,
		Online:    online,
		LastSeen:  lastSeen,
		Canonical: project.Canonical,
	})
}

// addProjectActivity 把一个节点的动态合并进项目视图：数量相加，标题取更晚的。
func addProjectActivity(view *projectView, activity projectActivity) {
	if view.Activity == nil {
		view.Activity = &projectActivity{}
	}
	view.Activity.SessionCount += activity.SessionCount
	if activity.RecentAt != nil &&
		(view.Activity.RecentAt == nil || activity.RecentAt.After(*view.Activity.RecentAt)) {
		view.Activity.RecentTitle = activity.RecentTitle
		view.Activity.RecentAt = activity.RecentAt
	}
}

// handleSetProjectPrimaryNode 设置项目主节点（写进调用方自己的偏好命名空间）。
//
// 未知项目与未知节点都回 404：前者说明聚合里还没见过这个项目，后者说明
// 客户端拿的是过期节点列表。
//
// 节点授权与存在性共用同一条 404：非成员不能从状态码或文案推断出「这台节点
// 存在，只是不是你的」。项目 key 也只在自己的可见索引里查找——别人节点上的
// 项目对当前身份而言从未存在过。
func (a *API) handleSetProjectPrimaryNode(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	principal := a.principal(r)

	var req setPrimaryNodeRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if req.NodeID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "node_id is required")
		return
	}
	// 先授权再查存在性：非成员在拿到任何节点信息之前就被拒绝。
	if !a.allowNode(w, r, req.NodeID) {
		return
	}
	if _, ok, err := a.findNode(r.Context(), req.NodeID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	} else if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}

	visible, err := authz.VisibleNodeIDs(r.Context(), a.store, principal)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	index, err := a.store.ListProjectIndex(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	known := false
	for _, row := range index {
		if _, ok := visible[row.NodeID]; !ok {
			continue
		}
		if row.CardKey != "" && row.ProjectKey != row.CardKey {
			continue // 别名不是项目卡，不能作为偏好目标
		}
		if row.ProjectKey == key {
			known = true
			break
		}
	}
	if !known {
		writeAPIError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}

	if err := a.store.SetProjectPrimaryNodeFor(r.Context(), principal.UserID, key, req.NodeID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListPreferences 返回当前账号的全部偏好；客户端启动时整包同步。
//
// local / admin_token 没有账号，读的是未加前缀的历史命名空间（与改造前的
// 全局偏好一致）；登录账号只拿到自己的键，不会看到别人的值。
func (a *API) handleListPreferences(w http.ResponseWriter, r *http.Request) {
	values, err := a.store.ListPreferencesFor(r.Context(), a.principal(r).UserID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	writeJSON(w, http.StatusOK, preferencesResponse{Values: values})
}

// handleSetPreference 往调用方自己的命名空间写入一条偏好。值允许为空（表示
// 清空该偏好），因此只校验 key 非空。
func (a *API) handleSetPreference(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "preference key is required")
		return
	}
	var req setPreferenceRequest
	if err := decodeRequest(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if err := a.store.SetPreferenceFor(r.Context(), a.principal(r).UserID, key, req.Value); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// supportsMethod 判断节点是否声明了某个能力；能力列表为空表示旧 agent
// 没上报，按「可能支持」处理，调用失败再降级。
func supportsMethod(view nodeView, method string) bool {
	if len(view.Capabilities) == 0 {
		return true
	}
	return slices.Contains(view.Capabilities, method)
}
