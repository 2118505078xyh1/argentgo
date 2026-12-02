package tui

import (
	"strings"
)

// 本文件给工具输出做轻量语法着色。目标不是做一个完整的高亮器——
// 那需要语言识别与词法分析，代价远超收益。这里只识别几类
// 在 agent 输出里高频出现、且几乎不会误判的记号：
//
//   - 编译/测试错误的定位前缀（file.go:12:3:）
//   - 明确的行首错误/警告关键词（error、FAIL、panic:）
//   - 明确的成功关键词（ok、PASS、✓）
//   - 差异行（+/-）
//
// 识别不到的行原样输出，样式与未着色时逐字节一致，因此这条路径
// 对普通输出是完全透明的。

// outputTokenStyle 是一行输出被判定出的类别。
type outputTokenStyle int

const (
	outputPlain outputTokenStyle = iota
	outputError
	outputWarn
	outputSuccess
	outputAdd
	outputDel
)

// classifyOutputLine 按行首特征给输出行分类。
// 判定顺序有意从最具体到最宽泛：先看差异行，再看定位前缀，
// 最后才看关键词，避免 "ok" 出现在错误消息里时被误判为成功。
func classifyOutputLine(line string) outputTokenStyle {
	trimmed := strings.TrimLeft(line, " \t")
	if trimmed == "" {
		return outputPlain
	}
	switch {
	case strings.HasPrefix(trimmed, "+++") || strings.HasPrefix(trimmed, "---"):
		// 差异文件头优先于普通 +/- 行。
		return outputPlain
	case strings.HasPrefix(trimmed, "+"):
		return outputAdd
	case strings.HasPrefix(trimmed, "-"):
		return outputDel
	}
	if looksLikeLocationPrefix(trimmed) {
		return outputError
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "error") ||
		strings.HasPrefix(lower, "panic:") ||
		strings.HasPrefix(lower, "fatal:") ||
		strings.HasPrefix(lower, "fail"):
		return outputError
	case strings.HasPrefix(lower, "warning") ||
		strings.HasPrefix(lower, "warn:") ||
		strings.HasPrefix(lower, "deprecated"):
		return outputWarn
	case strings.HasPrefix(lower, "ok ") ||
		strings.HasPrefix(lower, "ok\t") ||
		lower == "ok" ||
		strings.HasPrefix(lower, "pass") ||
		strings.HasPrefix(trimmed, "✓"):
		return outputSuccess
	}
	return outputPlain
}

// looksLikeLocationPrefix 判断行首是否是 "path:line:col:" 形式的
// 编译器定位前缀。只接受数字段，避免把 "note: something" 误判。
func looksLikeLocationPrefix(s string) bool {
	// 至少要有两个冒号，且冒号之间是纯数字。
	first := strings.IndexByte(s, ':')
	if first <= 0 {
		return false
	}
	rest := s[first+1:]
	second := strings.IndexByte(rest, ':')
	if second <= 0 {
		return false
	}
	if !allDigits(rest[:second]) {
		return false
	}
	// 列号可省略：go vet 报 "f.go:7:"，go build 报 "f.go:7:2:"。
	tail := rest[second+1:]
	third := strings.IndexByte(tail, ':')
	if third < 0 {
		// 只有 路径:行: 两段：行号已校验为数字，按定位前缀处理。
		return true
	}
	return allDigits(tail[:third])
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// outputStyleFor 把类别映射到调色板样式。
// 未分类返回 base，使原样式保持不变。
func outputStyleFor(kind outputTokenStyle, p Palette) Style {
	switch kind {
	case outputError:
		return p.failure()
	case outputWarn:
		return p.warning()
	case outputSuccess, outputAdd:
		return p.accent()
	case outputDel:
		return p.failure()
	}
	return Style{}
}

// styledOutputStyle 把输出类别叠加到基础样式上。
// 未分类时原样返回 base，调用方因此无需分支。
func styledOutputStyle(kind outputTokenStyle, base Style, p Palette) Style {
	if overlay := outputStyleFor(kind, p); overlay != (Style{}) {
		return mergeStyle(base, overlay)
	}
	return base
}

// styledOutputLine 生成一行已着色的工具输出。
// kind 为 outputPlain 时使用 base 样式，与未着色渲染完全一致。
func styledOutputLine(text string, kind outputTokenStyle, base Style, p Palette) Line {
	style := base
	if overlay := outputStyleFor(kind, p); overlay != (Style{}) {
		style = mergeStyle(base, overlay)
	}
	line := NewLine()
	line.Push(text, style)
	return line
}
