package tui

import (
	"strings"
	"testing"
)

// 窗口缩放必须重排内容，而不是把旧宽度的缓存行拉伸/截断。
// entryCacheKey 里的 width 就是这个保证的支点：宽度变了，键必须变，
// 于是整段 transcript 重新渲染。
func TestResizeInvalidatesEntryCacheByWidth(t *testing.T) {
	m := New(Config{})
	entry := Entry{Kind: EntryAssistant, Text: "a long answer that has to reflow"}
	narrow := m.entryCacheKeyLocked(entry, 0, 40)
	wide := m.entryCacheKeyLocked(entry, 0, 120)
	if narrow == wide {
		t.Fatal("width must be part of the cache key, otherwise resize reuses stale lines")
	}
}

// 窄宽度下长文本必须折成多行；变宽后行数必须减少。
// 这条断言防的是"渲染忽略 width"这一类回归。
func TestResizeReflowsLongText(t *testing.T) {
	m := New(Config{})
	text := strings.Repeat("word ", 60)
	entry := Entry{Kind: EntryAssistant, Text: text}

	narrow := m.renderEntryLocked(entry, 0, 40)
	wide := m.renderEntryLocked(entry, 0, 120)
	if len(narrow) <= len(wide) {
		t.Fatalf("narrow=%d wide=%d lines: wider viewport must use fewer lines", len(narrow), len(wide))
	}

	// 每一行都不能超过可用宽度，否则缩放后会出现横向溢出。
	for _, line := range narrow {
		if line.Width() > 40 {
			t.Fatalf("line width %d exceeds the 40-cell viewport: %q", line.Width(), lineText(line))
		}
	}
	for _, line := range wide {
		if line.Width() > 120 {
			t.Fatalf("line width %d exceeds the 120-cell viewport", line.Width())
		}
	}
}

// 搜索高亮在缩放后仍必须正确：换行会改变 span 的切分，
// 因此重排后的每一行都要重新着色。
func TestResizeKeepsFindHighlightApplied(t *testing.T) {
	m := New(Config{})
	m.entries = []Entry{{Kind: EntryAssistant, Text: strings.Repeat("needle ", 20)}}
	m.findQuery = "needle"
	m.rebuildFindHitsLocked()
	m.bodyW = 40

	lines := m.bodyLinesLocked(40)
	hits := 0
	for _, line := range lines {
		for _, span := range line.Spans {
			if strings.EqualFold(span.Text, "needle") && span.Style.Reverse {
				hits++
			}
		}
	}
	if hits == 0 {
		t.Fatal("highlight lost after reflow")
	}
}

// lineText 拼接一行的纯文本，供失败信息使用。
func lineText(line Line) string {
	var b strings.Builder
	for _, span := range line.Spans {
		b.WriteString(span.Text)
	}
	return b.String()
}
