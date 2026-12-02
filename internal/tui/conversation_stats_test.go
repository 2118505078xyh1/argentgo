package tui

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// convStatsModel 构造一个模型与可推进的冻结时钟，使统计行的时长完全确定。
func convStatsModel(model string) (*Model, *time.Time) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := New(Config{Model: model})
	m.started = now
	m.now = func() time.Time { return now }
	return m, &now
}

// convStatsRows 返回帧中收尾摘要行的文本（一行一条）。
//
// 收尾行现在是动作摘要（"Ran 2 commands, read 1 file · 8.2s"），
// 不再包含 tok/s，因此按 EntryStats 类型识别而不是按文本匹配。
func convStatsRows(m *Model, width, height int) []string {
	buf := m.Frame(width, height)
	stats := make(map[string]bool)
	for _, entry := range m.Transcript() {
		if entry.Kind == EntryStats {
			stats[entry.Text] = true
		}
	}
	var out []string
	for y := 0; y < buf.Height(); y++ {
		row := strings.TrimSpace(buf.RowText(y))
		for text := range stats {
			if text != "" && strings.Contains(row, text) {
				out = append(out, row)
				break
			}
		}
	}
	return out
}

// submitText 在输入框里写入文本并回车提交，并取走提交内容。
func submitText(m *Model, body string) {
	m.editor.SetText(body)
	m.HandleKey(Key{Kind: KindEnter})
	m.TakeSubmitted()
}

// endConv 复刻 run 循环的收尾：EndTurn 之后标记对话结束。
func endConv(m *Model) {
	m.EndTurn(nil)
	m.MarkConversationDone()
}

// TestConversationStatsAppearsOncePerMessage 验证：一次用户消息里即使
// 有多轮模型调用（多次 Usage），也只出现一行统计。
func TestConversationStatsAppearsOncePerMessage(t *testing.T) {
	m, now := convStatsModel("deepseek-v4.1-flash")
	baseline := frameBytes(m, 100, 24)

	// 未知事件与打点都不改变任何字节。
	m.HandleEvent(Event{Kind: EventKind("other")})
	m.HandleEvent(Event{Kind: TuiEventTurnStart})
	m.HandleEvent(Event{Kind: TuiEventTurnEnd})
	if got := frameBytes(m, 100, 24); got != baseline {
		t.Fatalf("turn markers changed the frame:\ngot:\n%q\nwant:\n%q", got, baseline)
	}
	if rows := convStatsRows(m, 100, 24); len(rows) != 0 {
		t.Fatalf("pending turn produced a stats row: %v", rows)
	}

	// 一轮对话：两次模型调用（两次 Usage）+ 一次工具调用。
	submitText(m, "hello")
	m.HandleEvent(Event{Kind: EventToolStart, ToolName: "bash", ToolCallID: "c1"})
	m.HandleEvent(Event{Kind: EventToolEnd, ToolName: "bash", ToolCallID: "c1", Output: "ok"})
	m.HandleEvent(Event{Kind: TuiEventUsage, PromptTokens: 2200, CompletionTokens: 300, CachedTokens: 1000})
	*now = now.Add(8200 * time.Millisecond)
	m.HandleEvent(Event{Kind: TuiEventUsage, PromptTokens: 2200, CompletionTokens: 100, CachedTokens: 1000})
	if rows := convStatsRows(m, 100, 24); len(rows) != 0 {
		t.Fatalf("stats row appeared before the turn ended: %v", rows)
	}
	endConv(m)
	m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 0})

	rows := convStatsRows(m, 100, 24)
	if len(rows) != 1 {
		t.Fatalf("stats rows = %v, want exactly one", rows)
	}
	// 摘要报告动作与耗时，不再报告模型名或 tok/s。
	if !strings.Contains(rows[0], "Ran 1 command") || !strings.Contains(rows[0], "8.2s") {
		t.Fatalf("stats row = %q, want action summary with elapsed", rows[0])
	}
	if strings.Contains(rows[0], "deepseek-v4.1-flash") || strings.Contains(rows[0], "tok/s") {
		t.Fatalf("stats row = %q, must not show model or rate", rows[0])
	}
	if got := m.TakeSubmitted(); got != "" {
		t.Fatalf("stats events submitted %q", got)
	}
}

// TestConversationStatsTwoMessagesProduceTwoLines 验证：两次用户消息
// 各出一行统计，互不合并。
func TestConversationStatsTwoMessagesProduceTwoLines(t *testing.T) {
	m, now := convStatsModel("model-x")
	for i := 0; i < 2; i++ {
		submitText(m, "go")
		m.HandleEvent(Event{Kind: EventToolStart, ToolName: "read", ToolCallID: "r"})
		m.HandleEvent(Event{Kind: EventToolEnd, ToolName: "read", ToolCallID: "r", Output: "ok"})
		m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 20})
		*now = now.Add(time.Second)
		endConv(m)
		m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 0})
	}
	rows := convStatsRows(m, 100, 24)
	if len(rows) != 2 {
		t.Fatalf("stats rows = %v, want two", rows)
	}
	for _, row := range rows {
		if !strings.Contains(row, "read 1 file") {
			t.Fatalf("unexpected stats row %q", row)
		}
	}
}

// TestConversationStatsWithoutUsageStaysAbsent 验证：没有输出 token 时
// 不出统计行（也不泄漏 NaN/Inf）。
func TestConversationStatsWithoutUsageStaysAbsent(t *testing.T) {
	m, _ := convStatsModel("model-x")
	submitText(m, "go")
	m.MarkConversationDone()
	m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 0})
	text := frameText(m, 100, 24)
	if strings.Contains(text, "NaN") || strings.Contains(text, "Inf") || len(convStatsRows(m, 100, 24)) != 0 {
		t.Fatalf("zero tokens produced a bad stats row:\n%s", text)
	}
}

// TestConversationStatsZeroElapsedStaysAbsent 验证：时钟没有前进时不出行。
func TestConversationStatsZeroElapsedStaysAbsent(t *testing.T) {
	m, _ := convStatsModel("model-x")
	submitText(m, "go")
	m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 100})
	m.MarkConversationDone()
	m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 0})
	if rows := convStatsRows(m, 100, 24); len(rows) != 0 {
		t.Fatalf("zero elapsed produced stats: %v", rows)
	}
}

// TestConversationStatsCJKModelNameClipsValidUTF8 验证：中文模型名截断后
// 仍是合法 UTF-8，且不超出终端宽度。
func TestConversationStatsCJKModelNameClipsValidUTF8(t *testing.T) {
	// 摘要行现在是固定文案 + 计数，模型名不再进入。用 zh locale 验证
	// 中文摘要（“运行了 N 条命令”）在窄宽度下仍是合法 UTF-8 且不溢出。
	name := strings.Repeat("深度思考模型", 20)
	m, now := convStatsModel(name)
	m.locale = "zh-CN"
	submitText(m, "go")
	m.HandleEvent(Event{Kind: EventToolStart, ToolName: "bash", ToolCallID: "c"})
	m.HandleEvent(Event{Kind: EventToolEnd, ToolName: "bash", ToolCallID: "c", Output: "ok"})
	m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 200})
	*now = now.Add(2 * time.Second)
	m.MarkConversationDone()
	m.HandleEvent(Event{Kind: TuiEventUsage, CompletionTokens: 0})

	const width = 40
	var stats []Entry
	for _, entry := range m.Transcript() {
		if entry.Kind == EntryStats {
			stats = append(stats, entry)
		}
	}
	if len(stats) != 1 {
		t.Fatalf("stats entries = %d, want 1", len(stats))
	}
	buf := m.Frame(width, 24)
	found := false
	wantPrefix := "运行了 1 条命令"
	for y := 0; y < buf.Height(); y++ {
		row := buf.RowText(y)
		if !utf8.ValidString(row) {
			t.Fatalf("row %d is invalid UTF-8: %q", y, row)
		}
		if w := TextWidth(row); w > width {
			t.Fatalf("row %d width = %d, want <= %d", y, w, width)
		}
		if strings.Contains(row, wantPrefix) {
			found = true
		}
	}
	if !found {
		t.Fatal("the clipped CJK stats row is missing")
	}
}
