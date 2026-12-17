# AGENTS.md — 项目指南与协作约束

本文件是所有在本仓库工作的人与自动化 agent 的**入口文档**。开始任何改动前先读本文件；
涉及具体子系统时再读第 9 节列出的对应文档。

> 维护约定：结构性变更（新目录/新二进制/新迁移/部署方式变化）必须同步更新本文件；
> 第 7 节的状态快照在版本变化时更新，纯文档提交不触发重建。

---

## 1. 项目概览

**ARTEX** 是自托管的、LLM 驱动的自动化渗透测试平台（AGPL-3.0，上游 `BaaRai/ARTEX`）。

它不是"扫漏器套壳聊天"：一个 planner 把目标拆成 intent，worker 在隔离容器里用真实工具执行，
结果写回**两张图**——资产图（目标上存在什么）与探索图（试过什么、得到什么、为什么）。
每个 finding 都能绑定抓取到的 HTTP 请求/响应作为证据。

核心特点：目标分解闭环、证据绑定的 finding、人工审批与 scope/预算/噪声刹车、模型无关
（Anthropic / OpenAI 兼容网关 / 本地 Ollama）、单 Go 二进制内嵌 Next.js UI。

- 入口二进制：`cmd/artex`（面板/API/UI/调度/模型循环）
- 默认端口：`8787` 控制台、`8788` 流量录制代理（均只绑 `127.0.0.1`）
- 首次访问 `/setup` 用启动日志里的 Setup Token 设置管理员密码

## 2. 技术栈与仓库结构

| 层 | 技术 |
|---|---|
| 后端 | Go **1.26.12**（`go.mod`），单二进制，`-tags embedui` 内嵌前端 |
| 前端 | Next.js **16.4.6**、React 19、TypeScript 5.9、Tailwind 4、Biome（静态导出进 `server/webui/dist`） |
| 数据库 | PostgreSQL **16**，迁移在 `db/migrations/`（编号 SQL，启动时按序自动执行，共 36 个） |
| 运行 | Docker Engine + Compose v2 + buildx；沙箱模式依赖 `artex-runner` |

### 目录地图

| 路径 | 职责 |
|---|---|
| `cmd/` | 9 个入口：`artex`（面板）、`artex-runner`（沙箱控制面）、`artex-egress-proxy`（出站代理）、`artex-exec-wrap` / `artex-nmap`（worker 侧包装）、`artex-mcp-bridge` / `artex-mcp-server`、`artex-evidence-verify`、`artex-archive-check` |
| `agent/` | LLM 角色与工具：goal/planner/worker/mainagent/retester、工具目录、prompt、预算、证据/事实 |
| `server/` | HTTP API（约 270 路由）、编排 `Manager`/`Engine`、JWT、SSE、隔离自检 |
| `db/` | 全部持久化、迁移、AES-256-GCM 密钥列（`secrets.go`） |
| `sandbox/` | runner 的 Docker/K8s 后端、worker/egress 生命周期、CONTRACT |
| `intercept/` | 目标门禁与审批：判定器、argv 语法、target gate、pin、风险评分 |
| `guard/` | 把 intercept 决策接进 Norma 的 hook 注册表 |
| `traffic/` | MITM 录制代理、重放、改写规则、body 归档 |
| `evidence/` | 证据快照存储（finding 引用的请求/响应） |
| `egress/` | 噪声治理（每主机令牌桶、抖动、并发上限、429/503 退避） |
| `llmpool/` `llmrec/` | 模型池/录制（轮换、健康、用量、原始报文） |
| `notify/` `report/` `sidequestion/` `chatbridge/` | 通知、报告渲染、人工问答、聊天桥 |
| `web/` | Next.js 前端源码与 21 个 `npm run test:*` 测试脚本 |
| `skills/` | 14 个 skill（每个目录一个 `SKILL.md`，由 `SkillDir()` 加载） |
| `docs/` | 39 份 Markdown 文档 + `examples/`（架构、运维、沙箱、流量、部署等，见第 9 节） |
| `scripts/` | `backup.sh`、`rotate-secrets.sh`、posture 检查、基准等 |
| `data/` `keys/` | 运行时数据与密钥（**都不入库**；`keys/` 必须随数据库备份） |

## 3. 架构与信任边界

```
浏览器 ──8787──> artex（面板：API/UI/SSE/调度，无 docker.sock）
                    │  Bearer token（8789，仅容器网络）
                    ▼
              artex-runner（唯一持有 Docker socket 的特权控制面）
                    │  每个任务拉起
                    ├── artex-worker（uid 10001、只读根、cap-drop ALL、任务内部网络）
                    └── artex-egress-proxy（3128 HTTP/CONNECT + 1080 SOCKS5，默认拒绝 + 域名允许表 + DNS pinning + JSONL 审计）
                    │
                    ▼
                 postgres:16（5432，仅容器网络）
```

| 端口 | 归属 | 是否发布 |
|---|---|---|
| 8787 | 面板控制台 | 是，仅 `127.0.0.1` |
| 8788 | 录制代理 | 是，仅 `127.0.0.1` |
| 8789 | runner | 否（容器网络） |
| 5432 | postgres | 否（容器网络） |
| 3128 / 1080 | egress-proxy | 否（任务内部网络） |

关键安全约束（改动这些区域前先读 `docs/SANDBOX.md`、`docs/ARCHITECTURE.md` §5）：

- `ARTEX_SANDBOX=required` 时隔离自检 **fail-closed**：runner 不可用即拒绝新任务。
- 目标门禁 + 固定拨号（`PinnedDialer`）+ 重定向检查：scope 决策在拨号时按最新 DNS 重做。
- 审批与审计：每个决策记录审批人（jwtSubject）、来源、结论；历史可查。
- 密钥：API key、代理口令、MCP env、任务凭据等以 AES-256-GCM 加密入库；`keys/jwt.key` 与
  `keys/secret.key` 不进可浏览的 `data/`。
- 工具输出对模型默认加不可信边界标记（`ARTEX_UNTRUSTED_BOUNDARY`）。
- **该平台会真实发起扫描/利用尝试**：只能用于自有系统、隔离靶场或已获书面授权的资产。

## 4. 本地开发与测试

### 依赖

Go 1.26.11、Node 22+（npm）、Docker + Compose v2 + buildx；原生跑需要 PostgreSQL 16。

### 构建

```bash
# 前端静态导出 + Go 单二进制（产物 ./artex）
./build.sh                          # 当前平台
ARTEX_TARGET_OS=linux ARTEX_TARGET_ARCH=amd64 ./build.sh
ARTEX_BUILD_VERSION=$(git rev-parse --short HEAD) ./build.sh

# 只重建后端（复用已导出的前端）
ARTEX_SKIP_FRONTEND=1 ./build.sh

# Docker 镜像（源码构建）
docker compose -f docker-compose.yml -f docker-compose.local.yml build artex artex-runner
docker compose -f docker-compose.yml -f docker-compose.local.yml --profile build-only \
  build artex-worker artex-egress-proxy
```

版本信息通过 `ARTEX_VERSION`（tag/sha）与 `ARTEX_REVISION`（完整 sha）注入，构建后核对
`docker logs artex-artex-1 | grep "backend listening"`。

### 开发模式

```bash
./dev.sh   # 后端 :8787 + 录制代理 :8788 + 前端 dev server
```

### 测试（提交前必须跑受影响包）

```bash
go test ./...                       # 全量
go test -race -p 1 $(go list ./... | grep -v '/traffic/hookvm$')
go test ./traffic/hookvm            # 单独（无 race）
go test ./agent ./db ./intercept    # 修改这些包时
cd web && npm run test:auth && npm run test:sse && npm run test:i18n   # 前端按需
cd web && npm run check             # Biome 检查
```

## 5. 部署与运维

### Compose 文件矩阵

| 文件 | 用途 |
|---|---|
| `docker-compose.yml` | 源码构建基础栈（`artex:local` 等），**本机当前使用** |
| `docker-compose.local.yml` | 本机构建参数（GOPROXY / npm / PyPI / node 镜像、Playwright 版本 pin） |
| `docker-compose.ghcr.yml` | 官方发布镜像（`ghcr.io/baarai/*`），不需要 checkout 构建 |
| `docker-compose.hub-mirror.yml` | 本网络 Docker Hub 不可达时替换 postgres 镜像源（fork 提交） |
| `docker-compose.egress.yml` | 可选 egress-guard 强制（`EGRESS_MODE=enforce`） |
| `docker-compose.sandbox.yml` / `.selinux.yml` / `.desktop.yml` | 沙箱兼容 / SELinux / Docker Desktop 覆盖 |
| `docker-compose.ghidra.yml` | 可选 Ghidra 静态分析 sidecar |
| `docker-compose.rehearsal.yml` | 隔离演练覆盖（9787/9788、独立卷，不碰生产） |

### 环境变量（`.env`，不入库）

必填：`POSTGRES_PASSWORD`、`ARTEX_RUNNER_TOKEN`。
常用：`ARTEX_BIND_ADDR`（默认 `127.0.0.1`）、`ARTEX_SANDBOX`、`ARTEX_NOISE_PROFILE`、
`ARTEX_IMAGE_TAG`（仅 ghcr 部署用）、LLM 相关 `ARTEX_LLM_PROVIDER` / `ARTEX_LLM_MODEL` /
`ARTEX_LLM_BASE_URL`（`/v1` 结尾）/ `ANTHROPIC_API_KEY` / `OPENAI_API_KEY`。

### 备份、迁移与回滚

```bash
sudo ./scripts/backup.sh --with-data --keep 7    # DB dump（+ data/）；不含 keys/
./scripts/rotate-secrets.sh                      # 轮换 jwt.key / secret.key（会重加密行）
```

- 迁移在面板启动时**自动前向执行**；升级前必须备份 **DB + `keys/` + `data/`**。
- 回滚 = 恢复 dump + 换回旧镜像；**不能只回退镜像**（前向迁移不回滚）。
- 升级后核对：`/api/health`、`schema_migrations`、面板 `version=`、runner 连接。

## 6. 版本与分支管理约束（强制）

### 6.1 仓库关系

- `rickqi/ARTEX` 是 **fork**：`parent` 与 `source` 均为 `BaaRai/ARTEX`，默认分支 `main`。
- 远端：`origin` = fork（fetch HTTPS，push SSH `git@github.com:rickqi/ARTEX.git`）；
  `upstream` = `https://github.com/BaaRai/ARTEX.git`（只读同步）；HTTPS 抓取不稳定时可用
  只读镜像 `upstream-ssh` = `ssh://git@github.com/BaaRai/ARTEX.git` 抓取同一分支。
- 核心约定：**`main` 做纯镜像，所有本地改动只放在固定分支。**

### 6.2 分支模型

| 分支 | 角色 | 规则 |
|---|---|---|
| `origin/main` | 上游镜像 | 必须与 `BaaRai/main` **完全一致**（0/0）；禁止业务提交；只允许 fast-forward / reset 到 `upstream/main` |
| `origin/local/build-offline` | **固定分支** | 本地全部修改的唯一去处（fork 文档、构建补丁、部署脚本、修复）；**部署版本必须来自该分支** |
| `origin/archive/*` | 历史归档 | 只读，不改写、不删除 |
| `origin/fix/*` | 单个修复分支 | 保留，合并后也不删除 |
| 本地 `main` | 上游跟踪 | 跟踪 `upstream/main`，只用于检测漂移 |
| 本地 `local/build-offline` | 开发/部署 | 跟踪 `origin/local/build-offline` |

命名：日常改动进 `local/build-offline`；临时实验 `feat/<slug>`（合并后删）；快照 `archive/<slug>`。

### 6.3 强制规则

1. **main 只做镜像**：`git rev-parse main` 必须等于 `git rev-parse upstream/main`；推 fork `main`
   只能是镜像操作，不得携带本地提交。
2. **本地修改只进固定分支**：补丁、文档、脚本、修复提交到 `local/build-offline` 并推送
   `origin/local/build-offline`；不得推送到 `main`。
3. **先同步上游再提交**：在固定分支上 `git fetch upstream && git merge --no-edit upstream/main`；
   冲突解决后跑相关测试（至少 `go test` 受影响包）。
4. **部署只从固定分支构建**：构建注入真实版本（见 4 节），部署后核对面板 `version=`；
   纯文档改动不要求重建（提交说明中注明）。
5. **禁止改写历史**：`main` 镜像重置是唯一允许的强推；`fix/*`、`archive/*` 与已推送的
   `local/build-offline` 不得强推改写。
6. **数据库与密钥**：升级前备份 `pg_dump` + `keys/` + `data/`；迁移前向执行，回滚恢复 dump。
7. **凭据不进仓库**：`.env`、`keys/`、token 不入库、不进提交。
8. **禁止网页直改 `main`**：合上游在本地固定分支完成后再推送。

### 6.4 标准流程

```bash
cd /home/ubuntu/ARTEX
git fetch upstream
git checkout local/build-offline
git merge --no-edit upstream/main          # 解决冲突 → 跑相关测试
git push origin local/build-offline
ARTEX_VERSION=$(git rev-parse --short HEAD) ARTEX_REVISION=$(git rev-parse HEAD) \
  docker compose -f docker-compose.yml -f docker-compose.local.yml build artex artex-runner
docker compose -f docker-compose.yml -f docker-compose.local.yml --profile build-only \
  build artex-worker artex-egress-proxy
docker compose -f docker-compose.yml -f docker-compose.local.yml down
docker compose -f docker-compose.yml -f docker-compose.local.yml up -d --no-build
```

## 7. 当前运行实例（本机，2026-12-18）

| 项 | 值 |
|---|---|
| 部署版本 | `version=0.7.2`，revision `1c8c81b2`（0.7.2 合入 + 本地构建补丁；其后文档提交不重建） |
| 镜像 | `artex:local` / `artex-runner:local` / `artex-worker:local` / `artex-egress-proxy:local` |
| 编排 | `docker-compose.yml` + `docker-compose.local.yml`（本地构建路径） |
| 数据库 | `schema_migrations` max = **36**（0.7.2 迁移 0030–0036 已应用），78 表，settings 41，users 1 |
| 端口 | `127.0.0.1:8787`（控制台）、`127.0.0.1:8788`（录制代理） |
| 远程访问 | SSH 隧道：`ssh -N -L 8787:127.0.0.1:8787 -L 8788:127.0.0.1:8788 ubuntu@118.195.148.138`，再开 `http://127.0.0.1:8787` |
| 管理员凭据 | `/home/ubuntu/ARTEX-ADMIN-CREDENTIALS.txt`（600），用户名 `ARTEX` |
| LLM | **未配置**（日志 `[engine] no LLM provider configured — engine idle`；配置前不执行任务） |
| 备份 | `/home/ubuntu/backups/artex-0.7.2-20261218-001459/`（0.7.2 升级前：dump + keys + data + env + compose） |
| 演练环境 | `-p artex-rehearsal`（端口 9787/9788，独立卷；`docker-compose.rehearsal.yml`） |

分支状态：`origin/local/build-offline` 为固定分支（`1c8c81b2` = 0.7.2 合并 + 本地构建补丁）。
fork `main` 当前为 `0afae957`（fork 自己的 v0.7.2 集成分支，含 9 个 fork 提交，比上游 `9c5069c6`
落后 9、领先 92）——按"不覆盖他人工作"原则本次未重置；上游 `main` = `9c5069c6`。
`origin/archive/fork-main-merge-20261210` = `d374b10`；`fix/*` 三个修复分支保留。

## 8. 已知限制（不要误判为回归）

- **第三方工具来源**：0.7.2 的工具 pin 与 0.7.1 完全相同，`Dockerfile` 的 `toolseed` 阶段直接
  从本地 `ghcr.io/baarai/artex:0.7.1` 复制 6 个侦察工具、sqlmap、nuclei-templates、bbot 工具与
  Playwright 浏览器；不再访问 github.com。该阶段仅适用于 amd64。
- **bbot**：升级到 3.1.0（meteorjson 替换 orjson）；工具集来自 0.7.1 镜像，`--install-all-deps`
  限时 240 秒容错，`--dry-run` 断言降级为告警。
- **Playwright 浏览器**：仍为 0.7.1 的 Chromium 1248（playwright 1.64.1）/ 1247（mcp 0.0.83、cli
  0.1.22）；上游 0.7.2 想要的 1255 在当前 CDN 不可下载。
- **WebFetch**：采用上游 0.7.2 版本；fork 的 `allowProxyHop`（a209047）已移除（与 0.7.2 的
  pinned dialer 冲突，曾导致两个测试失败），fork-only 测试同时删除。
- **runner 版本显示**：`artex-runner` 日志显示 `version=dev`（compose 未给 runner 传版本号），仅显示问题。
- **文档时效**：`/home/ubuntu/ARTEX-DEPLOYMENT-REPORT-20261209.md` 与 `docs/DEPLOY-GUIDE.zh-CN.md`
  的版本/部署方式描述已过期，以本文件第 7 节为准。
- **网络**：`goproxy.cn`、`registry.npmmirror.com`、`cdn.npmmirror.com`、`pypi.tuna` 可用；
  `ghfast.top` 已不可解析，GitHub Releases/直连与 Playwright CDN 不可用或极慢。

## 9. Agent 工作约定

1. **先定位再改**：用 `grep`/`glob` 找实现，读相邻测试；跨包改动先读 `docs/ARCHITECTURE.md` 的包地图。
2. **改完必须测**：至少跑受影响包的 `go test`；前端改动跑对应 `npm run test:*` 与 `npm run check`。
3. **提交规范**：Conventional Commits（`fix(scope): …`、`docs(agents): …`、`feat(agent): …`），
   一个提交一件事；不提交 `data/`、`keys/`、`.env`、构建产物。
4. **分支**：按第 6 节，一律在 `local/build-offline`；同步上游后再提交。
5. **部署**：按 6.4；部署前确认备份；部署后核对版本/schema/健康/登录。
6. **回滚**：恢复 dump + 换回旧镜像；不要只回退镜像。
7. **文档地图**：
   - 架构/包职责：`docs/ARCHITECTURE.md`
   - 运维（启动、配置优先级、备份、密钥轮换）：`docs/OPS.md`
   - 沙箱与执行：`docs/SANDBOX.md`、`sandbox/CONTRACT.md`
   - 流量：`docs/traffic-*.md`、`docs/vulnerability-traffic-evidence.md`
   - 安装：`INSTALL.md`；安全：`SECURITY.md`；变更历史：`CHANGELOG.md`
   - 本机部署细节：`/home/ubuntu/ARTEX-BUILD-ASSESSMENT-20261209.md`
8. **破坏性操作**（删数据、改 main、强推、恢复数据库）必须先确认，并遵守第 6 节。
