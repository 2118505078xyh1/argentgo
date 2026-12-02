package tui

import (
	"strings"
)

// 本文件实现 transcript 内搜索（/find）。设计要点：
//
//   - 搜索只影响渲染层的高亮，不改变 entries，因此不会污染会话内容，
//     也不会让后续的持久化/回放看到搜索痕迹。
//   - 高亮在缓存行生成之后套用（applyFindHighlight），绝不写回 entryCache：
//     缓存键里带 findQuery，改词时旧行自动失效，但缓存本身永远保存
//     “无高亮”的原始行。
//   - 命中条目按下标记录在 findHits 里，n / N 在当前命中间跳转，
//     避免用户手动翻很长的 transcript。

// findMatchesEntry 报告条目是否包含关键词。匹配大小写不敏感，
// 覆盖正文、工具名、参数与输出——用户在 transcript 里能看到的都算。
func findMatchesEntry(entry Entry, query string) bool {
	if query == "" {
		return false
	}
	needle := strings.ToLower(query)
	fields := [...]string{entry.Text, entry.Name, entry.Args, entry.Output, entry.Detail}
	for _, field := range fields {
		if field != "" && strings.Contains(strings.ToLower(field), needle) {
			return true
		}
	}
	return false
}

// rebuildFindHitsLocked 重新计算命中条目下标并重置游标。
// 每次设置搜索词后调用一次，避免逐帧扫描全部条目。
func (m *Model) rebuildFindHitsLocked() {
	m.findHits = m.findHits[:0]
	m.findCursor = 0
	if m.findQuery == "" {
		return
	}
	for i := range m.entries {
		if findMatchesEntry(m.entries[i], m.findQuery) {
			m.findHits = append(m.findHits, i)
		}
	}
}

// findStatusLocked 生成搜索状态文案。没有命中时明确说“无匹配”，
// 否则报出“第几个/共几个”，让用户知道 n 还能不能继续跳。
func (m *Model) findStatusLocked() string {
	if m.findQuery == "" {
		return ""
	}
	if len(m.findHits) == 0 {
		return tuiTextf(m.locale, "find_none", m.findQuery)
	}
	return tuiTextf(m.locale, "find_hits", m.findQuery, m.findCursor+1, len(m.findHits))
}

// findJumpLocked 在命中间前后跳转。delta 为 +1（n）或 -1（N）。
// 命中只有一个时停留在原地，但仍更新状态文案。
func (m *Model) findJumpLocked(delta int) {
	if len(m.findHits) == 0 {
		m.setStatusLocked(m.findStatusLocked())
		return
	}
	n := len(m.findHits)
	m.findCursor = ((m.findCursor+delta)%n + n) % n
	m.scrollToEntryLocked(m.findHits[m.findCursor])
	m.setStatusLocked(m.findStatusLocked())
}

// scrollToEntryLocked 把视图滚动到指定条目顶部。
// 这里按条目数估算行偏移：精确行高需要完整渲染整段 transcript，
// 对每次按键来说代价过高，而条目级定位已足够把目标带进视野。
func (m *Model) scrollToEntryLocked(index int) {
	if index < 0 || index >= len(m.entries) {
		return
	}
	remaining := 0
	for i := index + 1; i < len(m.entries); i++ {
		width := m.bodyW
		if width <= 0 {
			width = 80
		}
		remaining += len(m.renderEntryLocked(m.entries[i], i, width))
	}
	m.scroll = remaining
}

// applyFindHighlight 给一行里命中关键词的片段套上高亮样式。
// 无搜索词时原样返回该行（同一个 Line 值，不做任何拷贝），
// 因此未搜索时的帧字节与历史完全一致。
func (m *Model) applyFindHighlight(line Line) Line {
	if m.findQuery == "" {
		return line
	}
	needle := strings.ToLower(m.findQuery)
	style := m.palette.warning()
	style.Reverse = true

	var out []Span
	changed := false
	for _, span := range line.Spans {
		if span.Text == "" {
			out = append(out, span)
			continue
		}
		lower := strings.ToLower(span.Text)
		if !strings.Contains(lower, needle) {
			out = append(out, span)
			continue
		}
		changed = true
		// 逐字节切分：needle 已转小写，但大小写折叠可能改变字节长度
		// （例如某些 Unicode 字符），因此这里用小写串的下标去切原串。
		// 只有当两者字节长度一致时才安全，否则退化为整段高亮。
		if len(lower) != len(span.Text) {
			out = append(out, Span{Text: span.Text, Style: mergeStyle(span.Style, style)})
			continue
		}
		rest := span.Text
		restLower := lower
		for {
			pos := strings.Index(restLower, needle)
			if pos < 0 {
				if rest != "" {
					out = append(out, Span{Text: rest, Style: span.Style})
				}
				break
			}
			if pos > 0 {
				out = append(out, Span{Text: rest[:pos], Style: span.Style})
			}
			end := pos + len(needle)
			out = append(out, Span{Text: rest[pos:end], Style: mergeStyle(span.Style, style)})
			rest = rest[end:]
			restLower = restLower[end:]
		}
	}
	if !changed {
		return line
	}
	return Line{Spans: out}
}

// mergeStyle 把叠加样式（高亮）合并进基础样式。
// 高亮只覆盖前景色与反显，保留原有的 Bold/Dim 等属性，
// 因此被高亮的代码块仍看得出是代码。
func mergeStyle(base, overlay Style) Style {
	merged := base
	if overlay.Fg != (Color{}) {
		merged.Fg = overlay.Fg
	}
	merged.Reverse = merged.Reverse || overlay.Reverse
	return merged
}
