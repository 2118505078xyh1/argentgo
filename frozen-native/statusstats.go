//go:build frozen_native

package main

// 底部状态栏的统计段：思考强度 / 上下文占用 / 缓存命中 / TTFT / 速度 / 花费。
//
// 它刻意**不含模型名**——模型与工作区由 configInfoLabel() 负责，那里有逐字节
// 锁定的测试契约。本函数只产出「模型之后」的那段补充信息，没有可用数据时
// 返回空串，渲染层据此不追加任何元素，使 demo 帧与既有测试保持逐字节一致。
//
// 数据来源：config.info（无）、usage 事件（token 计数）、本轮计时（首/末 token
// 时刻）、~/.argentgo/config.json 里的可选字段。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// statusExtras 是配置里可选的状态栏口径。全零值时状态栏退化为只显示
// token 用量，用户不需要先配任何东西。
type statusExtras struct {
	thinking      string
	contextWindow int
	pricePerMTok  float64
}

// loadStatusExtras 读取 ~/.argentgo/config.json 中与状态栏相关的可选字段。
// 文件缺失、不可读、字段缺失或取值非法都返回零值，由 statusStats 逐项省略。
func loadStatusExtras() statusExtras {
	var out statusExtras
	home, err := os.UserHomeDir()
	if err != nil {
		return out
	}
	raw, err := os.ReadFile(filepath.Join(home, ".argentgo", "config.json"))
	if err != nil {
		return out
	}
	var cfg struct {
		Thinking      string  `json:"thinking"`
		ContextWindow int     `json:"contextWindow"`
		PricePerMTok  float64 `json:"pricePerMTok"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return out
	}
	out.thinking = strings.TrimSpace(cfg.Thinking)
	// 非正值一律视为「未配置」，避免下游出现负占比或 0 分母。
	if cfg.ContextWindow > 0 {
		out.contextWindow = cfg.ContextWindow
	}
	if cfg.PricePerMTok > 0 {
		out.pricePerMTok = cfg.PricePerMTok
	}
	return out
}

// humanTokens 把 token 数压成便于阅读的短形式（1234 -> 1.2k）。
func humanTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// contextBar 返回 10 格占用条，只表示占比，不编码颜色（颜色归渲染层）。
func contextBar(pct float64) string {
	filled := int(pct / 10)
	if filled < 0 {
		filled = 0
	}
	if filled > 10 {
		filled = 10
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", 10-filled)
}

// statusStats 返回状态栏里模型之后的那段统计文本；没有任何可用数据时返回空串。
//
// 缺数据的项按序省略，绝不显示 0% / 0 tok/s 之类的假数字：demo 模式下
// 没有 usage 也没有计时，这里直接返回空，渲染层不追加元素。
func (app *chat) statusStats() string {
	var parts []string

	if app.stats.thinking != "" {
		parts = append(parts, app.stats.thinking)
	}

	if app.usage.input > 0 {
		used := humanTokens(app.usage.input)
		if app.stats.contextWindow > 0 {
			pct := float64(app.usage.input) / float64(app.stats.contextWindow) * 100
			parts = append(parts, fmt.Sprintf("%s %s/%s %s %.0f%%",
				tr("上下文"), used, humanTokens(app.stats.contextWindow), contextBar(pct), pct))
		} else {
			parts = append(parts, used+" tok")
		}
	}

	// 命中率只在既报了 prompt token 又报了 cached token 时才有意义。
	if app.usage.input > 0 && app.usage.cached > 0 {
		pct := float64(app.usage.cached) / float64(app.usage.input) * 100
		parts = append(parts, fmt.Sprintf("cache %.0f%%", pct))
	}

	// TTFT 从按下发送算起，包含排队与首字节延迟。
	if !app.sendAt.IsZero() && !app.firstTokenAt.IsZero() {
		if ttft := app.firstTokenAt.Sub(app.sendAt); ttft > 0 {
			parts = append(parts, fmt.Sprintf("TTFT %.1fs", ttft.Seconds()))
		}
	}

	// 速度只按纯流式时长算：首 token 等待与工具执行时间不计入，
	// 否则工具密集的轮次会显示一个与用户体感无关的低速。
	if !app.firstTokenAt.IsZero() && !app.lastTokenAt.IsZero() && app.usage.output > 0 {
		if span := app.lastTokenAt.Sub(app.firstTokenAt); span > 0 {
			parts = append(parts, fmt.Sprintf("%.0f tok/s", float64(app.usage.output)/span.Seconds()))
		}
	}

	if app.stats.pricePerMTok > 0 {
		if total := app.usage.input + app.usage.output; total > 0 {
			parts = append(parts, fmt.Sprintf("$%.4f", float64(total)/1_000_000*app.stats.pricePerMTok))
		}
	}

	return strings.Join(parts, " · ")
}
