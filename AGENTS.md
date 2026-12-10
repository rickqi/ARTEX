# AGENTS.md — 版本与分支管理约束

本文件约束所有在本仓库工作的人与自动化 agent。**任何改动提交前必须先读本文件。**

---

## 1. 仓库关系

- `rickqi/ARTEX` 是 **fork**：`parent` 与 `source` 均为 `BaaRai/ARTEX`，默认分支 `main`。
- 远端约定：
  - `origin` = fork（fetch 走 HTTPS，push 走 SSH `git@github.com:rickqi/ARTEX.git`）
  - `upstream` = 源项目 `https://github.com/BaaRai/ARTEX.git`（只读同步用）
- 核心约定：**`main` 做纯镜像，所有本地改动只放在固定分支。**

## 2. 分支模型（强制）

| 分支 | 角色 | 规则 |
|---|---|---|
| `origin/main` | 上游镜像 | 必须与 `BaaRai/main` **完全一致**（ahead/behind = 0/0）。禁止在其上提交业务改动；同步上游只能 fast-forward 或 reset 到 `upstream/main` |
| `origin/local/build-offline` | **固定分支** | 本地全部修改的唯一去处：fork 文档、构建补丁、部署脚本、fork 修复。**部署版本必须来自该分支** |
| `origin/archive/*` | 历史归档 | 只读，不改写、不删除（如 `archive/fork-main-merge-20261210`） |
| `origin/fix/*` | 单个修复分支 | 保留；被合并后也不删除 |
| 本地 `main` | 上游跟踪 | 跟踪 `upstream/main`，仅用于检测上游漂移，不在此开发 |
| 本地 `local/build-offline` | 开发/部署 | 跟踪 `origin/local/build-offline`，日常开发与构建都在这里 |

分支命名约定：日常修改一律进 `local/build-offline`；临时实验用 `feat/<slug>` 并在合并后删除；历史快照用 `archive/<slug>`。

## 3. 强制规则

1. **main 只做镜像**：任何时候 `git rev-parse main` 必须等于 `git rev-parse upstream/main`。向 fork `main` 推送只允许镜像操作（fast-forward 或 `--force-with-lease` 到 `upstream/main`），不得携带任何本地提交。
2. **本地修改只进固定分支**：所有补丁、文档、脚本、修复提交到 `local/build-offline` 并推送 `origin/local/build-offline`；不得推送到 `main`。
3. **先同步上游再提交**：在固定分支上执行 `git fetch upstream && git merge --no-edit upstream/main`；冲突解决后必须跑与该改动相关的测试（至少 `go test` 受影响包）。
4. **部署只从固定分支构建**：构建时必须注入真实版本：
   ```bash
   ARTEX_VERSION=$(git rev-parse --short HEAD) \
   ARTEX_REVISION=$(git rev-parse HEAD) \
   docker compose -f docker-compose.yml -f docker-compose.local.yml build artex artex-runner
   ```
   部署后核对面板 `version=` 与构建所用提交一致；纯文档改动不要求重建（但需在提交说明中注明）。
5. **禁止改写历史**：`main` 的镜像重置是唯一允许的强推；`fix/*`、`archive/*` 与已推送的 `local/build-offline` 历史不得强推改写。
6. **数据库与密钥**：升级前必须备份 `pg_dump` + `keys/` + `data/`；迁移只前向执行，回滚 = 恢复 dump + 换回旧镜像（不能只回退镜像）。
7. **凭据不进仓库**：`.env`、`keys/`、token 一律不入库、不出现在提交中。
8. **禁止直接操作远端**：不得在 GitHub 网页上直接编辑 `main`；合并上游请在本地固定分支完成后再推送。

## 4. 标准操作流程

**同步上游并部署：**

```bash
cd /home/ubuntu/ARTEX
git fetch upstream
git checkout local/build-offline
git merge --no-edit upstream/main          # 解决冲突 → 跑相关测试
git push origin local/build-offline
# 构建（带版本号）
ARTEX_VERSION=$(git rev-parse --short HEAD) ARTEX_REVISION=$(git rev-parse HEAD) \
  docker compose -f docker-compose.yml -f docker-compose.local.yml build artex artex-runner
docker compose -f docker-compose.yml -f docker-compose.local.yml --profile build-only \
  build artex-worker artex-egress-proxy
# 重启（约 8 秒停机，无新迁移时）
docker compose -f docker-compose.yml -f docker-compose.local.yml down
docker compose -f docker-compose.yml -f docker-compose.local.yml up -d --no-build
```

**校验 main 镜像一致性：**

```bash
git fetch upstream
test "$(git rev-parse main)" = "$(git rev-parse upstream/main)" && echo "main 与上游一致"
```

**部署后校验：**

```bash
curl -fsS http://127.0.0.1:8787/api/health
docker logs artex-artex-1 2>&1 | grep "backend listening"
docker exec artex-postgres-1 psql -U artex -d artex -tAc "select max(version) from schema_migrations"
```

## 5. 当前状态快照（2026-12-10；本表为写入时状态，纯文档提交不触发重建）

| 分支 | 提交 | 含义 |
|---|---|---|
| `origin/main` | `5967e8f` | = 上游 `BaaRai/main`（0/0） |
| `origin/local/build-offline` | 代码 `547a447` + 后续文档提交（HEAD 以远程为准） | 全部本地修改 + 3 个 fork 修复 + 上游；**部署版本 `547a447`**（文档提交不重建） |
| `origin/archive/fork-main-merge-20261210` | `d374b10` | 历史归档 |
| `origin/fix/webfetch-proxy-hop` 等 3 个 | `a209047` / `e428e8e` / `d804b82` | fork 修复分支 |
| 本地 `main` | `5967e8f` | 跟踪 `upstream/main` |
| 本地 `local/build-offline` | 同远程 HEAD | 跟踪 `origin/local/build-offline`，保持 0/0 |

## 6. 与部署环境的耦合（本机）

- 生产端口：`127.0.0.1:8787`（控制台）、`127.0.0.1:8788`（录制代理），**不得改为 `0.0.0.0`**，远程访问走 SSH 隧道。
- 当前部署使用本地构建镜像（`artex:local` 等）+ `docker-compose.yml` + `docker-compose.local.yml`；`docker-compose.ghcr.yml` 仅用于官方发布镜像。
- 本地构建补丁：`docker-compose.local.yml` 中的 `GOPROXY` / `GITHUB_MIRROR` / npm / PyPI / node 镜像参数；无这些参数时默认走上游地址。
- 已知限制（不要误判为回归）：bbot 模块级依赖未装全；Playwright 浏览器为 0.7.1 的 Chromium 1248/1247；`artex-runner` 显示 `version=dev`（显示问题）。
