package tui

import (
	"strings"
	"testing"
)

// newFindTestModel 造一个带真实条目的模型，供搜索与高亮断言使用。
func newFindTestModel(t *testing.T) *Model {
	t.Helper()
	m := New(Config{})
	m.entries = []Entry{
		{Kind: EntryUser, Text: "please run the tests"},
		{Kind: EntryAssistant, Text: "Running go test ./... now"},
		{Kind: EntryTool, Name: "bash", Args: `{"command":"go test ./..."}`, Output: "ok  example.com/argentgo"},
		{Kind: EntryAssistant, Text: "All green."},
	}
	return m
}

func TestFindMatchesEntryCoversVisibleFields(t *testing.T) {
	entry := Entry{Kind: EntryTool, Name: "bash", Args: `{"command":"go vet"}`, Output: "no issues", Detail: "extra"}
	for _, query := range []string{"bash", "go vet", "issues", "extra"} {
		if !findMatchesEntry(entry, query) {
			t.Errorf("query %q should match the entry", query)
		}
	}
	if findMatchesEntry(entry, "absent") {
		t.Error("absent query must not match")
	}
	// 空查询永不匹配：否则空搜索会把整段 transcript 当成命中。
	if findMatchesEntry(entry, "") {
		t.Error("empty query must not match")
	}
}

func TestFindIsCaseInsensitive(t *testing.T) {
	entry := Entry{Kind: EntryAssistant, Text: "Go TEST passed"}
	if !findMatchesEntry(entry, "go test") {
		t.Error("matching must be case-insensitive")
	}
}

func TestRebuildFindHitsCollectsIndexesInOrder(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "test"
	m.rebuildFindHitsLocked()
	want := []int{0, 1, 2}
	if len(m.findHits) != len(want) {
		t.Fatalf("hits = %v, want %v", m.findHits, want)
	}
	for i, idx := range want {
		if m.findHits[i] != idx {
			t.Fatalf("hits = %v, want %v", m.findHits, want)
		}
	}
	if m.findCursor != 0 {
		t.Errorf("cursor = %d, want 0 after rebuild", m.findCursor)
	}
}

func TestRebuildFindHitsClearsOnEmptyQuery(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "test"
	m.rebuildFindHitsLocked()
	m.findQuery = ""
	m.rebuildFindHitsLocked()
	if len(m.findHits) != 0 {
		t.Errorf("hits = %v, want none for empty query", m.findHits)
	}
}

func TestFindJumpWrapsInBothDirections(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "test"
	m.rebuildFindHitsLocked()

	m.findJumpLocked(1)
	if m.findCursor != 1 {
		t.Fatalf("cursor = %d, want 1", m.findCursor)
	}
	m.findJumpLocked(1)
	m.findJumpLocked(1) // 越界后回绕到 0
	if m.findCursor != 0 {
		t.Fatalf("cursor = %d, want wrap to 0", m.findCursor)
	}
	m.findJumpLocked(-1) // 反向回绕到末位
	if m.findCursor != len(m.findHits)-1 {
		t.Fatalf("cursor = %d, want wrap to %d", m.findCursor, len(m.findHits)-1)
	}
}

// 单条命中时前后跳都必须停在原地，不能因为取模算出越界下标。
func TestFindJumpSingleHitStaysPut(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "green"
	m.rebuildFindHitsLocked()
	if len(m.findHits) != 1 {
		t.Fatalf("hits = %v, want exactly 1", m.findHits)
	}
	m.findJumpLocked(1)
	if m.findCursor != 0 {
		t.Fatalf("cursor = %d, want 0", m.findCursor)
	}
	m.findJumpLocked(-1)
	if m.findCursor != 0 {
		t.Fatalf("cursor = %d, want 0", m.findCursor)
	}
}

func TestApplyFindHighlightSplitsMatchingSpan(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "test"
	line := PlainLine("run test now")
	out := m.applyFindHighlight(line)
	if len(out.Spans) != 3 {
		t.Fatalf("spans = %d, want 3 (%+v)", len(out.Spans), out.Spans)
	}
	if out.Spans[1].Text != "test" {
		t.Fatalf("highlighted span = %q, want %q", out.Spans[1].Text, "test")
	}
	if !out.Spans[1].Style.Reverse {
		t.Error("matching span must carry the highlight style")
	}
	if out.Spans[0].Style.Reverse || out.Spans[2].Style.Reverse {
		t.Error("non-matching spans must keep their original style")
	}
}

// 没有搜索词时必须原样返回同一个 Line 值，保证未搜索时帧字节不变。
func TestApplyFindHighlightIsNoOpWithoutQuery(t *testing.T) {
	m := newFindTestModel(t)
	line := PlainLine("nothing to see")
	out := m.applyFindHighlight(line)
	if len(out.Spans) != 1 || out.Spans[0].Text != "nothing to see" {
		t.Fatalf("line changed without a query: %+v", out.Spans)
	}
	if out.Spans[0].Style != (Style{}) {
		t.Error("style must not change without a query")
	}
}

func TestApplyFindHighlightKeepsBaseAttributes(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "test"
	line := NewLine()
	line.Push("test", Style{Bold: true})
	out := m.applyFindHighlight(line)
	if len(out.Spans) != 1 {
		t.Fatalf("spans = %+v", out.Spans)
	}
	if !out.Spans[0].Style.Bold {
		t.Error("highlight must preserve the base bold attribute")
	}
	if !out.Spans[0].Style.Reverse {
		t.Error("highlight must add reverse video")
	}
}

// 高亮必须参与缓存失效：改搜索词后旧行不能继续显示上一轮的高亮。
func TestFindQueryInvalidatesEntryCache(t *testing.T) {
	m := newFindTestModel(t)
	m.bodyW = 80
	before := m.entryCacheKeyLocked(m.entries[1], 1, 80)
	m.findQuery = "green"
	after := m.entryCacheKeyLocked(m.entries[1], 1, 80)
	if before == after {
		t.Fatal("findQuery must be part of the cache key")
	}
}

func TestFindStatusReportsHitPosition(t *testing.T) {
	m := newFindTestModel(t)
	m.findQuery = "test"
	m.rebuildFindHitsLocked()
	got := m.findStatusLocked()
	if !strings.Contains(got, "1") || !strings.Contains(got, "3") {
		t.Fatalf("status = %q, want the 1/3 position", got)
	}
	m.findQuery = "absent"
	m.rebuildFindHitsLocked()
	if got := m.findStatusLocked(); !strings.Contains(got, "absent") {
		t.Fatalf("status = %q, want it to name the missing query", got)
	}
}
