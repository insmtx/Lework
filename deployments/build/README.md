# 构建说明

本目录只保留主线 `lework` 二进制的镜像。

| Dockerfile | 作用 |
|---|---|
| `Dockerfile.base` | `lework` 运行时基础镜像（Ubuntu + 常用 CLI/Python/Node 工具链） |
| `Dockerfile.lework` | 多阶段构建：编译内嵌控制面界面的 `lework`，再落到 `lework-base` |

```bash
make docker-build-base    # 构建 $(REGISTRY)/$(PROJECT)/lework-base:latest
make docker-build         # 构建 $(REGISTRY)/$(PROJECT)/lework:latest
```

`Dockerfile.lework` 的 `FROM` 固定指向 `lework-base:latest`，改动基础镜像后先重建 base。
