# 电脑设置：OpenCode 模型与 Provider 管理设计

- 日期：2026-12-05
- 范围：`backend/cmd/lework`、`backend/internal/agentd`、`backend/internal/controlplane/api`、`frontend/packages/api`、`frontend/apps/mobile`
- 状态：已确认（2026-12-05）
- 决策者：产品（方向已确认）

## 1. 意图与背景

用户希望在手机的「我的电脑 → 某台电脑 → 设置」里管理这台机器上 OpenCode 的模型配置，不再手改 JSON。范围只做模型：看有哪些 Provider 和可用模型、切换默认模型、新增 OpenAI 兼容的自定义 Provider、填写/更换/删除 API key。

现在没有这个入口：手机节点卡片只有改色和移除，网页节点页只有启停、重命名、移除；后端也没有读写 OpenCode 配置的链路。

约束来自 OpenCode 本身：配置是多层合并的（用户全局、项目、`OPENCODE_CONFIG` 额外文档），Provider 的 key 存在 OpenCode 自己的凭据目录，控制面不应保存。移动端是一等公民，网页入口本期不做。

## 2. 目标

1. 手机完成：查看 Provider/模型、切换默认模型、增删自定义 Provider、管理 key。
2. 保存后自动 `POST /api/location/reload`，并轮询到列表真正更新；默认模型只影响后续会话。
3. key 只经过内存：手机 → 控制面 → 节点 agent → OpenCode；不落库、不落手机、不写日志。
4. 不修改用户的 `~/.config/opencode`，不丢 JSONC 注释。
5. 节点离线、agent 过旧、OpenCode 未接管时有明确状态，不把失败伪装成成功。

## 3. 非目标 / 反目标

- 不做权限、policies、MCP、Agent、插件、shell、主题等配置。
- 不做 Codex / DSH 的模型配置；本期只做 OpenCode。
- 不做项目级配置；只做该电脑的全局层。
- 不做 OAuth 登录流、模型参数（variant、temperature）、用量成本。
- 不复制 OpenCode 的模型/凭据状态到控制面数据库。
- 反目标：静默覆盖用户配置文件；把 key 回传给手机或写日志；reload 未生效却显示成功。

## 4. 约束

- OpenCode `PATCH /api/experimental/config` 在 v2.4.3 只接受 `shell`，不能写 `model` / `providers`。
- 配置只能改文件；`OPENCODE_CONFIG` 是唯一干净的“额外文档”入口。
- `GET /api/credential` 会返回明文 key，节点 agent 必须过滤。
- 模型、Provider 都是 Location 级读取；根级 `model` 只影响默认值，已有会话保持自己的模型。
- 节点 agent 一次处理一个请求，reload + 轮询会让该节点的其他请求短暂排队。
- 项目配置优先级高于 `OPENCODE_CONFIG`，`OPENCODE_CONFIG` 高于用户全局配置。

## 5. 技术验证（opencode v2.4.3，隔离实例）

已实际验证：

1. `PATCH /api/experimental/config` 请求体只接受 `{"shell": ...}`，写 `model` / `providers` 被忽略或 400。
2. `GET /api/config` 返回配置文档列表，document 条目带 `path` 与解析后的 `info`。
3. `OPENCODE_CONFIG=<file>` 会额外加载一份配置文档，后加载覆盖用户全局；项目配置仍然优先。
4. `POST /api/credential` 的 `{integrationID, value:{type:"key",key}}` 对内置 Provider 与自定义 Provider 都有效；用本地假 OpenAI 服务确认请求带上了 `Authorization: Bearer <key>`。
5. `POST /api/location/reload` 返回 204，通常 2～5 秒后列表更新，中间有短暂空窗；轮询要允许 5 秒。
6. `GET /api/credential` 返回明文 key；`DELETE /api/credential/{id}` 后对应内置 Provider 会消失。
7. 通过 `OPENCODE_CONFIG` 写入自定义 Provider 后，reload 会让它出现在 `/api/provider` 与 `/api/model`，并能正常发起请求；`Provider.Info.activation` 是 `auto` / `enabled` / `disabled`，可用于成功判定。
8. 新建 active 凭据会自动把同 integration 的旧凭据置为 `active:false`；删除新凭据后，旧凭据会自动恢复 `active:true`，不需要额外调用 activate 回滚。

## 6. 方案与选择

### A. lework 托管 overlay（已选）

agent 启动 OpenCode 时注入 `OPENCODE_CONFIG=<state>/opencode-managed.json`，model 和自定义 Provider 只写这个文件；key 走 credential API；保存后 reload。不碰用户配置，不丢注释。

代价：旧版启动的 OpenCode 需要重启一次才加载 overlay；overlay 的 `model` 会覆盖用户全局默认，但项目配置仍优先。

### B. 直接改用户的全局配置文档（未选）

从 `GET /api/config` 拿路径直接改，不需要重启，任何启动方式都生效。但会突破文件边界，JSONC 注释与格式无法保留；保留格式的编辑器代码量明显更大。静默丢注释不可接受，因此不选。

## 7. 交互

### 7.1 入口

- 「我的电脑」节点卡片增加一个可点的「设置 ›」，进入 `/node/[id]`。
- 节点设置页第一期只有一行「模型与 Provider」，进入 `/node/[id]/model`。
- 模型页三块：
  1. **默认模型**：按 Provider 分组的选择器，只列 `enabled` 的模型；overlay 已设置默认模型时额外提供「跟随全局」，移除 overlay 里的 `model`。
  2. **Provider**：列表 = `/api/provider` 返回的可用项 ∪ overlay 里 lework 管理的项 ∪ 已有凭据的 integration，去重。
     - 状态不用单一枚举，而是三个独立标记：`已启用`（activation 不是 disabled）、`有密钥`（该 integration 有 active 凭据）、`lework 管理`（ID 在 overlay 中）。
     - 内置 Provider：设置/更换/移除 key。
     - 自定义 Provider（lework 管理）：编辑、删除、设置/更换/移除 key。
     - 不展示“未配置 key”的内置 Provider 行；未接入的官方 Provider 从「接入官方 Provider」进入。
  3. **添加 Provider**：两个入口
     - 「接入官方 Provider」：可搜索的 integration 列表，只显示支持 key 方式的项；选中后填 key。
     - 「自定义 OpenAI 兼容」：表单字段 `ID`、`显示名`、`baseURL`、`模型 ID`、`模型显示名`、`API key`；提交是一个原子操作。

### 7.2 表单与状态

- 默认模型选择后立即保存；列表按 Provider 分组。
- key 表单是 password 输入，保存成功后清空；页面只显示「已配置 / 未配置」，永不回显。
- 删除 key 需确认，提示「删除后需要重新输入」。
- 删除自定义 Provider 需确认；同时尽力删除它的凭据。
- 保存中按钮转圈；保存成功后刷新整页 snapshot。
- 页面顶部根据状态显示：
  - 节点离线：`电脑离线，无法读取配置` + 重试。
  - agent 过旧：`节点 agent 版本过旧，请升级`。
  - OpenCode 未运行、agent 可自行拉起（`attachOnly=false`）：`OpenCode 未运行` + 启动按钮（复用现有 `opencode.start`）；此时不显示配置内容。
  - OpenCode 未运行且 `attachOnly=true`：`OpenCode 已停止，lework 不会接管外部实例；请重启 lework agent`。不提供按钮。
  - overlay 未加载、服务是 lework 自己拉起的：`配置尚未接入，重启 OpenCode 后生效` + 重启按钮（提示会中断所有会话）。
  - overlay 未加载、服务是用户启动的共享实例（`AttachOnly`）：`OpenCode 由你手动启动，lework 不会接管；请停止它并重启 lework agent，让 OpenCode 由 lework 启动`。不提供重启按钮（agent 无权停止该进程）。
  - overlay 未加载、`managedConfig=false`：`OpenCode 配置由外部 OPENCODE_CONFIG 控制，lework 无法接管；请移除该环境变量后重启 OpenCode`。不提供重启按钮。
  - 已接管：正常显示。
- overlay 未加载时：默认模型与自定义 Provider 的写操作直接拒绝（`overlay_inactive`），不做“写完等 5 秒再回滚”；内置 Provider 的 key 读写仍然允许，因为凭据接口不依赖 overlay。
- 页面提示：默认模型对后续会话生效；项目配置可以覆盖这台电脑的默认值。

## 8. 接口与数据流

### 8.1 节点 agent RPC

新增 capability，控制面按 `supportsMethod` 做能力门禁：

| 方法 | 参数 | 返回 |
|---|---|---|
| `model.snapshot` | 无 | 见下方 snapshot |
| `model.default.set` | `{model: string\|null}` | 更新后的 snapshot |
| `provider.save` | `{id,name,baseURL,modelID,modelName,key?}` | 更新后的 snapshot |
| `provider.delete` | `{id}` | 更新后的 snapshot |
| `credential.save` | `{providerID,key}` | 更新后的 snapshot |
| `credential.delete` | `{credentialID}` | 更新后的 snapshot |

`provider.save` 的 `key` 可选：新建自定义 Provider 时一次提交 Provider 字段与 key，agent 内部先写 overlay、再写凭据、一次 reload；任一步失败都回滚已完成的步骤，不留下半个 Provider。

snapshot 结构：

```
{
  service: {
    running: bool,        // OpenCode 健康探测是否通过
    mode: "managed" | "attached" | "",
    overlayActive: bool,  // /api/config 文档列表里有 overlay
    managedConfig: bool,  // agent 注入了自己的 OPENCODE_CONFIG
    attachOnly: bool      // agent 启动时判定为借用外部实例
  },
  default: {providerID, modelID} | null,
  providers: [{id, name, activation, managed, hasKey}],
  models: [{id, providerID, name}],
  credentials: [{id, integrationID, label, active}],  // 永不含 value
  integrations: [{id, name}]                            // 支持 key 方式
}
```

`running` 为 false 时其余字段为空，不作为错误返回，页面据此显示启动按钮。凭据只含元数据，`GET /api/credential` 的 `value` 在 agent 内直接丢弃。

### 8.2 控制面路由

沿用 `nodeRoute` 的节点归属校验与 `callAgent` 转发：

- `GET /api/nodes/{id}/model-config`
- `PUT /api/nodes/{id}/model-config/default`
- `PUT /api/nodes/{id}/model-config/providers/{providerID}`
- `DELETE /api/nodes/{id}/model-config/providers/{providerID}`
- `POST /api/nodes/{id}/model-config/credentials`
- `DELETE /api/nodes/{id}/model-config/credentials/{credentialID}`

### 8.3 overlay 文件

路径：`<lework state>/opencode-managed.json`，与现有 opencode service 状态文件同目录，权限 0600。启动时不存在则写 `{}`。

内容只放用户通过本页面管理过的字段：

```json
{
  "model": "provider/model",
  "providers": {
    "id": {
      "name": "显示名",
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": { "baseURL": "https://..." },
      "models": {
        "modelID": { "modelID": "modelID", "name": "模型显示名" }
      }
    }
  }
}
```

写入用临时文件 + `rename` 原子替换；写前保留旧内容用于失败回滚。

overlay 是 lework 独占文件，不支持外部编辑；未知字段在读取时忽略，并在下次写入时丢弃。

### 8.4 启动注入与接管

`buildAgent` 在启动受管 `opencode serve` 时，把 `OPENCODE_CONFIG=<overlay path>` 追加到服务环境变量。若用户已显式设置 `OPENCODE_CONFIG`，不覆盖，页面按「无法接管」处理。

attach 与 spawn 是 agent 启动时一次决定的（`resolveAgentEndpoint` → `AttachOnly`），运行期不能切换：

- attach 模式下 agent 不拥有该进程，`opencode.restart` 只能 stop-noop 后重新 attach，无法加载 overlay，也无法提供重启按钮。
- 要把外部实例变成受管实例，唯一路径是：用户停掉 `opencode serve --service`，重启 `lework agent`，让它重新 resolve 并 spawn 自己的服务。页面只展示这条指引，不提供按钮（agent 无权停别人的进程）。
- agent 自己 spawn 的服务若缺 overlay，重启按钮可用（`opencode.restart`），代价是中断该节点所有会话。

### 8.5 读取

- `GET /api/provider`、`GET /api/model`、`GET /api/model/default`：用 overlay 所在目录作为 `location[directory]`，避免项目配置影响“这台电脑的全局视图”。
- `GET /api/integration`：同一目录，过滤出含 `key` method 的项。
- `GET /api/config`：判断 overlay 文档是否存在，用于 `overlayActive`。
- `GET /api/credential`：只保留元数据，`value` 丢弃。
- Provider 列表 = `/api/provider` ∪ overlay 里的 ID ∪ 凭据里的 integration ID，`managed` / `hasKey` 分别按后两者标记。

### 8.6 生效与回滚

入口先校验 `service.running` 与（配置类写入）`overlayActive`，不满足直接返回 `opencode_stopped` / `overlay_inactive`，不写文件。

1. 记下 overlay 旧内容。
2. 写 overlay（临时文件 + rename）或调用凭据接口；`provider.save` 带 key 时两者都做。
3. `POST /api/location/reload`。
4. 每 400ms 轮询 `GET /api/provider`、`GET /api/model`、`GET /api/model/default`，最多 5 秒，直到期望状态出现。
5. 成功返回新 snapshot。失败时：配置写入恢复旧 overlay；凭据写入删除本次新建的凭据（OpenCode 会把之前 active 的旧凭据自动恢复为 active，无需额外调用 activate）；再次 reload，返回可读错误。

轮询条件：

- 默认模型：`/api/model/default` 的 `providerID/id` 等于目标。
- 清除默认模型（`model: null`）：`/api/model/default` 不再是之前那个 lework 设置的模型（结果可以是用户全局默认或 `null`）。
- Provider 保存：`/api/provider` 出现该 ID 且 `activation` 不是 `disabled`。
- key 保存：该 Provider 的模型进入 `/api/model`，或 Provider 从「无凭据」变为可用。
- key 删除：该 Provider 的模型从 `/api/model` 消失（内置 Provider）；自定义 Provider 只要求凭据列表里不再有它。

## 9. 安全

- agent 读取 `/api/credential` 后必须映射成元数据，过滤 `value`。
- `credential.save` 的请求体不写日志；错误信息不回显 key。
- 控制面不新增表、不缓存 key。
- 手机输入框不持久化，保存成功即清空。
- overlay 文件不含 key。

## 10. 边界与错误

- Provider ID 只允许 `[a-z0-9][a-z0-9-]*`，长度上限 64；baseURL 只接受 `http` / `https`；模型 ID、key 非空且有长度上限。
- 新增自定义 Provider 时，若 ID 与已有非 lework 管理的 Provider 或 integration 冲突，返回 `provider_exists`，不覆盖。
- 删除自定义 Provider 时，如果 overlay 的默认模型指向它，同时清除默认模型。
- 内置 Provider 换 key：新建 active 凭据即可，OpenCode 自动把旧凭据置为 inactive；不删除任何旧凭据（可能是用户在别处创建的），需要清理时由用户在凭据列表里手动删。
- 删除自定义 Provider：从 overlay 删除，并尽力删除该 integration 的凭据；凭据删除失败只记录，不回滚已删除的 Provider。
- OpenCode 未运行：所有读写返回 `opencode_stopped`，不改文件。
- overlay 未加载：`model.default.set`、`provider.save`、`provider.delete` 返回 `overlay_inactive`；凭据接口照常。
- reload 后超时：按 §8.6 回滚，返回可读错误，不把失败显示为成功。
- 两个写请求并发：agent 内按节点串行化，避免读改写互相覆盖。
- 同一台机器跑两个 agent 并同时管理 overlay 不在本期范围；只靠原子 rename 保证文件不会写坏，最后一个写入者生效。`shortcut: 多 agent 并发写 overlay，等真有多 agent 需求时再加跨进程锁`。

## 11. 测试

- Go 单元：overlay 读改写、原子写、回滚；Provider ID / URL 校验；凭据元数据过滤；reload 轮询的成功/超时；`provider.save` 带 key 的中途失败回滚；attach 模式拒绝配置写入。
- handler：方法分发、必填参数、能力声明、`running:false` 返回结构化 snapshot 而非错误。
- 控制面：路由、节点归属、能力门禁 409、错误转发。
- 手机：默认模型选择、key 表单校验与清空、内置/自定义 Provider 操作、OpenCode 未运行与 overlay 未接管状态。
- 可选集成测试：用真实 opencode 验证 `OPENCODE_CONFIG` 加载、新 Provider + key 一次写入后 reload 生效、删除新凭据恢复旧凭据；需要环境变量，缺失时 skip。

## 12. 交给实现者

- RPC 类型与 snapshot 结构的最终拆分、是否单独建 `agentd/modelconfig` 包。
- overlay 路径 helper 放在 `backend/pkg/lework` 还是 agentd 内部。
- 轮询间隔/超时的最终值、错误文案。
- 手机页面的组件拆分、选择器与搜索框的具体样式。
- 官方 Provider 列表是全量可搜索，还是常用优先 + 搜索（倾向全量 + 搜索，不维护硬编码名单）。
- 已有自定义 Provider 的“编辑”：本期按删除重建处理，还是支持改 `baseURL` / 模型字段；倾向支持原地改，overlay 是纯 JSON 而非用户文件，成本低。
