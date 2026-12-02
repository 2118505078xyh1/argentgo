# AGENTS.md

本仓库中 AI agent 的工作指南。

## 这是什么

`argentgo` 是一个个人编码 agent harness：流式输出模型回复、运行工具、追加到 JSONL 会话，循环往复。目标是**把 harness 这一层做到最强**，而不是复刻某个既有产品——四大底座优先于功能条数：A) 事件溯源 + 投影的单一事实源；B) 无状态可恢复的执行循环；C) 能力接缝 + 可逆注册；D) 分层配置 + 信任门 + 安全链。

**单一内核，一个前端 + 三种传输。** `internal/` 的引擎与界面无关；`internal/tui`（全屏终端）是唯一受支持的前端，`--rpc` / `--serve` / `acp`（JSONL / HTTP+SSE / ACP）是无头传输，供外部集成使用。它们都只是同一事件流的不同投影。前端不得反向定义内核语义——去掉前端，内核仍须完整可用。

**协议对齐。** OpenAI chat completions、OpenAI Responses、Anthropic Messages。协议细节只存在于 `internal/llm`，怪癖不得渗进 agent 循环。

**两条先于任何功能的约束。** 全仓库只用标准库、不使用 cgo（`GOOS=linux go build ./...` 必须通过，`go.mod` 不得出现任何 `require`）；单二进制分发，UI 文案 zh-CN / en-US 经 `go:embed` 打进二进制。

已冻结的 Rust 项目 `argent`（v0.4.0，GitHub 已归档）是**参考实现而非上限**：它验证过的行为要保留，它没做到的按 `docs/AGENT_HARNESS_FEATURE_CATALOG.md` 第 17 节的优先级补齐，不复刻它的架构包袱。

**"最强"用可验证的不变量判定，不用功能清单判定：** 同一事件日志能重放出确定的上下文；进程崩溃后能从 WAL 恢复到同一状态；任何破坏性副作用都经过策略 → 审批 → 审计；任一前端挂掉不影响内核；任一能力可以只靠 MCP / skill / hook 加进来而不改内核。做不到这五条，功能再多也不算最强。

## 工具链

Go 1.27。宿主系统为 Windows，使用 PowerShell。工具链位于：

```powershell
$env:Path = "$env:USERPROFILE\.tools\go\go\bin;$env:Path"
```

```powershell
go build -trimpath -ldflags '-s -w' -o argentgo.exe ./cmd/argent   # binary (trimmed, matches release)
go test ./...                            # all packages
go test ./internal/agent -run TestName   # one test
go test -bench . -benchtime=10x ./...    # benchmark smoke: assertions must pass
go vet ./...                             # vet everything
gofmt -l .                               # must print nothing
```

基准测试也是测试：其断言在 `go test` 下运行，所以即使 CI 从不计时，过时的断言也会让构建失败。只要改动 session/agent/tools 的热路径，就跑一遍 smoke 测试。

**验证频率分层**（机器 24 核，避免每轮都跑慢门禁）：
- **每轮必跑（快）**：`gofmt -l .`（必须空）、`go vet ./...`、`go test -p 4 ./... -count=1`。`-p 4` 是标准并行度；这几步能抓绝大多数回归。
- **只在发版门禁跑（慢）**：`go test -race ./...`、`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...`。日常迭代一律不跑慢验证——race 插桩后 3-5 分钟，收益不抵耗时；它们只作为发版前的全量把关。
- **接线改动（改 tracked 接线点）时**：若怀疑并发回归，可临时单独 race 受影响包（如 `go test -race ./internal/agent`），但非必须。
- **假失败判定**：全量 test 偶发红（同秒时间戳排序、hook shell 超时）先单独重跑 3 次；全绿即假失败，稳定红才是真回归。仅在确认假失败时临时降低 `-p`。

> **前端方向（最终，用户 2026-11-27 指令）**：`internal/tui` 是唯一受支持的前端。
> MyGo 原生桌面前端已冻结到 `frozen-native/`（独立 module，不参与构建、不再维护），
> 理由是两套渲染模型零复用导致每个 UI 决策要做两遍，且它是唯一引入第三方依赖的地方。
> 冻结后 `go.mod` 回到零 `require`。详见 `frozen-native/FROZEN.md`。
> 历史决策链（Flutter 2026-11-24 → MyGo 2026-11-25 → 冻结 2026-11-27）不再作为方向依据。

## 目录布局

按**依赖方向从下往上**排列：下面的包永远不 import 上面的包。这张图就是架构，改动它等于改架构，要同步 archguard。

```text
cmd/argent          entry point; builds the App and calls cli.RunWith

── 装配与入口 ──────────────────────────────────────────────
internal/app        the only package that wires everything together
internal/cli        flags, subcommand dispatch, transports invocation

── 传输层与前端（同一事件流的不同投影）──────────────────────
internal/server     --serve (HTTP/SSE), --rpc, acp（无头传输，非前端）
internal/tui        full-screen terminal UI（唯一受支持的前端）
frozen-native/      已冻结的 MyGo 桌面前端（独立 module，不参与构建）

── 内核循环（无状态、可恢复、与前端无关）──────────────────
internal/agent      model/tool loop: budget, trimming, dedupe, steering, subagents
internal/llm        wire protocols (chat, anthropic, responses) + retry
internal/provider   provider templates

── 上下文组装 ────────────────────────────────────────────
internal/memory     AGENTS.md/CLAUDE.md injection
internal/skills     SKILL.md discovery, progressive disclosure
internal/commands   markdown slash commands
internal/i18n       zh-CN/en-US strings (go:embed)

── 工具与执行 ────────────────────────────────────────────
internal/tools      registry + built-in tools (fs, shell, search, todo, patch)
internal/pluginapi  pure type contracts (Tool/Approver/Recorder) — 零依赖底座
internal/bash       built-in bash (shell engine + coreutils + persistent sessions) + powershell
internal/pty        ConPTY / unix pty
internal/proc       process spawn/kill trees, timeouts
internal/jobs       background job registry

── 安全链（策略 → 审批 → 审计）─────────────────────────
internal/security   policy, approvals, sandbox modes, audit log

── 状态与持久化 ──────────────────────────────────────────
internal/session    JSONL session tree, resume, fork, compaction
internal/config     layered config + profiles

── 扩展面 ────────────────────────────────────────────────
internal/mcp        MCP client (stdio, HTTP/SSE)
internal/hooks      hook documents, SHA-256 trust, dispatch
internal/plugins    plugin manifest discovery/install

── 集成与外围能力 ────────────────────────────────────────
internal/lsp        LSP client (diagnostics, definition, hover)
internal/automation cron scheduler + daemon
internal/workflow   scripted multi-step tasks
internal/auth       PKCE / device-code login, token store
internal/update     GitHub release check + self-update
internal/eval       scenario runner (evals/core.json)
```

分层不是审美：它决定了**哪些能力可以被单独测试、被单独替换、被单独信任**。任何一个内核包只要 import 了前端或装配包，这套分层就失效了，archguard 会红。

## 依赖规则

- **全仓库只用标准库。** `go.mod` 不得出现任何 `require`。唯一的第三方依赖 `github.com/egoist/mygo` 随原生前端一起冻结在 `frozen-native/`——那是一个独立 module（自带 `go.mod`），不参与主模块的依赖图。不要把它的依赖搬回主模块。
- **不使用 cgo。** 所有代码都必须能用 `GOOS=linux go build ./...` 交叉编译。
- **一个前端。** `internal/tui` 是唯一受支持的前端。不要再新建 GUI 前端：两套渲染模型意味着零复用，每个 UI 决策要做两遍（冻结 native 的直接教训，见 `frozen-native/FROZEN.md`）。要 GUI 就让 TUI 的渲染层可替换，而不是再写一个前端。
- Go 工具：`internal/app` 是唯一允许 import 全部包的包。库包可以 import `internal/llm` 和标准库；其余依赖一律通过参数注入接口（`ToolRunner`、`Approver`、`Recorder`、`Chatter`）。
- provider 的协议细节只放在 `internal/llm`，不要把协议怪癖带进 agent 循环。
- `internal/tools` 永不 import `internal/agent`。
- **内核不得 import 前端。** `internal/{agent,llm,tools,session,security,config,...}` 不得 import `internal/{tui,server,app,cli}`，也不得引用 `frozen-native/`。事件从内核往外流，控制从外往内核走，只有单向。新增事件一律先在内核定义类型，前端只做投影。
- **前端不得定义内核语义。** 如果某个行为只在 TUI 里成立、RPC 做不到，那它就是 bug 而不是特性。判断方法：删掉这个前端，行为是否仍完整？
- **副作用必须走安全链且只走一条。** 读写的实际落地统一经由执行层（超时、输出上限、并发锁、路径边界），不要在工具实现里各写一套。两条写路径 = 两种逃逸方式。
- **依赖解环：类型归属与依赖注入分离。** 当两个包需要互相引用（如 `tools` 要 import `shell` 注册工具、`shell` 又需要工具契约与 helper）时：①把纯类型契约（如 `Tool` 接口，仅依赖 context/json）下沉到零依赖低层包（`internal/pluginapi`），上层用类型别名（`type Tool = pluginapi.Tool`）复用，实现文件零改动；②helper（超时钳制、输出上限、作业注册表等）与其 context key 必须与使用方同包，或下沉到单一低层包，由另一方**显式参数/构造子注入**——切勿让两个包各自复制 context key（`context.WithValue` 靠类型身份匹配，跨包复制读不到值），也不要让低层包反向 import 上层包形成 import 环（archguard 既查分层规则、也用三色 DFS 检测模块内 import 环；`go build` 仍为最终把关）。

## 组织方式与范式

三种范式在这里各司其职；不要强求一种范式去做另一种的工作。

- **模块是包，不是文件。** 模块边界是 `internal/<pkg>` 和上面的依赖规则——把一个大文件拆成多个 `foo_*.go` 只是包内整理，不会改变模块图。按职责（"改一个行为要动几个文件？"）来划分文件边界，而不是按行数。
- **Go 里的 OOP 是组合 + 接口，不是类或继承。** 结构体持有状态，方法操作状态。依赖在调用点注入的小接口（`ToolRunner`、`Approver`、`Recorder`、`Chatter`）；接口定义在消费方，而不是提供方。通过嵌入/组合来复用——这里没有继承，硬造一套继承只会产生僵化的层级。
- **函数式风格用于流式处理和策略注入，不是到处都用。** 一等函数与闭包适合做回调（`onText`、`Emit`、`Compactor`、`RecorderFunc`、惰性 `sync.Once`），也适合在不耦合实现的前提下传入策略。普通的转换就用直白的循环和显式状态：Go 没有丰富的泛型高阶集合标准库，硬套 map/filter/reduce 只会损害可读性。不要为了几个函数式辅助方法就引入依赖。
- **新能力的落地层级（用户 2026-11-21，按优先级尝试）**：① **MCP server**（外部进程）能做的优先——零核心改动、可复用；② **skill / hook / slash command**（纯文本）能做的次选——随时可改，无需改核心；③ **写进核心**仅当它需要深度集成（如 LSP、checkpoint 树）或性能敏感（如流读取 IdleTimeout）时才值得。不要默认往核心加原语+接线——先问前两层能否做。这条约束的核心是保持内核精简、把可外置的能力外置。
- **默认化原则（用户 2026-11-23，覆盖旧的「opt-in 默认关闭、默认路径逐字节不变」约束）**：凡改善体验的新功能一律**默认开启**，参数取调优后的最优值，用户零选择；环境变量仅留作 `=0` 紧急回退，**不新增纯开关类 opt-in**，也不把开关写进用户文档让人觉得「得先配才能用」。涉及外部服务、凭据或协议兼容等确有代价的能力，仍需单独评审默认值。历史遗留的 opt-in 按 `todolist.md` 文末「参数归位」分批默认化。

## 什么算更强（投入优先级）

“最强 harness”不是功能最多，而是**地基最深**。按“地基依赖顺序 + 返工成本”排序，上一项没做完就做下一项等于白做：

1. **事件溯源 + 投影底座**。append-only 日志、tagged union、ignorable 解码、原子投影。会话、恢复、遥测、fork、eval 回放全部长在它上面。这是唯一返工代价最高的东西。
2. **无状态可恢复循环 + inbox 分离 + claim**。每步重载历史、幂等投递、崩溃后可恢复、有背压。与 1 共同构成“可恢复执行”这一核心。
3. **能力接缝 + 可逆注册 + 依赖注入拓扑**。三角色 seam（契约/实现/装配）、disposer、显式注入。它决定后面所有功能能不能“只加不改”。
4. **分层配置 + provenance + 项目信任门**。每个生效值能答出“它从哪来”；未信任仓库不加载其资源。
5. **安全链与最小权限**。策略 → 审批 → 审计、沙箱三模式、脱敏先于持久化、不可信标记。事后补代价极大，本项目护城河在此。
6. **测试纪律**。golden 字节锁定、契约测试、benchmark 即测试。与 1/2 同步建，否则事件语义无法锁住。
7. **可观测性**。结构化日志、错误分类、诊断命令——挂在上面的事件流上成本最低。
8. **性能原语**。增量投影、cache stamp、context 取消、并发 worker、超时预算。接口随 1/2 定，实现可后置。
9. **多前端**。内核稳定后再铺；之前铺一个就多一个要返工的投影。

判断一个新功能该不该做，按顺序问四个问题，任一为“是”就继续，全为“否”就不做：

- 它能不能只靠 **MCP server** 实现？
- 能不能只靠 **skill / hook / slash command**（纯文本）实现？
- 它是否需要**深度集成**（LSP、checkpoint 树、AST）或**性能敏感**（流读取、增量索引）？
- 它能不能用**可验证的不变量**描述？（写不出不变量 = 还没想清楚 = 先不做）

反向信号（出现即停手重想）：只能在前端验证；需要复制 context key；需要新增 opt-in 开关；需要低层反 import 上层；需要为“理论上的并发边缘”扩复杂度。

## 隐私与数据卫生（硬规则）

用户 2026-11-24 明确要求，并因一次误删事故再次强调。仓库是公开的，以下内容**绝不写进任何文件**（源码、注释、文档、测试、脚本、示例、issue 文本）：

- **密钥与凭据**：API key、access token、密码、私钥、cookie、`.env` 内容。
- **个人信息**：真实姓名、真实邮箱、手机号、真实用户名、账号 ID。
- **本机路径**：`C:\Users\<真实用户名>\...`、`D:\...` 之类的绝对路径、`/home/<真实用户名>/...`。

替代写法：家目录写 `~/...`，仓库位置写 `<repo>`，用户名写 `<user>`，域名写 `example.com`。需要举例的密钥用占位符 `{{API_KEY_xxxxxxxx}}` —— 它只是占位文本，**不要**把真值写进任何文件。

提交前必须过隐私门禁：

```bash
pwsh -NoProfile -File scripts/privacy-scan.ps1     # 检测私钥、token、本机路径、邮箱
```

例外只能进 `scripts/privacy-scan.allowlist`（格式 `<文件><TAB><行文本片段>`），且每一条都必须是人工核对过的假样本（如 `C:\<测试用户>`、占位符）；**真实密钥绝不入表**。文档/注释里不要写作者的真实邮箱或本机路径。

## 破坏性操作（硬规则）

用户 2026-11-24 指令：删除目录、删除分支/标签、重写历史、force push 之前，必须依次做到：

1. **先推送并校验远端**：`git push` 后用 `git ls-remote` 确认远端确实含该提交；
2. **留一份可验证的备份**：克隆到别处、打 tag，或打包归档；
3. **先问用户**，得到明确同意再执行。

**禁止**在"只有本地提交、尚未推送"的状态下删除任何仓库或工作副本 —— 本地提交随目录一起消失，等于从未存在。已发生过的真实事故：Rust 项目 `argent` 的本地副本在仅本地提交后被删除，未推送的工作全部丢失。

恢复被删仓库的标准流程：先 `git ls-remote` 看所有分支/tag 是否已包含丢失的工作 → 有则从该 ref 恢复 → 没有则重新克隆远端并重做改动。网络操作失败时不要反复硬重试，先确认远端可达性。

## 值得为之下测试的不变量

这些不是风格偏好，而是 harness 与 demo 的分界线。任何一条变红，优先于任何新功能。

**内核可恢复性**

- 会话是 append-only 的 JSONL 事件日志，一行一条记录，用 `id`/`parent` 相连；**只能追加，不改写、不重排、不删除**。压缩是插入一条 summary 记录，原事件永久保留。
- 同一份日志重放出来的上下文必须逐字节确定（golden 字节锁定）。重放结果依赖时间戳、map 遍历序或环境变量，就是缺陷。
- 进程在任意点崩溃后，能从日志恢复到同一状态；未完成的工具调用要么可幂等重做，要么能标记为未知并让模型重试。
- 事件解码对未知 `type` / 未知字段必须**忽略而不是报错**：旧版本能读新日志，新版本能读旧日志。

**副作用边界**

- 每个文件系统工具都把路径解析到工作区内；`..` 和绝对路径逃逸一律拒绝。
- 修改类工具走安全链（策略 → 审批 → 审计）。策略拒绝直接结束运行；审批拒绝变成模型可读的工具错误。
- `--sandbox-mode read-only` 移除修改类工具；`workspace-write`（默认）保留工作区边界；`danger-full-access` 移除该边界。
- 脱敏发生在任何内容写入审计日志之前。不可信来源的内容（网页、MCP 返回、他人仓库的 AGENTS.md）必须带不可信标记进上下文。
- 取消 context 会在一轮之内停止运行，工具输出绝不会在一个 UTF-8 字符中间被截断；任何工具输出都有上限且溢出落盘。

**接缝与扩展**

- 能力只能从三个口子进来：MCP → skill/hook/command → 内核。三者都能实现时选前者。
- 注册可逆：扩展注册的工具/命令/钩子在卸载时完全消失，不残留全局状态。
- 新增一个 provider 只需实现 `internal/llm` 的接口，不得修改 agent 循环。

**接口一致性**

- TUI、`--rpc`、`--serve`、SDK 看到的是同一个事件序列；同一会话在不同前端上的行为一致。
- 新增事件或字段时，四个消费方（tui / rpc / serve / export-html）同时更新，或用同一份投影代码。

## 风格

- `snake_case` 文件名，`PascalCase` 类型名。
- 按职责拆分文件，而不是按行数。一个内聚的 800 行文件，胜过四个你得来回跳转的碎片化 200 行文件。用这个标准检验："改一个行为要打开几个文件？" 如果答案已经是一个，就别动它——不要为了凑数字而拆分。Go 自己的标准库就有几千行的文件；长度不是坏味道，职责混杂才是。
- 测试与源码同目录，表驱动，不联网，不用真实模型。测试名要体现行为：`TestEditRequiresUniqueMatch`。
- 错误：用 `%w` 包装，提供哨兵错误供调用方用 `errors.Is` 匹配。
- 注释解释*为什么*；标识符用英文。
- **Language rule**: apart from code (identifiers, APIs, keywords, command text),
  use Chinese whenever possible for comments and documentation. New comments
  and docs under `docs/`, `AGENTS.md`, `CHANGELOG.md` and inline explanatory
  comments should be written in Chinese (简体中文). Keep code identifiers,
  function/type names and test names in English. User-facing UI strings stay in
  the `i18n` tables (zh-CN / en-US) as before.
- 提交格式：`<area>: <imperative summary>`（例如 `tools: reject path escapes`）。

## 发布规则（版本号锚定代码行数）

版本号与代码规模对齐，只有**代码行数达到阈值且全量验证全绿**时才发版。统计口径为 git tracked 的 `.go` 源码行数（`wc -l`，含测试），统计命令 `git ls-files -z '*.go' | xargs -0 cat | wc -l`。行数随开发增长，具体数值以当前 HEAD 实测为准，不在文档中写死 HEAD 哈希或行数。`docs/STATUS.md` 未定义该细节，以本口径为准：

| 代码行数 | 版本号 |
|---:|---|
| 30w | v0.8.1 |
| 50w | v0.8.2 |
| 65w | v0.8.3 |
| 80w | v0.8.4 |
| 90w | v0.9.0 |
| 95w | v0.9.1 |
| 100w | v1.0.0 |
| 110w | v1.1.0 |

> **决策注记**：用户 2026-11-21 明确 50w 行发 v0.8.2；2026-11-22 再次确认完整锚点：50w→v0.8.2、65w→v0.8.3（删除冲突的原 60w→v0.8.3 档）、80w→v0.8.4、90w→v0.9.0、95w→v0.9.1、100w→v1.0.0、110w→v1.1.0。大版本（v0.9.0 / v1.0.0 / v1.1.0）锚点由用户逐档指定，不按固定步进推导。当前版本仍为 v0.8.1，未到 50w 不发版。

发布前必须同时满足：
1. 代码行数达到对应阈值。
2. 全量验证全绿：`gofmt -l .` 为空、`go vet ./...`、`go test -p 4 ./... -count=1`、`go test -race ./...`、`GOOS=linux go build ./...`。
3. 版本元数据一致：`internal/cli/cli.go` 的 `const Version`、`CHANGELOG.md` 的 `## vX.Y.Z` 段落、git tag 三者必须一致（否则 `scripts/check-release-consistency.ps1` 会失败，Release 发不出来——v0.8.0 曾因此失败）。
4. 用仓库配置的作者身份打 tag 并 push 触发 Release workflow。

不因频繁 push 而规避发版；发版 tag 必须 push 才能触发 Release。

## 禁止

- 绝不提交构建出来的二进制（`argentgo.exe`、`argentgo-native.exe`）或 `node_modules`。发布包只含 `argentgo.exe`（引擎/CLI）。
- 未运行对应测试前，不要改动 `docs/TECHNICAL.md` 中的 Feature parity 状态。
- 不要为了省 30 行代码而引入依赖。
