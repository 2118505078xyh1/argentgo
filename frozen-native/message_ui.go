//go:build frozen_native

package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
)

// 本文件承载消息行的交互增强：工具卡片展开、剪贴板写入与工具输出复制。
// 所有能力都通过 chat 的可变状态 + 每帧重建视图实现，
// 不引入任何新依赖（native 仅依赖 mygo）。

// copyToClipboard 是剪贴板写入的测试接缝。真实窗口写入系统剪贴板；
// 测试替换为记录器，避免在未 App.Run 的线程里触发 mygo 的 needsApp 断言。
var copyToClipboard = func(s string) { mygo.Clipboard.WriteText(s) }

func init() {
	// 新文案注册进共享英文表，避免改动由另一代理负责的 locale.go。
	nativeEnglish["复制输出"] = "Copy output"
	nativeEnglish["↓ 跳到最新"] = "↓ Jump to latest"
	nativeEnglish["(无输出)"] = "(no output)"
	nativeEnglish["等待输出…"] = "waiting for output…"
	nativeEnglish["已复制工具输出"] = "Tool output copied"
}

// formatDuration 把 engine 上报的耗时格式化为工具行右侧的紧凑文本
// （如 10ms / 4.0s）。0 或负值表示未知，返回空串让该列不渲染。
func formatDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// toolCardSummary 生成工具卡片的折叠摘要：取正文首个非空行，折叠空白后
// 限制到 80 个 rune。工具输出常是多行日志/diff，首行通常是命令、路径或
// 状态，足以在单行内说明这条卡片是什么，完整内容留给展开态。
func toolCardSummary(m *message) string {
	if strings.TrimSpace(m.text) == "" {
		if m.status == "running" {
			return tr("等待输出…")
		}
		return tr("(无输出)")
	}
	summary := ""
	for _, line := range strings.Split(m.text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			summary = strings.Join(strings.Fields(line), " ")
			break
		}
	}
	return clipToolText(summary, 80)
}

// copyText 把文本写入剪贴板并回执到状态栏。空文本不写，避免出现
// “已复制”却剪贴板没变化的假反馈。
func (app *chat) copyText(s, okStatus string) {
	if s == "" {
		return
	}
	copyToClipboard(s)
	app.status = okStatus
}
