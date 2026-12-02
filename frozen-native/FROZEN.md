# 已冻结：MyGo 原生桌面前端

**状态（2026-11-27，用户指令）：冻结，不再维护、不再随发布构建。**

`internal/tui` 是唯一受支持的前端。本目录保留为历史实现，代码与测试原样留存，
方便日后重启或作为渲染层改造的参考。

## 为什么冻结

1. **零复用，双倍 UI 成本。** TUI 渲染到终端 cell，本前端渲染到 MyGo GPU 窗口，
   两套渲染模型无法共享任何代码。结果是同一件事被实现两遍：
   - `approval_diff.go`（614 行）复刻 `internal/tui/diff.go` + `approval_diff.go`
   - `error_notice.go`（84 行）复刻 `internal/tui/error_visibility.go`（91 行）
   - `locale.go`（290 行）是 `internal/i18n` 之外的第二套英文表
2. **唯一引入第三方依赖的地方。** 冻结后 `go.mod` 不再需要
   `github.com/egoist/mygo`，整个仓库回到真正的 stdlib-only、无 cgo、
   可交叉编译——这正是本项目的核心定位。
3. **功能已落后于 TUI。** `vim_motion`、`fuzzy` 查找、`external_editor`（Ctrl+G）、
   `paste_files`、`markdown_table` 等 TUI 已有能力本前端从未实现，且差距在扩大
   （全历史改动：TUI 618 次 vs 本前端 125 次）。
4. **多一层协议就多一层漏字段的机会。** 本前端经 `--rpc` 序列化 →
   bridge 解码 → 重建事件对象；TUI 直接消费 `agent.Event`。

## 冻结的含义

- 不再随发布构建（`scripts/build-release.ps1` 已移除本前端的构建步骤）。
- 不再接受功能改动。修 bug 请改 `internal/tui`。
- 代码加 `//go:build frozen_native` 标签，默认不参与编译与测试。
  需要时用 `go build -tags frozen_native ./frozen-native` 手动构建
  （此时需临时恢复 `go.mod` 里的 mygo 依赖）。

## 如果日后要恢复 GUI

不要复活这个实现。正确做法是让 `internal/tui` 的渲染层可替换：把布局与样式
抽成与 cell/像素无关的中间表示，终端与 GUI 各做一个薄后端。那才是「两个前端」
唯一的长期解，本目录的实现方式（两套独立渲染）注定要维护两遍。

## 无头传输不受影响

`--rpc`、`--serve`（HTTP/SSE）、`acp` 是**传输**而非前端，继续维护。
外部集成（编辑器插件、SDK、自动化脚本）依赖它们。
