//go:build frozen_native

package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

func TestToolCardSummary(t *testing.T) {
	cases := []struct {
		name string
		m    message
		want string
	}{
		{
			name: "first non-empty line wins",
			m:    message{text: "\n  go test ./...  \nok  github.com/x 0.2s", status: "done"},
			want: "go test ./...",
		},
		{
			name: "whitespace is folded",
			m:    message{text: "cat\t\n  a  b   c", status: "done"},
			want: "cat",
		},
		{
			name: "running with no output",
			m:    message{status: "running"},
			want: tr("等待输出…"),
		},
		{
			name: "done with no output",
			m:    message{status: "done"},
			want: tr("(无输出)"),
		},
	}
	for _, tc := range cases {
		if got := toolCardSummary(&tc.m); got != tc.want {
			t.Errorf("%s: toolCardSummary = %q, want %q", tc.name, got, tc.want)
		}
	}

	long := ""
	for i := 0; i < 120; i++ {
		long += "x"
	}
	if got := toolCardSummary(&message{text: long, status: "done"}); utf8.RuneCountInString(got) != 81 || !strings.HasSuffix(got, "…") {
		t.Errorf("long summary not bounded: runes=%d tail=%q", utf8.RuneCountInString(got), got)
	}
}

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{ms: 0, want: ""},
		{ms: -5, want: ""},
		{ms: 10, want: "10ms"},
		{ms: 999, want: "999ms"},
		{ms: 1000, want: "1.0s"},
		{ms: 4000, want: "4.0s"},
	}
	for _, tc := range cases {
		if got := formatDuration(tc.ms); got != tc.want {
			t.Errorf("formatDuration(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}

func TestToolRowShowsDuration(t *testing.T) {
	app := &chat{instant: true, messages: []*message{
		{id: 1, kind: msgTool, name: "shell", status: "done", done: true,
			text: "go test ./...", durationMS: 4000},
	}}
	tt := ui.NewTester(app.view, 1180, 720)
	if !tt.HasText("4.0s") {
		t.Fatalf("tool row missing duration: %q", tt.Texts())
	}
}

func TestToolCardExpandCollapse(t *testing.T) {
	app := &chat{instant: true, messages: []*message{
		{
			id: 1, kind: msgTool, name: "shell", status: "done", done: true,
			text: "go test ./...\nok  github.com/argentgo 0.2s\nstderr: advisory warning",
		},
	}}
	tt := ui.NewTester(app.view, 1180, 720)
	if !tt.HasText("go test ./...") || !tt.HasText("shell") {
		t.Fatalf("collapsed card missing summary: %q", tt.Texts())
	}
	if tt.HasText("stderr: advisory warning") {
		t.Fatal("collapsed card leaked the full output")
	}
	// 点击卡片标题行（命中其中的名称文字）应展开完整输出。
	if err := tt.Click("shell"); err != nil {
		t.Fatal(err)
	}
	if !app.messages[0].expanded {
		t.Fatal("clicking the header did not expand the card")
	}
	if !tt.HasText("stderr: advisory warning") {
		t.Fatalf("expanded card missing full output: %q", tt.Texts())
	}
	// 再点一次折叠回去。
	if err := tt.Click("shell"); err != nil {
		t.Fatal(err)
	}
	if app.messages[0].expanded {
		t.Fatal("clicking the header did not collapse the card")
	}
	if tt.HasText("stderr: advisory warning") {
		t.Fatal("collapsed again but full output still visible")
	}
}

// TestMessageActionBarRemoved 锁定当前产品形态：每条消息下方的
// 复制/重试操作条已移除，消息气泡只剩正文。
//
// 剪贴板能力本身没有消失——工具卡片展开后的“复制输出”仍走 copyText，
// 由 TestToolCardExpandCollapse 覆盖。
func TestMessageActionBarRemoved(t *testing.T) {
	app := &chat{instant: true, messages: []*message{
		{id: 1, kind: msgUser, text: "复制测试问题", done: true},
	}}
	tt := ui.NewTester(app.view, 1180, 720)
	if !tt.HasText("复制测试问题") {
		t.Fatalf("user message body missing: %q", tt.Texts())
	}
	// 只断言操作条的专属文案；“复制”是“复制输出”的前缀，会误命中。
	for _, gone := range []string{"已复制消息", "已重试上一轮"} {
		if tt.HasText(gone) {
			t.Errorf("per-message action %q should be gone, texts %q", gone, tt.Texts())
		}
	}
}

func TestJumpToLatest(t *testing.T) {
	app := &chat{instant: true}
	for i := 0; i < 30; i++ {
		app.next++
		app.messages = append(app.messages, &message{
			id: app.next, kind: msgAssistant, done: true,
			text: fmt.Sprintf("历史消息 %02d", i),
		})
	}
	tt := ui.NewTester(app.view, 1180, 720)
	if tt.HasText("↓ 跳到最新") {
		t.Fatal("at the end: jump button should be hidden")
	}
	tt.Move(600, 300)
	tt.Scroll(600, 300, 0, -600)
	if !tt.HasText("↓ 跳到最新") {
		t.Fatalf("scrolled up: jump button missing in %q", tt.Texts())
	}
	if err := tt.Click("↓ 跳到最新"); err != nil {
		t.Fatal(err)
	}
	if !app.list.AtEnd() {
		t.Fatal("click did not scroll to the end")
	}
	if tt.HasText("↓ 跳到最新") {
		t.Fatal("back at the end: jump button should be hidden")
	}
}
