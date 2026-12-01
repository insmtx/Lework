# 本地依赖栈

`lework`（裸执行）与 `lework serve` 都需要 PostgreSQL 和启用 JetStream 的 NATS，
缺一个都会拒绝启动。这套 compose 只起这两个依赖：

```bash
make run      # 前台
make run-detached
make stop
make logs
```

或直接：

```bash
docker-compose -f deployments/env/docker-compose.yml up -d
```

## 端口

- `5432`：PostgreSQL
- `4222`：NATS 客户端
- `8222`：NATS 监控

业务进程不在 compose 里，用 `lework` / `lework serve` / `lework agent` 启动。
