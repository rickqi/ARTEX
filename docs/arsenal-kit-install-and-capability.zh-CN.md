# ARTEX Skill 套件安装说明与能力增强分析

> 依据文章：<https://mp.weixin.qq.com/s/IXKybl2Usuel5LkpigAxqg>  
> 套件：`JoasASantos/artex-arsenal-kit` v1.2.0（MIT）  
> 本机路径：`/root/artex-arsenal-kit`  
> 目标项目：`/root/ARTEX`（fork main `b04f3b4b`，基线 v0.7.2 + 本地补丁）
> 执行日期：2026-12-26（UTC）

---

## 1. 套件概况

| 项目 | 内容 |
|---|---|
| 技能 | 29 个（595 个文件，约 3.7 MB，含 references 参考库） |
| 自定义工具 | 29 个 Python 脚本工具（HTTP/TLS/JWT/CORS/SSTI/SSRF/CVE/秘密扫描等） |
| MCP 预设 | 12 个（neurosploit、rea、IDA、Ghidra、radare2、Binary Ninja、Frida、Burp、Metasploit、C2、redirector、HTTP 模板） |
| 拦截规则 | 6 条 `[arsenal]` 全局规则（第三方代码下载、远程 shell 管道、密钥/DSN 访问、诱饵工件等） |
| 环境 profile | `balanced` / `stealth` / `lab` / `opsec` |
| 额外内容 | C2 适配器、重定向器/隧道、诱饵/蜜罐检测 |
| 安装方式 | 技能文件复制（离线）+ ARTEX HTTP API 同步（工具/MCP/规则/可见性） |

套件目标版本：ARTEX v0.7.2 / commit `9c5069c6`。本项目基线为 v0.7.2（`1418228`），同代兼容。

---

## 2. 兼容性验证

| 组件 | 本项目 | 结论 |
|---|---|---|
| Skill 格式 | agentskills.io：`name` / `description` / `mcps`，支持 `references/` | 兼容 |
| `${SKILL_DIR}` 变量 | Norma v0.4.14 `skill/skill.go:133` 替换为技能绝对路径 | 已验证支持 |
| Skills 目录 | `./skills` 绑定挂载到 `/app/skills` | 复制即生效 |
| 自定义工具 API | `POST /api/tools/custom`，字段 `key/description/schema/agents/enabled/kind/deferred/exec` | 与套件 JSON 一致 |
| MCP API | `POST /api/mcp` | 一致 |
| 拦截规则 API | `POST /api/intercept/rules` | 一致 |
| 可见性 | `agent_skill_visibility` + `/api/agents/{key}/visibility` | 一致 |
| 现有技能 | 14 个 | 29 个新增，0 冲突、0 覆盖 |
| 安装器校验 | `kit valid: 29 skills, 29 custom tools, 12 MCP presets, 6 rules, 4 env profiles` | 通过 |

---

## 3. 已执行内容（Phase 1 + 选择性可见性）

### 3.1 备份

```text
/root/artex-backups/skills-before-arsenal-20261225-2353
```

### 3.2 技能安装（仅文件，不动 .env / API）

```bash
cd /root/artex-arsenal-kit
./install.sh --artex-dir /root/ARTEX \
  --no-env --no-tools --no-mcp --no-rules --no-visibility
```

结果：

```text
[*] skills: 29 installed, 0 replaced, 0 skipped
[+] installation complete
```

### 3.3 技能可见性（选择性开启）

通过 `PUT /api/agents/{key}/visibility` 合并现有可见性，未移除任何原技能。

| Agent | 安装前 | 安装后 | 新增 |
|---|---:|---:|---|
| worker | 2 | 9 | pentest-web-methodology、web-exploitation、web-payloads-advanced、cve-research-fingerprint、recon-oneliners、vulnerability-playbooks、decoy-honeypot-detection |
| pentest | 3 | 10 | 同上 7 个 |
| planner | 0 | 3 | end-to-end-pentest、vulnerability-playbooks、pentest-web-methodology |
| goals | 0 | 2 | end-to-end-pentest、vulnerability-playbooks |
| mainagent | 0 | 2 | end-to-end-pentest、pentest-web-methodology |
| reporter | 1 | 2 | vulnerability-playbooks |
| retester | 0 | 2 | web-exploitation、vulnerability-playbooks |
| auto | 3 | 3 | 未改动 |

未开启：AD 6 个、mobile 2 个、internal-network、cloud/container、C2、redirector、post-exploitation、stealth、ai-redteam、red-team-operations、exploit-development。

### 3.4 Worker 镜像更新（关键修复）

发现：面板与技能的 `${SKILL_DIR}` 都指向 `/app/skills`，但 worker 容器镜像中的技能是**构建时快照**（旧 14 个），导致新增技能的 references 在 worker 内不存在。

验证：

```text
artex-worker-25 容器内 /app/skills = 14（旧）
面板 /app/skills = 43（新）
```

修复（不重编译，不联网）：

```dockerfile
FROM artex-worker:local
COPY skills/ /app/skills/
```

```text
新镜像：artex-worker:local
旧镜像备份 tag：artex-worker:pre-arsenal-skills
结果：/app/skills = 43，references 可被 uid 10001 读取
```

> 说明：不能使用 `RUN chmod`（BuildKit 下对 COPY 文件 chmod 返回 EPERM），源文件权限 644/755 已满足读取需要。

---

## 4. 三项验证结果

### 4.1 `/api/skills` 数量与 frontmatter

```text
GET /api/skills → HTTP 200
技能总数：43（14 原有 + 29 新增）
29 个套件技能全部存在
空 description：0
frontmatter 解析失败：0
面板日志 "frontmatter did not parse"：0
```

### 4.2 Skill 工具加载与 references 读取（任务 26）

任务：

```text
id：26
名称：Skill 加载验证 v2（targetless 临时）：worker 镜像已含 43 skills
状态：done
first_run：2026-12-25 23:57:51 UTC
completed：2026-12-25 23:58:19 UTC
```

结果：

```text
goal 2620 met：Skill 工具成功加载 pentest-web-methodology
goal 2621 met：成功读取 /app/skills/pentest-web-methodology/references/pentest-web-full-en.md
               首行标题 = "# COMPLETE FINAL PROMPT - TECHNICAL RIGOR + CONTEXTUAL INTELLIGENCE"
goal 2622 met：record_fact 记录三项事实（2625/2626/2627）
```

过程证据：worker 通过 Bash 读取成功；file 工具（LS/Read）仍被限制在任务工作目录，属预期安全边界。

> 首次验证任务 25 失败并已删除，原因正是 worker 镜像 skills 快照过旧；该问题已通过 3.4 修复。

### 4.3 现有任务、scope、证据门禁不受影响

```text
任务 15   done   goals: 7 met + 1 abandoned   findings: 7   scope: 14
任务 20   done   goals: 4 met                  findings: -   scope: 14
任务 21   done   goals: 7 met                  findings: 9   scope: 12
任务 23   done   goals: 14 met                 findings: 10  scope: 14
```

```text
.env            未修改（mtime 仍为 2026-12-16 00:01，无 arsenal 标记）
MCP             仍为 2 个（ScopeSentry、browser）
[arsenal] 规则  0 条
套件自定义工具  0 个（http_probe/cors_check/nmap_scan 等均未写入）
finding-evidence 仍对 worker/pentest/reporter 可见
target_gate     现有任务保持开启，scope 行数未变化
```

仅新增：

```text
skills/ 下 29 个目录
.artex-arsenal-kit.json（安装状态文件）
agent_skill_visibility 中新增的 14 条可选技能绑定
worker 镜像 artex-worker:local（新）/ artex-worker:pre-arsenal-skills（旧）
临时验证任务 26（done）
```

---

## 5. 如何继续增强能力（建议路线）

### 5.1 自定义工具（Phase 3，按需）

只同步工具，不动技能/环境/MCP/规则：

```bash
cd /root/artex-arsenal-kit
./install.sh --artex-dir /root/ARTEX --token "$ARTEX_TOKEN" \
  --no-env --no-skills --no-mcp --no-rules --no-visibility
```

优先启用低风险、纯 Python/HTTP：

```text
http_probe, cors_check, jwt_decode, open_redirect_check,
dns_lookup, robots_sitemap, graphql_introspect, ssti_probe,
secret_scan, httpx_probe, payload_encode, hash_identify
```

暂缓（重扫描类，需单独控速/控范围）：

```text
nmap_scan, ffuf_fuzz, nuclei_scan, sqlmap_test
```

依赖核对：

```text
面板容器：python3、curl、openssl、jq、nuclei、sqlmap、httpx、nmap、ffuf 均有
worker 容器：python3、curl、openssl、jq、nmap、ffuf；缺 nuclei/sqlmap/httpx
```

启用后先用一个任务测试 `http_probe`，确认工具执行位置与依赖。

### 5.2 MCP 预设（Phase 4）

```text
当前限制：runner 没有 administrator runtime profile，stdio MCP 不可用
可用：HTTP MCP / relay 模板
不可用/无意义：IDA、Ghidra、radare2、Frida、Burp、Metasploit、C2（缺二进制或越权）
```

建议只加 HTTP 型 MCP；等 runner profile 配好后再评估 stdio。

### 5.3 拦截规则（Phase 5）

`rules/arsenal-intercept-rules.json` 方向合理（第三方代码、远程 shell、密钥/DSN、诱饵），但会新增全局拦截面。建议：

1. 逐条审阅；
2. 在测试任务中验证不误伤正常侦察；
3. 再通过 `/api/intercept/rules` 启用。

### 5.4 环境 profile

```text
balanced / lab：可用（注意会改 UA、noise、UPDATE_CHECK、SHARED_BROWSER 等）
stealth / opsec：涉及指纹控制，生产取证任务不建议
```

本项目 `.env` 已有 600M 预算、quiet/egress 等设置，建议保持 `--no-env`，仅手工挑选需要的键。

### 5.0 Phase 3 已执行：12 个低风险自定义工具

同步方式：逐个 `POST /api/tools/custom`（不使用套件全量安装器，避免一次写入 29 个工具）。

已写入：

```text
cors_check, dns_lookup, graphql_introspect, hash_identify,
http_probe, httpx_probe, jwt_decode, open_redirect_check,
payload_encode, robots_sitemap, secret_scan, ssti_probe
```

当前状态：

```text
tools 表 system=false：12
全部 kind=script、enabled=true、deferred=true
未写入 nmap_scan / ffuf_fuzz / nuclei_scan / sqlmap_test
```

运行验证（任务 27，targetless）：

```text
任务 27：done（约 24 秒）
worker 通过 ExecuteExtraTool 调用 hash_identify
参数：hash=5d41402abc4b2a76b9719d911017c592
输出：candidates: MD5, NTLM, MD4（32 位十六进制，候选存在歧义）
fact 2631：confirmed；goal 2629：met
未访问任何外部网络目标
```

说明：

- `/api/tools/custom/test` 对 script 工具会要求真实沙箱上下文，单独调用会报
  `missing sandbox execution context`；因此用 targetless 任务做冒烟测试。
- 自定义工具执行位置为 worker 沙箱；纯 Python/标准库工具工作正常。

### 5.5 技能与代理分配（当前已落地）

```text
planner/goals：方法论 + 漏洞剧本 + 端到端
worker/pentest：Web 方法论、Web 利用、高级 payload、CVE 指纹、侦察单行、漏洞剧本、诱饵检测
mainagent：端到端 + Web 方法论
reporter：漏洞剧本 + finding-evidence
retester：Web 利用 + 漏洞剧本
```

后续可按任务类型临时开启 AD / mobile / cloud / code-audit，不必全量常开。

---

## 6. 风险与注意事项

1. **第三方 Skills 是提示词供应链**  
   已扫描：无 `curl|bash` 实操作、无凭据外传指令；references 中 `.env` / `id_rsa` 等为秘密扫描场景说明。  
   仍建议只开启审核过的技能子集，并保持 scope/target gate/evidence 门禁为最终权威。

2. **Worker 镜像现在包含全部 43 个技能**  
   包括 C2、stealth、AD、post-exploitation 文本；虽然未对代理开启可见性，但 Bash 在 `/app/skills` 可读。  
   如要更严格，可只把当前启用子集烘进 worker 镜像。

3. **未安装工具/MCP/规则/环境 profile**  
   当前只有技能与可见性生效；API 写操作需要 operator JWT，建议使用短期 token。

4. **临时验证任务 26**  
   已完成，可直接删除；任务 25 已删除。

5. **版本与升级**  
   套件目标 v0.7.2；若后续合并上游 0.7.3-dev，需要重新检查技能加载与工具 API 兼容性。

---

## 7. 回滚

```text
技能：
  cp -a /root/artex-backups/skills-before-arsenal-20261225-2353/. /root/ARTEX/skills/
  或 python3 scripts/artex_kit.py uninstall --artex-dir /root/ARTEX

Worker 镜像：
  docker tag artex-worker:pre-arsenal-skills artex-worker:local

可见性：
  通过 UI 或 PUT /api/agents/{key}/visibility 移除套件技能名

验证任务：
  DELETE /api/tasks/26

状态文件：
  /root/ARTEX/.artex-arsenal-kit.json
```

---

## 8. 结论

```text
Phase 1（29 个 skills）已完成并验证
选择性可见性已生效
worker 镜像技能快照问题已发现并修复
Phase 3：12 个低风险自定义工具已写入并通过 targetless 冒烟测试
现有任务、scope、证据门禁、.env、MCP、全局规则均未被改动

技能已提交并推送到 fork：
  3d7b5876 feat(skills): install artex-arsenal-kit v1.2.0 skills
  597 files, +55,349

当前可直接使用：
  43 个技能（14 原有 + 29 套件）
  12 个自定义工具（script / deferred）
  worker 镜像 /app/skills = 43

尚未启用：
  其余 17 个套件工具（nmap/ffuf/nuclei/sqlmap 等重扫描类）
  12 个 MCP 预设、6 条 [arsenal] 规则、4 套 env profile
```

如需继续，下一阶段可评估 HTTP 型 MCP 模板，或按任务类型启用 AD/移动/云技能。

