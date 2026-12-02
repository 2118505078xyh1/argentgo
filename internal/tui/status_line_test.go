package tui

import (
	"strings"
	"testing"
	"time"
)

// 审批阻塞运行，必须在固定位置持续可见：只在 transcript 里出现的话，
// 用户往上翻历史时完全看不到它。
func TestStatusLineAnnouncesPendingApproval(t *testing.T) {
	m := New(Config{})
	m.pending = &approvalRequest{name: "bash"}
	got, style := m.statusMessageLocked()
	if !strings.Contains(got, "bash") {
		t.Fatalf("status = %q, want it to name the tool", got)
	}
	if style != m.palette.warning() {
		t.Errorf("style = %+v, want the warning style", style)
	}
}

// 审批优先于通知与普通状态：即使有更“新”的通知，也不能把审批盖掉。
func TestStatusLineApprovalBeatsNotice(t *testing.T) {
	m := New(Config{})
	m.appendNoticeLocked("something happened")
	m.pending = &approvalRequest{name: "edit"}
	got, _ := m.statusMessageLocked()
	if !strings.Contains(got, "edit") {
		t.Fatalf("status = %q, want the approval to win over the notice", got)
	}
}

// 多个待审批时必须报出排队数，否则用户以为只有一个。
func TestStatusLineReportsApprovalQueueDepth(t *testing.T) {
	m := New(Config{})
	m.pending = &approvalRequest{name: "bash"}
	m.approvalQueue = []approvalRequest{{name: "edit"}, {name: "write"}}
	got, _ := m.statusMessageLocked()
	if !strings.Contains(got, "2") {
		t.Fatalf("status = %q, want the queue depth", got)
	}
}

// 工作态与空闲态的 Ctrl+C 语义完全不同，必须常驻显示，不能让用户猜。
func TestStatusLineShowsCtrlCSemanticsPerState(t *testing.T) {
	m := New(Config{})
	m.working = true
	m.convStartAt = m.now().Add(-2 * time.Second)
	working, _ := m.statusMessageLocked()
	if !strings.Contains(working, tuiText(m.locale, "ctrl_c_stop")) {
		t.Errorf("working status = %q, want the stop hint", working)
	}
	if strings.Contains(working, tuiText(m.locale, "ctrl_c_quit")) {
		t.Errorf("working status = %q must not claim Ctrl+C quits", working)
	}

	m.working = false
	idle, _ := m.statusMessageLocked()
	if !strings.Contains(idle, tuiText(m.locale, "ctrl_c_quit")) {
		t.Errorf("idle status = %q, want the quit hint", idle)
	}
	if strings.Contains(idle, tuiText(m.locale, "ctrl_c_stop")) {
		t.Errorf("idle status = %q must not claim Ctrl+C stops", idle)
	}
}

// 长任务里实时耗时的唯一作用是判断“还在动还是卡住了”。
func TestStatusLineShowsLiveElapsedWhileWorking(t *testing.T) {
	m := New(Config{})
	m.working = true
	m.convStartAt = m.now().Add(-90 * time.Second)
	got, _ := m.statusMessageLocked()
	if !strings.Contains(got, formatDuration(90*time.Second)) {
		t.Fatalf("status = %q, want the 90s elapsed marker", got)
	}

	// 尚未开始本轮时不能凭空显示 0s。
	m.convStartAt = time.Time{}
	got, _ = m.statusMessageLocked()
	if strings.Contains(got, "0s") {
		t.Errorf("status = %q must not show an elapsed marker before the turn starts", got)
	}
}

// 退出已武装时必须提示“再按一次”，且用警告色区别于普通状态。
func TestStatusLineShowsArmedQuit(t *testing.T) {
	m := New(Config{})
	m.quitArmedAt = m.now()
	got, style := m.statusMessageLocked()
	if !strings.Contains(got, tuiText(m.locale, "quit_armed")) {
		t.Fatalf("status = %q, want the armed-quit prompt", got)
	}
	if style != m.palette.warning() {
		t.Errorf("style = %+v, want the warning style", style)
	}

	// 超出确认窗口后回到普通就绪状态。
	m.quitArmedAt = m.now().Add(-quitConfirmWindow - time.Second)
	got, _ = m.statusMessageLocked()
	if strings.Contains(got, tuiText(m.locale, "quit_armed")) {
		t.Errorf("status = %q must drop the armed prompt after the window", got)
	}
}
