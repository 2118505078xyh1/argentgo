package app

// 本文件把「agent.Event → tui.Event 的投影完整性」变成 CI 断言。
//
// 背景：事件类型被定义了三处（agent 是真相、tui 是前端子集、session 是
// 持久化视图），投影靠 AgentToTUIEvent 手写。这种结构本身没问题，但缺少
// 守卫时，在 agent.Event 上新增一个字段、忘了在投影里搬运，会编译通过、
// 测试全绿、字段静默丢失——正是最难排查的一类缺陷。
//
// 两道守卫：
//  1. TestAgentEventFieldsAreAccountedFor：反射遍历 agent.Event 的每个字段，
//     要求它要么有同名 tui 字段，要么在 notProjected 表里写明「为什么不投影」。
//     新增字段未做决定即红灯。
//  2. TestAgentEventProjectionCarriesFields：对每条声明为「已投影」的映射，
//     真的构造一个带非零值的 agent.Event，跑一遍 AgentToTUIEvent，断言值到达
//     了 tui.Event 的目标字段。防止「字段名对了但投影里忘了赋值」。

import (
	"reflect"
	"testing"

	"example.com/argentgo/internal/agent"
	"example.com/argentgo/internal/llm"
	"example.com/argentgo/internal/tui"
)

// fieldProjection 描述 agent.Event 的一个字段如何到达前端。
//
// 当 TUIField 为空时，表示该字段有意不进入 tui.Event，Reason 必须说明原因。
// 当 TUIField 非空时，它必须是 tui.Event 上真实存在的字段名，且 Kind 指明
// 该映射在哪种事件种类下生效（空表示与种类无关）。
type fieldProjection struct {
	AgentField string
	TUIField   string
	Kind       agent.EventKind
	Reason     string
}

// eventProjections 是 agent.Event 每个字段的去向清单。
//
// 新增 agent.Event 字段时必须在这里做一次显式决定：要么加一行映射，
// 要么加一行「不投影 + 原因」。这是本文件存在的全部意义。
var eventProjections = []fieldProjection{
	// —— 直接同名搬运 ——
	{AgentField: "Kind", TUIField: "Kind"},
	{AgentField: "ToolCallID", TUIField: "ToolCallID", Kind: agent.EventToolStart},
	{AgentField: "ToolName", TUIField: "ToolName", Kind: agent.EventToolStart},
	{AgentField: "Args", TUIField: "Args", Kind: agent.EventToolStart},
	{AgentField: "Output", TUIField: "Output", Kind: agent.EventToolEnd},
	{AgentField: "IsError", TUIField: "IsError", Kind: agent.EventToolEnd},
	{AgentField: "DurationMS", TUIField: "DurationMS", Kind: agent.EventToolEnd},

	// —— 换名 / 换形态搬运 ——
	{AgentField: "Text", TUIField: "Reasoning", Kind: agent.EventReasoningDelta,
		Reason: "推理块正文以 Reasoning 承载"},
	{AgentField: "Err", TUIField: "Detail", Kind: agent.EventError,
		Reason: "已脱敏的错误文本进 Detail"},
	{AgentField: "Usage", TUIField: "PromptTokens", Kind: agent.EventUsage,
		Reason: "拆成 PromptTokens/CompletionTokens/CachedTokens 三个计数"},
	{AgentField: "Retry", TUIField: "RetryReason", Kind: agent.EventRetry,
		Reason: "RetryInfo 拆成 RetryReason/RetryAttempt/RetryMax/RetryWaitMS"},
	{AgentField: "StartedAtMS", TUIField: "ReasoningDurationMS", Kind: agent.EventReasoningDelta,
		Reason: "与 FinishedAtMS 相减得到推理墙钟时长"},

	// —— 有意不进入 TUI ——
	{AgentField: "Turn", Reason: "轮次序号只用于统计与日志，TUI 由 turn_start/turn_end 边界事件表达"},
	{AgentField: "Depth", Reason: "子 agent 嵌套深度属于 subagent 特性，TUI 不展示层级缩进"},
	{AgentField: "Intent", Reason: "模型给工具调用写的意图字符串用于事后审计，不进实时 UI"},
	{AgentField: "TotalUsage", Reason: "TUI 只展示本轮增量用量，累计值由 session 侧统计"},
	{AgentField: "Failure", Reason: "失败分类用于路由（可重试/需用户处理），TUI 已从 Detail 拿到脱敏文本"},
	{AgentField: "Reason", Reason: "停止原因字符串已在 stop 事件上展示，重试原因走 Retry.Reason"},
	{AgentField: "PendingMessages", Reason: "排队消息数由编辑器自己展示，不属事件流语义"},
	{AgentField: "Checkpoint", Reason: "检查点元数据供 session 恢复使用，无 UI 形态"},
	{AgentField: "FinishedAtMS", Reason: "与 StartedAtMS 合并为 ReasoningDurationMS，不单独投影"},
	{AgentField: "Partial", Reason: "被截断前缀的标记，TUI 的 partial 走 EventAttempt 通路"},
	{AgentField: "PartialStopReason", Reason: "同上，停止原因文案由 EventAttempt 承载"},
	{AgentField: "PartialModel", Reason: "同上，模型名由 attempt 徽章展示"},
	{AgentField: "PartialTruncated", Reason: "同上，截断标记由 attempt 徽章展示"},
	{AgentField: "ArgDelta", Reason: "live-only 流式参数片段，TUI 工具卡片用完整参数，显式忽略"},
	{AgentField: "ToolArgIndex", Reason: "并发调用的槽位号，只服务 live-only 的 ArgDelta 通路"},
}

// TestAgentEventFieldsAreAccountedFor 保证 agent.Event 的每个字段都在
// eventProjections 里做过显式决定。新增字段而不更新本表会失败。
func TestAgentEventFieldsAreAccountedFor(t *testing.T) {
	agentType := reflect.TypeOf(agent.Event{})
	tuiType := reflect.TypeOf(tui.Event{})

	declared := make(map[string]fieldProjection, len(eventProjections))
	for _, p := range eventProjections {
		if _, dup := declared[p.AgentField]; dup {
			t.Errorf("agent.Event.%s 在 eventProjections 里重复声明", p.AgentField)
		}
		declared[p.AgentField] = p
	}

	// 1) 每个 agent 字段都必须有决定。
	for i := 0; i < agentType.NumField(); i++ {
		name := agentType.Field(i).Name
		if _, ok := declared[name]; !ok {
			t.Errorf("agent.Event.%s 没有投影决定：在 internal/app/event_projection_test.go 的 "+
				"eventProjections 里加一行——要么映射到 tui.Event 的字段，要么写明为什么不投影", name)
		}
	}

	// 2) 不能给不存在的 agent 字段做决定（改名后遗留的僵尸条目）。
	for name := range declared {
		if _, ok := agentType.FieldByName(name); !ok {
			t.Errorf("eventProjections 声明了 agent.Event.%s，但该字段已不存在", name)
		}
	}

	// 3) 每个「已投影」的目标字段必须在 tui.Event 上真实存在。
	for _, p := range eventProjections {
		if p.TUIField == "" {
			if p.Reason == "" {
				t.Errorf("agent.Event.%s 声明不投影，但没有写原因", p.AgentField)
			}
			continue
		}
		if _, ok := tuiType.FieldByName(p.TUIField); !ok {
			t.Errorf("agent.Event.%s 映射到 tui.Event.%s，但后者不存在", p.AgentField, p.TUIField)
		}
	}
}

// TestAgentEventProjectionCarriesFields 对每条「已投影」映射做真实搬运验证。
//
// 做法：把 agent 侧字段设成该类型的非零值，跑 AgentToTUIEvent，断言 tui 侧
// 目标字段确实非零。这能抓住「字段名写对了、投影里忘了赋值」这类缺陷，
// 而纯反射只能抓住「字段不存在」。
func TestAgentEventProjectionCarriesFields(t *testing.T) {
	// 每个用例构造一个只设置单个字段的事件，验证它真的被搬过去。
	cases := []struct {
		name string
		in   agent.Event
		get  func(tui.Event) any
	}{
		{
			name: "tool_start.ToolCallID",
			in:   agent.Event{Kind: agent.EventToolStart, ToolCallID: "call-1"},
			get:  func(e tui.Event) any { return e.ToolCallID },
		},
		{
			name: "tool_start.ToolName",
			in:   agent.Event{Kind: agent.EventToolStart, ToolName: "read"},
			get:  func(e tui.Event) any { return e.ToolName },
		},
		{
			name: "tool_start.Args",
			in:   agent.Event{Kind: agent.EventToolStart, Args: `{"path":"a.go"}`},
			get:  func(e tui.Event) any { return e.Args },
		},
		{
			name: "tool_end.Output",
			in:   agent.Event{Kind: agent.EventToolEnd, Output: "file contents"},
			get:  func(e tui.Event) any { return e.Output },
		},
		{
			name: "tool_end.IsError",
			in:   agent.Event{Kind: agent.EventToolEnd, IsError: true},
			get:  func(e tui.Event) any { return e.IsError },
		},
		{
			name: "tool_end.DurationMS",
			in:   agent.Event{Kind: agent.EventToolEnd, DurationMS: 1234},
			get:  func(e tui.Event) any { return e.DurationMS },
		},
		{
			name: "reasoning_delta.Text",
			in:   agent.Event{Kind: agent.EventReasoningDelta, Text: "thinking..."},
			get:  func(e tui.Event) any { return e.Reasoning },
		},
		{
			name: "reasoning_delta.StartedAtMS",
			// 时长只在两个时刻都有效时才计算。
			in: agent.Event{
				Kind:         agent.EventReasoningDelta,
				StartedAtMS:  1_700_000_000_000,
				FinishedAtMS: 1_700_000_002_500,
			},
			get: func(e tui.Event) any { return e.ReasoningDurationMS },
		},
		{
			name: "error.Err",
			in:   agent.Event{Kind: agent.EventError, Err: "provider returned 500"},
			get:  func(e tui.Event) any { return e.Detail },
		},
		{
			name: "usage.Usage",
			in: agent.Event{Kind: agent.EventUsage, Usage: llm.Usage{
				PromptTokens: 11, CompletionTokens: 22, CachedTokens: 33,
			}},
			get: func(e tui.Event) any { return e.PromptTokens },
		},
		{
			name: "retry.Retry",
			in: agent.Event{Kind: agent.EventRetry, Retry: &agent.RetryInfo{
				Reason: "rate_limited", Attempt: 2, MaxAttempts: 5, DelayMS: 900,
			}},
			get: func(e tui.Event) any { return e.RetryReason },
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := AgentToTUIEvent(c.in)
			if !ok {
				t.Fatalf("%s: 投影返回 ok=false，事件被整条丢弃", c.name)
			}
			if v := c.get(got); isZeroValue(v) {
				t.Errorf("%s: 目标字段为零值，agent 侧的非零值没有搬过去（got %+v）", c.name, got)
			}
		})
	}
}

// TestAgentEventProjectionDropsNothingSilently 守住「未映射种类必须显式返回
// false」：AgentToTUIEvent 的默认分支不能返回 (零值, true)，否则前端会收到
// 一条 Kind 为空、无法渲染的事件。
func TestAgentEventProjectionDropsNothingSilently(t *testing.T) {
	// tool_arg_delta 是已知的 live-only 通路，TUI 有意忽略。
	if _, ok := AgentToTUIEvent(agent.Event{Kind: agent.EventToolArgDelta, ArgDelta: "x"}); ok {
		t.Error("tool_arg_delta 应被 TUI 显式忽略")
	}
	// 未知种类同样必须被丢弃，而不是产生空 Kind 事件。
	if got, ok := AgentToTUIEvent(agent.Event{Kind: "not_a_real_kind"}); ok {
		t.Errorf("未知种类应被丢弃，却返回了 %+v", got)
	}
}

// isZeroValue 报告一个装箱后的值是否是其类型的零值。
func isZeroValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.IsZero()
}
