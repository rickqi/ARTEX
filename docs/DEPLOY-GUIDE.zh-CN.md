# ARTEX 部署执行手册

> 适用仓库：`git@github.com:rickqi/ARTEX.git`（BaaRai/ARTEX 的 fork）
> 版本基线：镜像 v0.7.1；本手册编写时仓库 HEAD `f2dd691`（含上游 `76f81256`）
> 许可证：AGPL-3.0
> 适用场景：在**第三方/全新 Linux 服务器**上从零克隆、配置、部署、创建任务并运维

---

## 0. 先读：安全与合规前提

ARTEX 是一套**自主渗透测试平台**，会驱动 nmap、nuclei、sqlmap 等工具对目标发起真实的扫描和利用尝试。

- 只允许测试**自有系统、隔离靶场，或已获得书面授权**的资产；授权需覆盖主机、时间窗口和允许的手法。
- 该工具曾被 FBI 以 FLASH 通告点名滥用（原仓库 2026-10-08 被作者下架，本仓库为社区延续版）。不要把控制台暴露到公网。
- 默认只监听 `127.0.0.1`；远程访问用 SSH 隧道，不要直接 `ARTEX_BIND_ADDR=0.0.0.0` 裸奔。
- 平台内置 `keys/secret.key` 用于加密库内密钥，**必须与数据库一起备份**，丢失后所有 API Key/凭证失效。
- 任务一旦创建就开始执行，没有二次确认；创建前把范围、时限、预算、授权都确认好。

---

## 1. 环境要求

| 项目 | 要求 | 检查命令 |
|---|---|---|
| 操作系统 | Linux（Ubuntu 22.04/24.04、Debian 12 推荐）；也支持 WSL2 + Docker Desktop | `uname -a` |
| Docker | Engine 24+ 或 Docker Desktop；需 Compose v2 与 buildx | `docker version`、`docker compose version`、`docker buildx version` |
| 资源 | 建议 ≥4 核 / ≥8 GB 内存 / ≥60 GB 磁盘 | `nproc`、`free -h`、`df -h` |
| 端口 | 8787（控制台）、8788（流量录制代理）**本机空闲**；8789/5432 仅容器内网 | `ss -ltn` |
| 网络出站 | GHCR（`ghcr.io`）、GitHub、PyPI、npm、Debian 源可达；**Docker Hub 在本网络通常不可达**（见 4.1） | `curl -sI https://ghcr.io` |
| 时间 | 主机时钟正确（JWT/审计依赖） | `timedatectl` |

> Docker Desktop 用户：仓库放在 **WSL 的 Linux 文件系统**（如 `/root/ARTEX`）里；放在 `/mnt/c` 下会因权限被强制 777 导致隔离自检失败。

---

## 2. 获取代码

### 2.1 SSH 克隆（推荐）

```bash
# 22 端口不通时，先配置走 443：
cat >> ~/.ssh/config <<'EOF'
Host github.com
  HostName ssh.github.com
  User git
  Port 443
  IdentityFile ~/.ssh/id_ed25519
  IdentitiesOnly yes
EOF
chmod 600 ~/.ssh/config

# 验证 SSH 认证（应显示 Hi <你的账号>!）
ssh -T git@github.com

git clone git@github.com:rickqi/ARTEX.git
cd ARTEX
git log -1 --oneline
```

### 2.2 HTTPS 克隆（备用）

```bash
git clone https://github.com/rickqi/ARTEX.git
```

GitHub 直连不稳定时，克隆可能中途 `early EOF`。重试并用 HTTP/1.1、浅克隆：

```bash
git -c http.version=HTTP/1.1 clone --depth 1 https://github.com/rickqi/ARTEX.git
```

### 2.3 仓库关系

- `origin` 指向你的 fork：`rickqi/ARTEX`
- 上游：`https://github.com/BaaRai/ARTEX.git`（可加为 `upstream`）
- 仓库内自带 `docker-compose.hub-mirror.yml`（本 fork 的提交），用于 Docker Hub 不可达时替换 postgres 镜像源，见 4.1

---

## 3. 配置（`.env`）

```bash
cp .env.example .env
chmod 600 .env
```

### 3.1 必填（不填则 Compose 拒绝启动）

| 变量 | 说明 |
|---|---|
| `POSTGRES_PASSWORD` | 数据库密码；建议随机，如 `openssl rand -hex 24` |
| `ARTEX_RUNNER_TOKEN` | 控制台与 runner 的共享密钥；必须非空，如 `openssl rand -hex 32` |

### 3.2 建议设置

| 变量 | 建议 | 作用 |
|---|---|---|
| `ARTEX_BIND_ADDR` | `127.0.0.1`（默认） | 控制台监听地址；保持回环最安全 |
| `ARTEX_NOISE_PROFILE` | `quiet` | 对目标限速（单主机 2 req/s）；默认 `off` 不限速。注意 Bash 启动的工具（nmap 等）不受此约束 |
| `ARTEX_TASK_BUDGET_TOKENS` | 按需，见 7.4 | 单任务 token 上限；不设=不限 |
| `ARTEX_TASK_BUDGET_TURNS` | 可选 | 单任务轮次上限 |
| `ARTEX_LLM_PRIVATE_ENDPOINTS` | 如 `host.docker.internal:11434` | 放行本地 Ollama 等私网模型端点 |
| `ARTEX_TRUSTED_PROXIES` | 如反代的 CIDR | 只有列出的代理的 X-Forwarded-For 被信任 |

### 3.3 密钥文件

- 首次启动会生成 `keys/jwt.key`、`keys/secret.key`（权限 600）。**不要删除**，并随数据库一起备份。
- `scripts/backup.sh --with-data` 只备份数据库和 `data/`，**不含 `keys/`**，需单独备份 `keys/`。

---

## 4. 部署

### 4.1 方式 A：GHCR 预构建镜像（推荐，最快）

依据：v0.7.1 镜像已在 GHCR 发布（`0.7.1` / `v0.7.1` / `latest`）。

```bash
cd ARTEX
cp .env.example .env          # 填 POSTGRES_PASSWORD 与 ARTEX_RUNNER_TOKEN

# 拉取业务镜像 + 沙箱镜像（build-only 必须显式拉取）
docker compose -f docker-compose.ghcr.yml -f docker-compose.hub-mirror.yml \
  --profile build-only pull

# 启动
docker compose -f docker-compose.ghcr.yml -f docker-compose.hub-mirror.yml up -d
```

**关于 `-f docker-compose.hub-mirror.yml`**：本网络 Docker Hub 不可达，而 postgres 镜像（`postgres:16-alpine@sha256:f2f987…`）来自 Docker Hub。该覆盖文件把 postgres 指向 `public.ecr.aws/docker/library/postgres`（同一 digest，内容有密码学保证）。**Docker Hub 可达的环境可以省略这个 `-f`**。

> 后续所有 compose 命令都要带同一组 `-f` 参数（`ps`/`logs`/`down` 等），否则 Compose 会按默认文件解析、找不到服务或端口。

### 4.2 方式 B：源码构建（能拿到仓库最新代码，含未发版的修复）

```bash
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

注意：

- 两条 build 命令缺一不可；只跑 `up -d --build` 会跳过 `artex-worker`/`artex-egress-proxy`，首个任务报 `No such image: artex-egress-proxy:local`。
- Dockerfile 的 `FROM` 全部指向 Docker Hub 并按 digest 锁定。Docker Hub 不可达时，需把 4 个 `FROM` 改到可达的镜像源（如 `public.ecr.aws/docker/library/...`，保留 digest），否则构建在第一步失败。
- 构建还需要 npm、Go 模块、PyPI（bbot 依赖很大）、GitHub Releases、Playwright 浏览器等，网络差时耗时较长。

### 4.3 方式 C：`install.sh` 一键

```bash
./install.sh    # 选 1) all-Docker
```

脚本会生成 `.env`（含数据库密码和 Runner Token）、先 `build artex artex-runner`、再 `--profile build-only build artex-worker artex-egress-proxy`、最后 `up -d`。仍受 Docker Hub 可达性限制。

### 4.4 Windows / macOS（Docker Desktop）

- 仓库放在 WSL2 的 ext4 文件系统里时，**不需要**叠加文件；放在 `/mnt/c`（Windows 盘）下时必须加 `-f docker-compose.desktop.yml`，否则隔离自检失败、容器无限重启。
- 叠加示例：`docker compose -f docker-compose.yml -f docker-compose.desktop.yml up -d`（GHCR 版同理）。

### 4.5 启动后验证

```bash
docker compose -f docker-compose.ghcr.yml -f docker-compose.hub-mirror.yml ps
# 期望：artex / artex-runner / postgres 均 running，runner 与 postgres healthy

docker compose ... logs --tail 50 artex | grep -iE 'isolation|sandbox|listening|error'
# 期望：isolation self-test passed；ARTEX_SANDBOX=required: connected to artex-runner

curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/api/health   # 200
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/setup       # 200
ss -ltn | grep -E ':8787|:8788'   # 只应看到 127.0.0.1
```

---

## 5. 首次登录

```bash
docker compose ... logs artex | grep "Setup token"
```

1. 浏览器打开 `http://localhost:8787`，自动跳转 `/setup`；
2. 粘贴一次性 Setup Token；
3. 设置管理员密码（至少 12 位）。

**远程访问**（服务器在异地时）：

```bash
ssh -L 8787:127.0.0.1:8787 user@server
# 然后本机访问 http://localhost:8787
```

确需局域网/公网监听时：`.env` 设 `ARTEX_BIND_ADDR=0.0.0.0`，并前置 Nginx/Caddy 做 HTTPS 与认证，反代需关闭 `proxy_buffering`（SSE 实时推送）。

---

## 6. 模型配置（系统 → LLM）

| 字段 | 说明 |
|---|---|
| 名称 | 任意，如 `tokenhub-deepseek` |
| 格式 | `OpenAI`（兼容网关/中转）、`Anthropic`、`Ollama`、`Bedrock gateway` |
| Base URL | OpenAI 格式以 `/v1` 结尾（如 `https://tokenhub.tencentmaas.com/v1`）；Anthropic 格式填主机、不加 `/v1` |
| 模型 | 如 `deepseek-v4.1-flash-1017`；可点刷新从 `/v1/models` 拉取 |
| API Key | 存入 `llm_profiles`，落库前用 `keys/secret.key` 加密 |
| 上下文窗口(K) | **建议 128**。留空按 200K 计；压缩阈值随窗口下降，能显著降低单轮输入 token（上下文增长会推高每轮费用） |
| 最大输出 | 留空=不发送（由服务端默认）；不建议填模型上限 |
| Thinking 开关 / 推理强度 | 推理模型（响应含 `reasoning_content`）通常留“不发送”即可；接口要求时再开 |

多模型轮询：至少 2 个配置 + 系统设置把**执行器并发数设为 ≥2**，任务里勾选“启用执行器多模型轮换”。

---

## 7. 创建任务

入口：任务列表 → 新建任务。

### 7.1 表单必填与校验

| 字段 | 要求 |
|---|---|
| 描述 | 必填。写测试对象、背景、授权依据、时间窗口、应急联系人、约束 |
| 目标 | 必填。**≥80 字节（约 27 个汉字）**，且必须包含 URL / 域名 / IPv4 / `localhost:端口` / 绝对路径之一；只做纯分析的任务可加 `[targetless]` |
| 名称 / 分类 | 可选（分类仅用于筛选归档） |

### 7.2 测试范围（关键）

- 表单里没有直接填目标地址的字段；范围来自**关联企业**名下的资产。
- **必须选择关联企业**：创建时会把企业的范围规则冻结成出口快照（`task_scope_egress`），并让**目标门禁默认开启**。
- 不选企业 → 出口允许列表为空 → Worker 一碰目标就 `CONNECT 403`。
- 企业范围在「资产 → 企业 → 资产范围」维护，每行一条，自动识别域名/IP/CIDR/ICP备案/关键词。
  - 只填授权覆盖的主机（如 `www.cignacmb.com`）；**不要**随手加 `*.example.com`（含全部子域），也不要加 IP/CIDR（CDN/WAF 的 IP 与他人共享）。

### 7.3 门禁与规则

- 目标门禁：选了企业即默认开启；Agent 首次访问目标会出现 `target_fingerprint` 待审批，**在「系统 → 拦截规则 → 审批记录」批准**（会固定解析到的 IP）。
- 若页面顶部出现黄色「需要批准范围」横幅，也点批准（Agent 自行添加的范围条目需操作员确认；下一次命令时代理会按新范围重建）。
- 任务级拦截/允许规则：可选；判定顺序为先“拦截”（含全局），未命中且配置了“允许”时必须命中才放行。

### 7.4 时间与预算

| 设置 | 说明 |
|---|---|
| 任务超时（分钟） | **必须填**。空=不限时。到点进入优雅收尾，终态 `timeout`。种子运行上限 = 任务超时/5（上限 20 分钟） |
| Token 预算 | `.env` 的 `ARTEX_TASK_BUDGET_TOKENS`；按任务内规划+Worker 轮次计。预算不够下一轮时会强制收尾，终态同为 `timeout` 但 `end_reason=budget` |
| 心跳 | 默认 10 分钟，最小 10 |
| 种子意图 | 勾选后创建即派发首个 Worker，不等规划器第一轮 |

### 7.5 流量证据

要“漏洞绑定原始请求/响应、HTTP 目标可结案”，需开启：

- `traffic_capture=true`（流量录制，默认开）
- **`agent_traffic_binding=true`**（系统设置 → “Agent 自动绑定流量”，默认关）——不开时规划器无法把漏洞绑定到流量，HTTP 目标无法闭环。

---

## 8. 运行监控

```bash
C="docker compose -f docker-compose.ghcr.yml -f docker-compose.hub-mirror.yml"

$C ps                                   # 服务状态
$C logs -f artex-runner                 # runner：容器拉起、exec
$C logs --tail 200 artex                # 面板：任务/规划/预算/门禁
docker ps | grep -E 'artex-(worker|egress)'   # 每任务沙箱容器
```

关注点：

- Worker/出口代理容器是否随任务创建（`artex-worker-N`、`artex-egress-N`）；
- 预算日志：`[budget] task N ... remaining ...`；`cannot afford another planner+worker cycle` 即即将收尾；
- 审批：`intercept_pending` 里的 `target_fingerprint`、`Bash` 记录（人工/系统/规则三种决定方）；
- token 曲线：单次输入随对话增长，接近配置的上下文窗口时应触发压缩（日志出现 `compactor` 调用 / `digest` 节点）；
- 漏洞：`Findings` 页；状态 `pending/unverified` 的条目需复测（Retest）或绑定流量后才能视为确认。

---

## 9. 运维

### 9.1 备份

```bash
scripts/backup.sh --with-data --keep 30     # 数据库 + data/
cp -a keys /path/to/secure/backup/keys-$(date +%F)   # 必须单独备份
```

### 9.2 升级

- 源码部署：`./update.sh`（会同步代码并重建镜像，含沙箱镜像）。
- 镜像部署：改 `ARTEX_IMAGE_TAG` 后 `pull` + `up -d`；数据库迁移在启动时自动执行。
- 注意镜像版本与仓库代码可能不一致（例如 0.7.1 镜像不含 12 月后的修复）。

### 9.3 清理任务残留

任务终结后 runner 可能留下容器/网络（删除网络时会报 `has active endpoints`）：

```bash
docker rm -f artex-worker-N artex-egress-N
docker network rm artex-task-N
```

容器是 `restart: unless-stopped`，会随 Docker 启动自动拉起，直到执行 `down`。

### 9.4 停止

```bash
$C down        # 停止（保留数据卷）
$C down -v     # 停止并删除数据卷（会丢数据库）
```

---

## 10. 故障排查

| 现象 | 原因 | 处理 |
|---|---|---|
| `required variable ARTEX_RUNNER_TOKEN is missing a value` | `.env` 未设置 Runner Token | 生成 `openssl rand -hex 32` 写入 |
| 首个任务报 `No such image: artex-egress-proxy:local` | 没构建/拉取 build-only 镜像 | `--profile build-only build`（或 `pull`） |
| Worker 出口 `CONNECT 403`，代理日志 `domains=0` | 任务没关联企业，或 Agent 加的范围未批准 | 关联企业创建；或批准黄色范围横幅 |
| `artex` 容器反复重启，日志 `self-test failed` | Docker Desktop 下仓库在 `/mnt/c` | 移到 WSL 原生路径；或叠加 `docker-compose.desktop.yml` |
| 任务暂停，UI 报 `only a paused task can be resumed` | 0.7.1 的已知缺陷：运行截止落在 exec 中时被误判为 runner 故障，暂停未落库 | `update tasks set paused=true, paused_at=now() where id=N;` 后重启面板，再点恢复；根治需新版本 |
| 任务终态 `timeout` + `end_reason=budget` | token 预算耗尽 | 提高 `ARTEX_TASK_BUDGET_TOKENS` 并重建面板 |
| 复活报 `run budget is exhausted` | 历史已花 ≥ 预算（复活会从 `llm_usage` 恢复花费） | 预算必须高于历史花费；提高后重启面板再复活 |
| 每轮很快烧掉大量 token | 上下文无限增长（窗口未配置，默认 200K 才压缩） | 模型配置「上下文窗口(K)」设 128；降低并行 Worker 数 |
| 漏洞一直 `unverified`、HTTP 目标无法结案 | `agent_traffic_binding` 关闭 | 系统设置开启“Agent 自动绑定流量” |
| Docker Hub 超时、拉取 postgres 失败 | 网络受限 | 使用 `-f docker-compose.hub-mirror.yml`（ECR 镜像源）或配置 registry mirror |
| 删除任务报 `remove network ... has active endpoints` | Worker 仍挂在任务网络上 | 先停任务/删容器，再删网络 |
| 控制台登录后又掉线 | 面板重建/重启导致会话失效（JWT 由 `keys/jwt.key` 维持） | 确认 `keys/` 持久化；重新登录 |

---

## 11. 附录

### 11.1 端口

| 端口 | 用途 | 暴露范围 |
|---|---|---|
| 8787 | Web 控制台 | 默认 `127.0.0.1` |
| 8788 | MITM 流量录制代理 | 默认 `127.0.0.1` |
| 8789 | runner 内部 API | 仅 `runner-net` 内网 |
| 5432 | PostgreSQL | 仅容器网络 |
| 3128 / 1080 | 每任务出口代理 HTTP/SOCKS5 | 仅任务网络 |

### 11.2 常用环境变量

`POSTGRES_PASSWORD`、`ARTEX_RUNNER_TOKEN`、`ARTEX_BIND_ADDR`、`ARTEX_SANDBOX`（默认 required）、`ARTEX_NOISE_PROFILE`、`ARTEX_TARGET_USER_AGENT`、`ARTEX_TASK_BUDGET_TOKENS`、`ARTEX_TASK_BUDGET_TURNS`、`ARTEX_INTENT_BUDGET_TOKENS`、`ARTEX_INTENT_BUDGET_TURNS`、`ARTEX_LLM_PRIVATE_ENDPOINTS`、`ARTEX_SECRET_KEY`、`ARTEX_TRUSTED_PROXIES`、`ARTEX_UPDATE_CHECK`、`ARTEX_DOCKER_SOCK`、`ARTEX_TASK_DNS`、`ARTEX_DNS_RESOLVERS`、`ARTEX_GHIDRA_URL`。

### 11.3 目录与文件

```
ARTEX/
├── .env                     # 本地配置（git 忽略，权限 600）
├── docker-compose.yml       # 源码构建编排
├── docker-compose.ghcr.yml  # 预构建镜像编排
├── docker-compose.desktop.yml      # Docker Desktop 叠加（仅当仓库在 /mnt/c）
├── docker-compose.hub-mirror.yml   # 本 fork 新增：postgres 走 ECR 镜像源
├── docker-compose.egress.yml       # 可选：网络层出口白名单（需 NET_ADMIN，仅 Linux）
├── docker-compose.ghidra.yml       # 可选：Ghidra 静态分析 sidecar
├── data/                    # 运行时数据（git 忽略）
├── keys/                    # jwt.key、secret.key（git 忽略，务必备份）
├── scripts/backup.sh        # 备份（--with-data）
└── update.sh                # 升级
```

### 11.4 镜像与 digest（v0.7.1，多架构索引）

| 镜像 | digest |
|---|---|
| `ghcr.io/baarai/artex:0.7.1` | `sha256:4ff590c3234af26bfcfe0854456c5a99f19d66b81ba3c8853b3282a41f69c436` |
| `ghcr.io/baarai/artex-runner:0.7.1` | `sha256:2f5739db0e483ecbe79a38ab430e47a271619a76766f26e943ccbe1f8527a3dc` |
| `ghcr.io/baarai/artex-worker:0.7.1` | `sha256:bceb73b46e20b1b9ba3b379b5228beb4f9be76a203e8a56eb2b55f71fb6481c3` |
| `ghcr.io/baarai/artex-egress-proxy:0.7.1` | `sha256:f8b9e12604f5842974c0bd03139abe4513c8f26b2353be64ab94679dc1af881f` |
| `postgres:16-alpine`（编排锁定） | `sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d` |

### 11.5 快速命令卡

```bash
C="docker compose -f docker-compose.ghcr.yml -f docker-compose.hub-mirror.yml"

$C ps
$C logs --tail 200 artex
$C logs --tail 50 artex-runner
$C up -d
$C down
docker ps | grep -E 'artex-(worker|egress)'
docker rm -f artex-worker-N artex-egress-N && docker network rm artex-task-N
```
