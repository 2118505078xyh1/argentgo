//go:build frozen_native

package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// newTestChat 构建一个即时收到预设回复的 app：无计时器、
// 无窗口，因此测试中无挂钟依赖。
func newTestChat() *chat {
	return &chat{instant: true}
}

// TestWelcomeRemovedEmptyStateHasNoOnboarding 锁定当前产品形态：空会话
// 不渲染任何引导文案（标题、示例问题、快捷动作全部移除），只留侧边栏、
// 状态行与输入区。曾经的欢迎区断言已随该决策一并删除。
func TestWelcomeRemovedEmptyStateHasNoOnboarding(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	for _, gone := range []string{
		"AGENT RUNTIME", "有什么可以帮你？", "问点什么，或者输入 / 看命令。",
		"试试这样问：", "审查这段 Go 代码的并发问题", "解释这段代码",
	} {
		if tt.HasText(gone) {
			t.Errorf("onboarding text %q should be gone, texts %q", gone, tt.Texts())
		}
	}
	// 输入区与状态行必须还在：移除欢迎区不等于清空主区域。
	for _, want := range []string{"就绪", "发送", "模型"} {
		if !tt.HasText(want) {
			t.Errorf("core chrome %q missing, texts %q", want, tt.Texts())
		}
	}
}

func TestRPGChromeVisible(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	// 会话面板标题/当前会话条、输入区的模型/上下文信息都应出现在空会话帧。
	// 顶栏（面包屑 + 会话标题 + 徽章 + 重试/主题）已移除，其断言随之删除；
	// 主题开关移到侧边栏页脚，单独由 TestThemeToggle 覆盖。
	for _, want := range []string{"项目与会话", "当前会话", "模型", "上下文", "主题"} {
		if !tt.HasText(want) {
			t.Errorf("RPG chrome missing %q in %q", want, tt.Texts())
		}
	}
}

func TestSendAddsUserMessageAndReply(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	tt.Type("帮我写个函数")
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("帮我写个函数") {
		t.Errorf("user message missing in %q", tt.Texts())
	}
	// 预设回复是 Markdown，由 ui/markdown 原生渲染。
	if !tt.HasText("原生 Markdown") || !tt.HasText("fmt.Println") {
		t.Errorf("markdown reply missing in %q", tt.Texts())
	}
	if app.sent != 1 || len(app.messages) != 3 {
		t.Errorf("sent %d, %d messages; want 1 and 3", app.sent, len(app.messages))
	}
	if app.approval == nil {
		t.Error("first send should raise the fake approval")
	}
}

func TestStatusLineShortcuts(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	tt.Type("测试撤销与重试")
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	// 把焦点移出自动聚焦的输入框，使窗口快捷键生效。
	if err := tt.Click("项目与会话"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if app.status != "已撤销上一轮" || !tt.HasText("已撤销上一轮") {
		t.Errorf("undo status %q, texts %q", app.status, tt.Texts())
	}
	// Undo 移除整个回合，而非仅末尾回复：不得留下孤立的用户
	// 消息，审批卡片也被清除。
	if len(app.messages) != 0 || app.approval != nil {
		t.Errorf("undo left %d messages, approval=%v", len(app.messages), app.approval)
	}
	// Undo 移除审批卡片，它把焦点送回输入框。
	if err := tt.Click("项目与会话"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyY)
	if len(app.messages) != 3 {
		t.Errorf("retry left %d messages, want 3", len(app.messages))
	}
	if !tt.HasText("测试撤销与重试") {
		t.Errorf("retry did not replay the prompt: %q", tt.Texts())
	}
}

func TestNewSessionClearsRetryPrompt(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	tt.Type("上一会话的问题")
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	if app.lastPrompt != "上一会话的问题" {
		t.Fatalf("lastPrompt = %q", app.lastPrompt)
	}
	app.newSession()
	if app.lastPrompt != "" || len(app.messages) != 0 {
		t.Fatalf("newSession left lastPrompt=%q messages=%d", app.lastPrompt, len(app.messages))
	}
	app.retry()
	if len(app.messages) != 0 || app.status != "没有可重试的消息" {
		t.Errorf("retry after newSession sent %d messages, status %q", len(app.messages), app.status)
	}
}

func TestThemeToggle(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	if app.light {
		t.Fatal("the initial palette should be dark")
	}
	if err := tt.Click("主题"); err != nil {
		t.Fatal(err)
	}
	if !app.light || !tt.HasText("已切换到浅色主题") {
		t.Errorf("light=%v, status=%q, texts %q", app.light, app.status, tt.Texts())
	}
	if err := tt.Click("主题"); err != nil {
		t.Fatal(err)
	}
	if app.light || !tt.HasText("已切换到深色主题") {
		t.Errorf("light=%v, status=%q, texts %q", app.light, app.status, tt.Texts())
	}
}

func TestApprovalKeyboardAndButtons(t *testing.T) {
	app := newTestChat()
	tt := ui.NewTester(app.view, 1180, 720)
	tt.Type("写文件")
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	if app.approval == nil {
		t.Fatal("no pending approval after the first send")
	}
	if !tt.HasText("需要批准") || !tt.HasText("write_file") {
		t.Errorf("approval card missing in %q", tt.Texts())
	}
	// 当输入框没有焦点时 Y 允许待处理的审批。
	if err := tt.Click("项目与会话"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyY)
	if app.approval != nil {
		t.Fatal("Y did not resolve the approval")
	}
	if !tt.HasText("✓ 已允许 write_file") {
		t.Errorf("allow result missing in %q", tt.Texts())
	}
}
