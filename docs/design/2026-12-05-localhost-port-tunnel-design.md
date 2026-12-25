# 桌面端 localhost 端口透明隧道设计

> 日期：2026-12-05 ｜ 状态：已实现（已合入 main） ｜ 范围：桌面端（PC 优先）、控制面隧道端点、节点 agent
>
> 相关文档：`docs/design/2026-12-04-desktop-embedded-backend-design.md`、
> `docs/architecture/agent-runtime.md`、`docs/operations/control-plane.md`

## 1. 意图

助手回复和终端里经常出现 `http://localhost:5173` 这类链接。页面跑在节点机器上，
用户却在另一台 PC 的桌面客户端里看会话，点开链接只会访问到**客户端自己的**
localhost，因此打不开。

目标：在桌面客户端里点这种链接，浏览器地址栏仍是 `http://localhost:5173`，
页面、HMR WebSocket、Cookie、重定向全部按原样工作；dev server 不知道自己经过
了一条隧道。

不做链接改写，不做预览域名：用户明确要求「不替换链接，直接隧道代理」。

## 2. 目标 / 非目标

目标：

1. 桌面客户端点击会话正文里的回环链接时，自动建立到该节点的隧道并在系统浏览器
   打开原 URL。
2. 支持 HTTP 流式响应、SSE、WebSocket（HMR）、大文件下载与常规重定向。
3. 同一节点的多个端口、同一端口的多个并发连接互不干扰。
4. 链路复用现有「节点主动出站 WSS」模型，节点不需要开放入站端口。

非目标（本次不做）：

- 手机 App 的内置预览（后续在 App 内用 WebView + TCP 监听复用同一控制面端点）；
- 网页控制台的链接预览（纯浏览器不能监听 TCP，保持现状）；
- HTTPS 自签证书的 dev server（浏览器拦截，见 §12）；
- 端口转发给局域网其它设备、端口到端口的静态映射；
- 终端外的任意协议（数据库客户端等）；
- 内置本地后端模式（`2026-12-04-desktop-embedded-backend-design.md` 尚未实现）：
  那种模式下桌面和节点是同一台机器，浏览器直接访问 localhost 即可，不需要隧道；
- 未上报 `tunnel.*` 能力的旧 agent。

反目标：

- 改写消息里的链接文本或跳转地址；
- 为预览新增入站监听、要求 SSH、或在控制面复制会话状态；
- 把 lework 的登录 Cookie 或任何鉴权头转发给 dev server。

## 3. 约束

- 节点无入站端口：agent 只主动出站 WSS，控制面不能直连节点。
- `internal/**` 不处理进程生命周期；新代码不 `panic`。
- agent 的 runner **串行**处理控制面请求（`runner.Run` 的 select 直接调用
  `dispatch`），任何长轮询都会阻塞整台节点的其它请求。
- 协议帧是 JSON 文本，上限 8 MiB（`protocol.MaxFrameBytes`），二进制必须 base64。
- 控制面可能多实例：同一个节点的 agent 连在实例 A，而桌面客户端的 WS 可能落在
  实例 B。跨实例唯一通道是 NATS（请求/应答 + 事件）。
- 桌面客户端已有：本地渲染源 `127.0.0.1:47830` 反代 `/api`；主进程
  `local-origin.ts` 已经做过 HTTP/WS 转发；`lework` 登录 Cookie 存在该源的
  Electron session 里。

## 4. 方案选择

候选（前三个在讨论中已排除）：

| 方案 | 做法 | 结论 |
|---|---|---|
| A. 通配预览域名 | `<port>-<node>.preview.example.com` 反代 | 需要通配 DNS 与证书，用户部署条件不允许；排除 |
| B. 路径前缀反代 | `/preview/<node>/<port>/...` | dev server 的根路径资源、`/api`、HMR 会串到控制面；排除 |
| C. 链接改写 | 把链接换成控制面 URL | 用户明确不接受；排除 |
| D. 端侧同端口监听 + 原始字节隧道（选定） | 客户端本机监听原端口，字节经控制面转到节点 `127.0.0.1:<port>` | 链接、Cookie、HMR 全部原样；代价是桌面客户端要做本地转发 |

选定 D。它把复杂度放在客户端和 agent，不动 dev server 看到的任何东西。

## 5. 总体形态

```text
系统浏览器
  │  http://localhost:5173
  ▼
桌面主进程：127.0.0.1:5173（每个浏览器 TCP 连接一条隧道）
  │  WebSocket 二进制（原始字节）
  ▼
控制面 GET /api/nodes/{id}/tunnel/{port}/ws
  │  cp.node.<id>.request（请求/应答，可靠）         ▲
  │  tunnel.write（base64 分块）                    │ tunnel.data 事件经 Core NATS
  ▼                                                │
节点 agent（WSS）── 127.0.0.1:5173 ── dev server ──┘
```

- 浏览器到桌面主进程是真正的 TCP；主进程每条 TCP 连接开一条 WS 隧道。
- 控制面到 agent：写方向复用现有跨实例请求路由；读方向复用现有事件发布
  （agent → WSS 帧 → 网关 → NATS），两者都不新增对节点的连接。
- agent 只拨 `127.0.0.1` / `::1`，端口限定 1–65535。

## 6. 隧道协议

### 6.1 控制面 → agent（请求）

沿用 `a.callAgent`，不新增 subject 族：

| 方法 | 参数 | 返回 | 语义 |
|---|---|---|---|
| `tunnel.open` | `{"tunnel_id":"<hex>","port":5173}` | `{"opened":true}` | 连接回环端口；失败返回错误，不建隧道 |
| `tunnel.write` | `{"tunnel_id":"...","data":"<base64>"}` | `null` | 写入一个分块（解码后 ≤ 32 KiB），等 agent 写完后应答 |
| `tunnel.close` | `{"tunnel_id":"..."}` | `null` | 关闭 TCP 连接，幂等 |

- `tunnel_id` 由控制面用 16 字节随机数生成；agent 以它为键管理连接。
- `tunnel.write` 逐块等待应答，保证写方向有序且有背压；单次写超时 10s。
- 拆除时先 `tunnel.close` 再关 WS；agent 侧连接被关闭后，后续写返回错误。
- `tunnel.open` / `tunnel.write` / `tunnel.close` 必须加入
  `runner.Capabilities()`，控制面在升级前按 `nodeWithCapabilities` 门禁：
  上报了能力但缺 `tunnel.open` 的 agent 返回 409 `capability_unavailable`
  （「agent 版本过旧」）；未上报能力（老 agent）沿用现有约定放行，由
  `method_not_found` 在 open 时暴露。WS 已升级后才失败的 `tunnel.open`
  发一条文本错误帧，桌面端弹窗提示，不把内部错误透给页面。

### 6.2 agent → 控制面（事件）

新增两个事件类型，走 Core NATS（不落 JetStream）：

| 事件 | `data` | 说明 |
|---|---|---|
| `tunnel.data` | `{"tunnel_id":"...","seq":1,"data":"<base64>"}` | 每块 ≤ 32 KiB |
| `tunnel.close` | `{"tunnel_id":"..."}` | 对端关闭或 agent 侧出错 |

- `seq` 从 1 开始单调递增，控制面用它检测丢块（Core NATS 的订阅端缓冲满时会
  丢事件）。发现缺口即关闭 WS 并 `tunnel.close`，绝不把残缺字节交给浏览器。
- subject：`cp.tunnel.<node_id>.<tunnel_id>`，与 `cp.pty.<node>.<pty>` 同族，
  由 `event.Publisher` 按事件类型单独路由，不进入 `cp.events.node.>`，避免把
  预览流量广播给所有实例和 `/api/events` 订阅者。

### 6.3 为什么不选其它传输

- **长轮询 `tunnel.read`**：agent 串行处理请求，一次阻塞读会卡住整台节点的
  会话、文件和终端请求。
- **JetStream 传字节**：可靠但每块都落盘、还要为每条隧道建 consumer；
  预览是易失数据，不值得。
- **agent 为每条隧道再开一条出站 WSS**：要多做实例配对和多实例寻址，
  收益只是去掉 base64，复杂度不划算。

## 7. 控制面端点

`GET /api/nodes/{id}/tunnel/{port}/ws`，用 `a.nodeRoute` 注册：

- 中间件完成登录鉴权与节点成员校验；`requireNode` 再区分节点不存在（404）与
  离线（409）。
- `port` 必须是 1–65535 的十进制整数，否则 400。
- WebSocket 升级：`CheckOrigin: sameOriginOrEmpty`；桌面主进程不带 Origin，
  与 `/api/pty/.../ws` 行为一致。
- 升级成功后：
  1. 订阅 `cp.tunnel.<node>.<tunnel>`（Core NATS，缓冲 1024，与 PTY 同款）；
  2. 调 `tunnel.open`；失败则发一条文本错误帧并关闭；
  3. 一个 goroutine 读 WS 二进制帧 → `tunnel.write`；
  4. 一个 goroutine 读事件 → 校验 `seq` → 写 WS 二进制帧；
  5. 任一侧结束：关 WS、`tunnel.close`、取消订阅、释放缓冲。
- 同时订阅本地 Hub 的 `node.offline`，节点掉线立即关闭隧道，避免浏览器挂在
  一个永远不会有数据的连接上。
- 单节点并发隧道上限 16 是**每控制面实例**的滥用保护，不是集群级配额：
  多实例时有效上限是 `16 × 实例数`。真正的集群级计数需要跨实例状态与崩溃
  清理，预览不值得。超出时 503。

新增文件参考 `backend/internal/controlplane/api/pty.go` 与 `pty_test.go` 的骨架
（`browserSocket` 的写锁、`subscribe*` 的缓冲/取消语义都照抄）。

## 8. agent 侧

新增 `backend/internal/agentd/handler/tunnel.go`（或同包内拆出 `tunnelManager`）：

- `open`：`net.DialTimeout("tcp", "127.0.0.1:<port>", 5s)`；`127.0.0.1` 失败
  再试 `[::1]`；仍失败则返回「端口未监听」。
- 读循环：`Read` 最多 32 KiB → base64 → `protocol.Event{Type:"tunnel.data",
  Data:{tunnel_id,seq,data}}` 推给 handler 的事件 channel。
- `write`：设置 10s 写超时，`io.WriteString` 全量写完才返回；对端关闭视为结束。
- `close`：关闭连接并移除；读循环退出后尽力发一次 `tunnel.close`。
- 连接断开（runner 结束）时 `h.CloseTunnels()` 关闭全部隧道，与
  `ClosePTYs()` 同一挂载点。

事件 channel：现有 `Handler.PTYEvents()` 与 `forwardPTYEvents` 是通用的
`protocol.Event` 通道。把通道改名为 `StreamEvents()` 并让 PTY 与隧道共用，
runner 只保留一个转发 goroutine；若不想改名，则复制一个
`TunnelEvents()` + `forwardTunnelEvents`。二选一留给实现，不改对外协议。

## 9. 桌面端

### 9.1 入口

`MarkdownRenderer` 增加可选 `localPreview?: (url: string) => void`：

- 链接主机是 `localhost` / `127.0.0.1` / `[::1]` 且带端口时，点击改为调用
  `localPreview`，`preventDefault`；
- 未传 `localPreview` 时行为完全不变（网页控制台、移动端）。

`conversation.tsx` 用 `nodeID` 组出处理函数：

```ts
localPreview: window.leworkDesktop?.previewLocalURL
  ? (url) => void window.leworkDesktop.previewLocalURL(nodeID, url)
  : undefined
```

终端面板给 xterm 加 `@xterm/addon-web-links`，自定义 handler 用同一个
`previewLocalURL`；非回环链接继续走 `openExternal`。

### 9.2 主进程

新增 `apps/desktop/src/main/preview-tunnel.ts`：

1. IPC `lework-desktop:preview-local-url`，入参 `{nodeID, url}`。校验 URL：
   `http:`、回环主机、显式端口；其它一律拒绝。
2. 先探测客户端本机 `127.0.0.1:<port>`：已经有人监听就**不建隧道**，直接
   `shell.openExternal(原 URL)`（本地模式、以及用户本机就在跑同一项目时正确）。
3. 否则为端口启动监听：`127.0.0.1` 与 `::1` 各起一个 `net.Server`（`::1`
   不可用则跳过），失败（端口被占用等）用 `dialog.showErrorBox` 报错并返回。
4. 监听器按**端口**缓存，并记住它属于哪个节点：
   - 同一节点再次点击复用监听器；
   - 另一个节点要同一个端口时不能静默切换（会打开错机器的项目），弹窗说明
     「端口 5173 已被另一个节点的预览占用」；
   - 连续 60 秒没有任何活动 TCP 连接时自动关闭监听器，端口回到可用状态；
     页面还开着（含 HMR WebSocket）时不释放。
5. 每个进来的 TCP 连接：
   - Cookie 从当前窗口的 origin、控制面基地址、`localOrigin.origin`（仅生产
     模式存在）三处读取并合并成 `Cookie` 头。取不到也照常连接：内嵌本地后端
     模式按 `LocalAdmin` 鉴权，不需要 Cookie；只有 WS 握手返回 401 时才提示
     「请先登录」。
   - 用 `ws` 包连 `ws(s)://<controlPlaneBaseURL>/api/nodes/<id>/tunnel/<port>/ws`，
     带 Cookie 头，不带 Origin；
   - WS `open` 后开始双向泵字节；TCP 写返回 `false` 时暂停 WS 读取，`drain`
     再恢复；任一侧关闭/出错则双向销毁；
   - 连接空闲不设超时：HMR WebSocket 会一直挂着。
6. `shell.openExternal(原 URL)` 在监听就绪后调用；App 退出时关闭所有监听器
   与隧道。

依赖：`ws`（workspace 已有 8.22.2）与 `@xterm/addon-web-links`。两者都加入
对应 package.json，不改构建方式。

## 10. 安全

- 隧道端点在登录鉴权 + `nodeRoute` 成员校验之后；未登录/非成员拿不到 404 以外
  的任何信息。
- agent 只允许拨回环地址，且端口由控制面显式给出；不接受任意 host。
- 只有 `tunnel.write` 的字节进入 dev server，lework 的 Cookie / Authorization
  不参与转发——隧道是原始 TCP，浏览器自己带自己的头。
- 本功能没有扩大已有权限：能打开本功能的人已经能对节点执行 PTY 和文件读写。
  但要在文档里写清：节点上的回环服务（数据库管理页、Docker、模型服务）都会
  因此可达。

## 11. 失败模式

| 情况 | 用户看到 |
|---|---|
| 桌面本机端口已被占用 | 不建隧道，直接打开本地 URL（可能不是远端页面） |
| 同一端口已属于另一个节点 | 弹窗提示端口占用，不切换、不打开错误页面 |
| 远端端口没有监听 | 控制面发文本错误帧，主进程弹窗「无法连接节点上的服务」 |
| 节点离线 | 隧道升级前 409；已连接时收到 `node.offline` 后浏览器连接被断开 |
| agent 版本过旧 | 升级前 409 `capability_unavailable`，弹窗提示升级 agent |
| WS 握手 401 | 弹窗「请先登录」 |
| agent 重连 | 隧道全部关闭；浏览器刷新后重建 |
| 丢块 | 校验到 `seq` 缺口，立即断开，浏览器显示加载失败，刷新重试 |
| 自签 HTTPS | 浏览器证书拦截，本次不处理 |

## 12. 已知限制

- 只做桌面端；手机与网页控制台保持现状。控制面端点本身可被后续手机实现复用。
- 隧道依赖 NATS：远端集群模式可用；内置本地后端模式（尚未实现）用进程内总线，
  该模式本来就不需要隧道（桌面与节点同机，localhost 直接可达）。
- 隧道数据走 Core NATS，极端拥塞下可能丢块；已用 `seq` 检测并断开，不产生
  静默损坏。`shortcut: Core NATS 不保证投递，靠 seq 断流兜底；多实例高负载
  场景需要时再换 JetStream 或独立数据连接。`
- 写方向每 32 KiB 一次请求/应答，高延迟链路上吞吐上限约 `32KB / RTT`；
  预览够用，不做批量协议。
- 一个本地端口同时只能预览一个节点；页面关闭 60 秒后才释放端口。
- 桌面本机若在隧道监听建立后才启动同端口服务，会启动失败，需要等监听释放。
- 自签证书、`0.0.0.0` 形式的链接、需要客户端证书的页面不支持。

## 13. 测试

Go：

- `messaging`：新 subject 的格式与非法 ID 报错（照 `controlplane_test.go`）。
- `event`：`tunnel.data` / `tunnel.close` 路由到 Core 发布；不进 JetStream。
- `agentd/handler`：用真实的本地 `net.Listen` 回环端口覆盖 open/read/write/close、
  端口未监听、超限端口；断言读循环按 32 KiB 分块且 `seq` 连续。
- `controlplane/api`：照 `pty_test.go` 用 `fakeForwarder` + `fakeCoreSub` 覆盖
  升级、open 失败、双向字节、`seq` 缺口断开、`node.offline` 断开；以及
  capabilities 缺 `tunnel.open` 时升级前 409 `capability_unavailable`。

前端：

- `MarkdownRenderer`：回环链接走 `localPreview`，外链不受影响。
- `preview-tunnel` 的纯函数（URL 校验、回环判定、端口→节点占用判定）用 vitest。

手工验收：

1. 远端节点起 `python3 -m http.server 5173`，桌面点链接 → 页面打开。
2. Vite dev server：首屏资源、HMR 热更新、刷新。
3. SSE 页面持续输出。
4. 同一消息里两个不同端口的链接同时打开。
5. 客户端本机已有 5173 服务时，直接打开本地服务而不建隧道。

## 14. 留给实现的决定

- handler 事件通道是改名复用还是新增隧道通道（§8）。
- WS 帧大小与 Core NATS 缓冲的最终取值（默认 32 KiB / 1024）。
- 并发上限的具体数值。
- 错误文案的具体措辞。
