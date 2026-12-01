PROJECT ?= insmtx
APP ?= lework
REGISTRY ?= registry.yygu.cn

.PHONY: build frontend-control-plane control-plane-ui docker-build-base docker-push-base docker-build docker-push run run-detached stop logs

VERSION := $(shell git describe --tags --always 2>/dev/null || echo unsupported)
BUILD_TAGS ?=
LDFLAGS := -s -w
CONTROL_PLANE_UI_DIR := frontend/apps/control-plane
CONTROL_PLANE_EMBED_DIR := backend/internal/controlplane/webui/dist

ifneq ($(BUILD_TAGS),)
BUILD_TAGS_FLAG := -tags "$(BUILD_TAGS)"
endif

# Build the static browser export and copy it into the embedded asset directory.
# The generated files are ignored; dist/.gitkeep keeps a clean checkout buildable.
.PHONY: frontend-control-plane control-plane-ui
frontend-control-plane:
	cd frontend && pnpm --filter @lework/control-plane build
	rm -rf $(CONTROL_PLANE_EMBED_DIR)
	mkdir -p $(CONTROL_PLANE_EMBED_DIR)
	cp -R $(CONTROL_PLANE_UI_DIR)/out/. $(CONTROL_PLANE_EMBED_DIR)/
	touch $(CONTROL_PLANE_EMBED_DIR)/.gitkeep

control-plane-ui: frontend-control-plane

build: frontend-control-plane
	go build $(BUILD_TAGS_FLAG) -ldflags="$(LDFLAGS)" -v -o ./bundles/lework ./backend/cmd/lework/

# 本地依赖栈：PostgreSQL + 启用 JetStream 的 NATS。
# 业务进程用 `lework` / `lework serve` / `lework agent` 单独启动。
COMPOSE_FILE := deployments/env/docker-compose.yml

run:
	docker-compose -f $(COMPOSE_FILE) up

run-detached:
	docker-compose -f $(COMPOSE_FILE) up -d

stop:
	docker-compose -f $(COMPOSE_FILE) down

logs:
	docker-compose -f $(COMPOSE_FILE) logs -f

docker-build-base:
	docker build -t $(REGISTRY)/$(PROJECT)/lework-base:latest -f deployments/build/Dockerfile.base .

docker-push-base: docker-build-base
	docker push $(REGISTRY)/$(PROJECT)/lework-base:latest

docker-build:
	docker build -t $(REGISTRY)/$(PROJECT)/lework:latest -f deployments/build/Dockerfile.lework .

docker-push: docker-build
	docker push $(REGISTRY)/$(PROJECT)/lework:latest
