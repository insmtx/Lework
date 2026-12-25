package authz

import (
	"context"
	"errors"
	"fmt"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// KindNode 表示请求来自节点自身：凭证由 agent 持有，只能操作该节点与 owner
// 名下的调度。它不同于任何账号身份，浏览器面永远不接受节点凭证。
const KindNode = "node"

// ErrNodeUnclaimed 表示节点凭证有效，但节点还没有 owner 行。
//
// 单独成哨兵错误是因为接口层要回具体的 node_unclaimed：它与「凭证无效」同为
// 401，但排查方向相反——前者需要认领节点，后者需要重新配对。
var ErrNodeUnclaimed = errors.New("node has no owner")

// CtlOp 是 ctl API 的细粒度作用域。
type CtlOp string

const (
	CtlNodeRead      CtlOp = "node.read"
	CtlProjectRead   CtlOp = "project.read"
	CtlProjectWrite  CtlOp = "project.write"
	CtlTaskRead      CtlOp = "task.read"
	CtlScheduleRead  CtlOp = "schedule.read"
	CtlScheduleWrite CtlOp = "schedule.write"
	CtlScheduleRun   CtlOp = "schedule.run"
	CtlNodeWrite     CtlOp = "node.write"
	CtlDeviceWrite   CtlOp = "device.write"
	CtlAdmin         CtlOp = "admin"
)

// ResolveNodeCredential 把节点凭证解析成 KindNode 主体，UserID 为节点 owner。
//
// 与 Resolver.Resolve 严格分离：节点凭证只能从这里进来，浏览器会话解析永远
// 不查 credential_hash，因此泄露的节点凭证拿不到任何浏览器权限。未知凭证按
// 未认证返回 (zero, false, nil)；凭证有效但未认领返回 ErrNodeUnclaimed，让
// 接口层能区分两种情况。
func ResolveNodeCredential(ctx context.Context, st *store.Store, raw string) (Principal, bool, error) {
	if st == nil {
		return Principal{}, false, errors.New("解析节点凭证: 未配置存储")
	}
	if raw == "" {
		return Principal{}, false, nil
	}

	node, ok, err := st.LookupNodeByCredential(ctx, authn.HashToken(raw))
	if err != nil {
		return Principal{}, false, fmt.Errorf("解析节点凭证: %w", err)
	}
	if !ok {
		return Principal{}, false, nil
	}

	owner, has, err := st.NodeOwner(ctx, node.ID)
	if err != nil {
		return Principal{}, false, fmt.Errorf("解析节点所有者: %w", err)
	}
	if !has {
		return Principal{}, false, ErrNodeUnclaimed
	}

	return Principal{Kind: KindNode, NodeID: node.ID, UserID: owner}, true, nil
}

// CtlAllowed 回答节点主体能不能执行 op，default deny。
//
// 只有带 NodeID 的节点主体拿到节点/项目/任务只读与调度作用域；节点写入、设备写入与
// 管理员操作属于浏览器面，节点凭证永远不参与。未知 Kind 与新增 op 一律拒绝，
// 新增作用域必须显式接进来。
func CtlAllowed(p Principal, op CtlOp) bool {
	if p.Kind != KindNode || p.NodeID == "" {
		return false
	}
	switch op {
	case CtlNodeRead, CtlProjectRead, CtlProjectWrite, CtlTaskRead, CtlScheduleRead, CtlScheduleWrite, CtlScheduleRun:
		return true
	default:
		return false
	}
}
