package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"example.com/argentgo/internal/llm"
	"example.com/argentgo/internal/prof"
)

// maybeCompact 实现轮次中的压缩边界。它只在工具批次之后运行，绝不会在工具调用与其结果之间运行。
// 目标窗口是 0.8 迟滞带减去摘要预留量，因此一次压缩就能缓解压力，而不是在下一次检查时再次触发。
func (s *runState) maybeCompact() {
	defer prof.Region(prof.RegionCompact).End()
	if s.compactor == nil || s.compactThreshold <= 0 {
		return
	}
	before := EstimateMessagesBatch(s.messages)
	// 压力观察（opt-in，app 层接线）：在压缩判定之前把当前消息与阈值交给
	// 观察者，使其能在接近阈值时提前在后台准备摘要。nil 时零调用。
	if s.compactObserve != nil {
		s.compactObserve(s.messages, s.compactThreshold)
	}
	if before <= s.compactThreshold {
		return
	}
	window := int(float64(s.compactThreshold)*compactionRecoveryBand) - summaryReserveTokens
	if window < minCompactWindow {
		window = minCompactWindow
	}
	compacted, changed := s.compactor.MaybeCompact(s.messages, window)
	if !changed || len(compacted) == 0 {
		return
	}
	s.messages = compacted
	// 摘要后的上下文是一个新窗口：清除按窗口划分的投递状态，
	// 使预算提醒能随着该窗口被填满而再次触发。
	s.resetBudgetReminder()
	// 压缩重写了历史，旧的剥离计数不再对应当前记录，归零避免重复对账。
	s.elidedOutputTokens = 0
	// 现在重新估算，使下一次迭代顶部的预算检查看到压缩后的历史，而非旧的超长历史。
	s.promptTokens = EstimateMessagesBatch(s.messages)
	s.emit(Event{Kind: EventNotice, Text: fmt.Sprintf(
		"compacted context: ~%d -> ~%d tokens (target %d)", before, s.promptTokens, window,
	)})
}

// appendUsageHistory 把一轮的（prompt+completion）用量计入有界历史。
// opt-in 关闭时立即返回：不追加、不分配，消息与事件流逐字节不变。
func (s *runState) appendUsageHistory(tokens int) {
	if !s.tokenForecast {
		return
	}
	if len(s.usageHistory) < usageHistoryLimit {
		s.usageHistory = append(s.usageHistory, tokens)
		return
	}
	// 窗口已满：丢弃最旧样本。历史在开启时以 usageHistoryLimit 为容量预分配，
	// 因此这里的搬移与覆写不会再次分配，长时间运行的内存占用有上界。
	copy(s.usageHistory, s.usageHistory[1:])
	s.usageHistory[len(s.usageHistory)-1] = tokens
}

// maybeForecastCompact 在请求前用最近若干轮用量外推下一轮，必要时提前触发一次压缩。
// 默认关闭、样本不足或不会超预算时都是空操作；每次运行最多触发一次，
// 避免同一段超预算趋势在每个轮次都重复告警。压缩复用上面的阈值边界，
// 因此调用点必须处于 tool_use/tool_result 已配对的轮末视图（见 loop.go 的请求前分支）。
func (s *runState) maybeForecastCompact() {
	if !s.tokenForecast || s.forecastCompacted || len(s.usageHistory) < 2 {
		return
	}
	forecast := ForecastNextTokens(s.usageHistory)
	used := s.usage.PromptTokens + s.usage.CompletionTokens
	budget := s.opts.Budget.MaxTotalTokens
	if !WillExceedBudget(forecast, used, budget) {
		return
	}
	s.forecastCompacted = true
	// SuggestTrimTokens 只用于提示文本：Compactor.MaybeCompact 接口（见 runner.go）
	// 没有 trim 参数，真正的压缩窗口由当前上下文大小决定，绝不把建议值硬传进去。
	trim := SuggestTrimTokens(used, forecast, budget)
	s.emit(Event{Kind: EventNotice, Text: fmt.Sprintf(
		"token budget forecast: ~%d used + ~%d forecast reaches %d; compacting early (suggest trim ~%d)",
		used, forecast, budget, trim,
	)})
	s.maybeCompact()
}

// advertisedSpecs 确定下一次请求的工具列表。没有过滤器时使用运行器的完整目录；
// 有过滤器时只公布允许的子集。授权仍然发生在 Run 中，绝不在这里。
// 最终列表在发送之前会针对当前模型的 schema 特性做投影。
func (s *runState) advertisedSpecs() []llm.ToolSpec {
	specs := s.tools.Specs()
	if s.opts.FilterSpecs != nil {
		specs = s.opts.FilterSpecs(specs)
	}
	// Code Mode DSL（#63）：由 agent 层直接公布，不经过工具注册表 wiring。
	// 执行在 callTool 拦截，每步仍走完整审批链。放在 FilterSpecs 之后，
	// 使沙箱/策略过滤器仍可收窄模型可见集（过滤器也可主动排除 code_mode）。
	if codeModeEnabled() && !hasToolSpec(specs, "code_mode") {
		specs = append(specs, codeModeSpec())
	}
	return projectSpecsForModel(specs, s.model)
}

// codeModeSpec 返回公布给模型的 code_mode 工具 schema（唯一真源）。
// 放在本文件是为了让新增的 codemode.go 只依赖标准库，不重复写出 module 路径。
func codeModeSpec() llm.ToolSpec {
	var spec llm.ToolSpec
	spec.Type = "function"
	spec.Function.Name = "code_mode"
	spec.Function.Description = "执行一段受约束工具脚本：一次调用顺序运行多个工具，减少往返。" +
		"steps 是有序数组，每项 {tool, args, as?}；args 字符串可用 {{steps.N.output}} 或 {{vars.name}} 引用前步结果。" +
		"无循环/条件/任意代码，最多 32 步，每步仍走审批与策略。"
	spec.Function.Parameters = json.RawMessage(`{"type":"object","properties":{"steps":{"type":"array","items":{"type":"object","properties":{"tool":{"type":"string"},"args":{"type":"object"},"as":{"type":"string"}},"required":["tool","args"]}}},"required":["steps"]}`)
	return spec
}

// hasToolSpec 报告工具列表里是否已有给定名字。
func hasToolSpec(specs []llm.ToolSpec, name string) bool {
	for _, spec := range specs {
		if spec.Function.Name == name {
			return true
		}
	}
	return false
}

// projectSpecsForModel 对每个非空的 Parameters 文档应用按模型系列的 schema 投影。
// 返回的切片始终是新的副本，因此投影请求绝不会修改工具集自身的规格目录。
func projectSpecsForModel(specs []llm.ToolSpec, model string) []llm.ToolSpec {
	compat := llm.CompatNone
	name := strings.ToLower(model)
	switch {
	case strings.Contains(name, "moonshot"), strings.Contains(name, "kimi"):
		compat = llm.CompatMoonshot
	case strings.Contains(name, "gemini"):
		compat = llm.CompatGemini
	}
	if compat == llm.CompatNone {
		return specs
	}

	out := make([]llm.ToolSpec, len(specs))
	copy(out, specs)
	for i := range out {
		raw := out[i].Function.Parameters
		if len(raw) == 0 {
			continue
		}
		projected := llm.ProjectToolSchema(string(raw), compat)
		if projected != string(raw) {
			out[i].Function.Parameters = json.RawMessage(projected)
		}
	}
	return out
}

// chat 用当前模型发起一次模型请求，并把答案增量转发给 onText。
// 事件的发出留给调用方，使失败的尝试可以重试，而不会把部分文本泄漏到操作人员的流中。
func (s *runState) chat(ctx context.Context, onText func(string)) (llm.Message, error) {
	defer prof.Region(prof.RegionAgentLoop).End()
	// 进程级暂停门：每次模型调用前的安全点。暂停时 park 在此，
	// ctx 取消只解除本运行，不改变全局暂停状态。
	if err := s.waitPaused(ctx); err != nil {
		return llm.Message{}, err
	}
	// 工具参数增量预览（默认开启）：在 ctx 中安装钩子，把每个参数片段作为
	// live-only 事件发出。事件不写入 JSONL，tool_start/tool_end 形状不变。
	if s.argDeltaEnabled {
		ids := make(map[int]string)
		ctx = llm.WithToolDeltaHook(ctx, func(d llm.ToolCallDelta) {
			if d.ID != "" {
				ids[d.Index] = d.ID
			}
			if d.Arguments == "" {
				return
			}
			id := ids[d.Index]
			if id == "" {
				id = fmt.Sprintf("pending-%d", d.Index)
			}
			s.emit(Event{
				Kind:         EventToolArgDelta,
				Turn:         s.turns,
				ToolCallID:   id,
				ToolName:     d.Name,
				ArgDelta:     d.Arguments,
				ToolArgIndex: d.Index,
			})
		})
	}
	// 推理增量转发：让思考块在回答之前建立。
	//
	// 不安装这个 hook 时，llm 只把 reasoning 累积到 reply.Reasoning，
	// 回合末才由 agent 一次性发出（见下方 EventReasoningDelta），而回答文本
	// 是逐 delta 实时转发的。结果是前端先渲染回答、后插思考——顺序与模型
	// 真实输出相反。这里逐片发出 EventReasoningDelta，使调用方先建立思考块。
	//
	// 为避免重复：hook 已发出的文本累积在 s.streamedReasoning 里，回合末那条
	// 整块事件只补发剩余后缀（通常为空）。
	ctx = llm.WithReasoningDeltaHook(ctx, func(delta string) {
		if delta == "" {
			return
		}
		s.streamedReasoning.WriteString(delta)
		s.emit(Event{
			Kind: EventReasoningDelta,
			Turn: s.turns,
			Text: delta,
		})
	})
	var streamed strings.Builder
	collect := func(delta string) {
		if delta == "" {
			return
		}
		streamed.WriteString(delta)
		if onText != nil {
			onText(delta)
		}
	}

	var reply llm.Message
	var err error
	// 字节回放（opt-in，app 层注入 ReplayBody）：仅在首轮、未使用过、且
	// Chatter 实现 RawChatter 时，用原始快照字节发起请求。任何失败都会清空
	// 回放状态，使后续轮次/重试回退到逐字节不变的普通 Chat 路径。
	if len(s.replayBody) > 0 && !s.replayUsed && s.turns == 0 {
		if raw, ok := s.opts.Chatter.(llm.RawChatter); ok {
			body := s.replayBody
			s.replayUsed = true
			s.replayBody = nil
			reply, err = raw.ChatRaw(ctx, s.model, body, collect)
		} else {
			// Chatter 不支持 raw（如 fake）：清空回放状态并回退普通路径。
			s.replayUsed = true
			s.replayBody = nil
			reply, err = s.chatNormal(ctx, collect)
		}
	} else {
		reply, err = s.chatNormal(ctx, collect)
	}
	if err != nil {
		return llm.Message{}, err
	}
	if reply.Role == "" {
		reply.Role = "assistant"
	}
	if reply.Content == "" && streamed.Len() > 0 {
		// 只做流式输出却忘记组装的客户端，仍应把操作人员已看到的文本写入记录。
		reply.Content = streamed.String()
	}
	return reply, nil
}

// chatNormal 走普通语义重建路径：修复工具配对视图后调用 Chatter.Chat。
func (s *runState) chatNormal(ctx context.Context, onText func(string)) (llm.Message, error) {
	// 修复交给提供方的记录*视图*：在恢复或批次中断之后，助手的 tool_use 可能丢失了结果，
	// 严格的提供方会拒绝这种情况。NormalizeToolPairing 是纯视图辅助函数，
	// 因此 s.messages 保持原始字节，只有外发的请求被修正。
	messages := NormalizeToolPairing(s.messages)
	return s.opts.Chatter.Chat(ctx, s.model, messages, s.specs, onText)
}

// 下面的两个负载类型镜像了 session.UsageRecord 和 session.SessionStats 的线上结构，
// 但不导入 session 包：agent 层保持无依赖。它们通过注入的 Recorder 写入，
// app 把 Recorder 接到 Session.Append。保持 JSON 字段名同步，
// 才能让 session.UsageRecords / LatestStats / AggregateStats 读回它们。
type sessionUsagePayload struct {
	Model  string `json:"model,omitempty"`
	Input  int    `json:"input"`
	Output int    `json:"output"`
	Cached int    `json:"cached,omitempty"`
	TS     string `json:"ts,omitempty"`
}

type sessionStatsPayload struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CachedTokens     int     `json:"cached_tokens,omitempty"`
	Calls            int     `json:"calls"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	CostSource       string  `json:"cost_source,omitempty"`
	Updated          string  `json:"updated,omitempty"`
}

// recordRunStats 把一次运行的累计 token/花费汇总持久化为一条 stats 记录。
// 每次运行一条记录，可使 session.AggregateStats 的求和操作语义在多次恢复后仍然正确；
// 逐次请求的事实由 account() 写入。
func (s *runState) recordRunStats() {
	source := ""
	if s.costKnown {
		// 花费由注入的价格表推导而来，从不由提供方线上协议报告，因此它始终是估算值。
		source = "estimated"
	}
	s.record("stats", sessionStatsPayload{
		PromptTokens:     s.usage.PromptTokens,
		CompletionTokens: s.usage.CompletionTokens,
		CachedTokens:     s.usage.CachedTokens,
		Calls:            s.turns,
		CostUSD:          s.costUSD,
		CostSource:       source,
		Updated:          time.Now().UTC().Format(time.RFC3339),
	})
}

// account 把一条回复的用量折算进运行总量并返回它。
//
// 提供方报告的用量优先；否则使用刚发送的提示和收到的答案的估算值，
// 这样即使客户端完全不报告用量，预算也能工作。
func (s *runState) account(reply llm.Message, promptEstimate int) (llm.Usage, int) {
	var usage llm.Usage
	if reply.Usage != nil {
		usage = *reply.Usage
	}
	if usage.PromptTokens <= 0 {
		usage.PromptTokens = promptEstimate
	}
	if usage.CompletionTokens <= 0 {
		usage.CompletionTokens = EstimateTokens(reply.Content)
	}
	s.usage.PromptTokens += usage.PromptTokens
	s.usage.CompletionTokens += usage.CompletionTokens
	// 缓存细分也要累加，否则累计统计里的 cached 恒为 0，
	// 与逐轮用量和运行总计的口径不一致（R23 真 bug 修复）。
	// 它不影响预算与成本：两者都只按 prompt+completion 计费，缓存 token 不重复计入。
	// 这是纯 additive 的 wire 兼容：Usage 本就有 omitempty 的缓存字段，这里只是把值填上。
	s.usage.CachedTokens += usage.CachedTokens
	s.usage.CacheWriteTokens += usage.CacheWriteTokens
	if price, ok := PriceFor(s.opts.Prices, s.model); ok {
		s.costUSD += price.Cost(usage)
		s.costKnown = true
	}
	// 每次运行一个观察器：随着花费累积，每个花费阈值只告警一次。
	for _, warning := range s.costWatch.Observe(s.costUSD) {
		s.emit(Event{Kind: EventNotice, Text: warning})
	}
	// 逐次请求的用量事实。在轮次中途写入（在任何终结助手记录之前），
	// 因此它绝不会改变 recorder 最后看到的是哪一行。
	s.record("usage", sessionUsagePayload{
		Model:  s.model,
		Input:  usage.PromptTokens,
		Output: usage.CompletionTokens,
		Cached: usage.CachedTokens,
		TS:     time.Now().UTC().Format(time.RFC3339),
	})
	// opt-in 开启时记录这一轮的用量供请求前预测使用；关闭时 appendUsageHistory 是空操作。
	// 这里用本轮的用量（而非累计总量）作为样本，使 ForecastNextTokens 的小窗口外推贴近"下一步"。
	s.appendUsageHistory(usage.PromptTokens + usage.CompletionTokens)
	return usage, usage.PromptTokens
}

// injectFollowUp 把"本应停止后再继续"的用户消息作为新轮次加入对话。
// 与 Steer 不同，它只在模型无工具调用、即将结束的分支被检查（见 loop.go），
// 使中途键入的消息能在回答完成后成为新的一轮，而不是打断当前轮。
// 通道为 nil 时零分配、返回 false（项目 TODO #122）。
func (s *runState) injectFollowUp() bool {
	if s.followUp == nil || s.followUp.ch == nil {
		return false
	}
	pending := s.followUp.drain()
	for _, text := range pending {
		s.messages = append(s.messages, llm.Message{Role: "user", Content: text})
		s.record("followup", text)
		s.emit(Event{Kind: EventNotice, Text: followUpNoticePrefix + text})
	}
	return len(pending) > 0
}

// injectSteering 把排队的纠正消息移入对话。额外的文本（例如一次性的卡住提示）
// 也走同一条用户轮次路径，载荷保持原始字符串。
func (s *runState) injectSteering(extra ...string) bool {
	return s.injectSteeringAs(nil, extra...)
}

// injectSteeringWithNudge 与 injectSteering 相同，但 one-off 的 extra 文本
// 默认开启时携带压缩存活标记（ARGENT_RETAIN_GUIDANCE=0 关闭）。排队的 steering 消息不受影响。
func (s *runState) injectSteeringWithNudge(extra ...string) bool {
	return s.injectSteeringAs(nudgePayload, extra...)
}

// injectSteeringAs 是两条路径的共用实现。payloadFor 为 nil 时所有消息使用
// 原始字符串载荷；非 nil 时它只应用于 extra（一次性提示），排队消息仍为原字符串。
func (s *runState) injectSteeringAs(payloadFor func(string) any, extra ...string) bool {
	pending := s.steer.drain()
	// 把已完成的后台子 agent 结果作为合成用户轮次抽取到本次运行中。
	// 投递以本次运行的唯一 owner 为键，而非深度：同级子 agent 共享相同深度，
	// 否则会窃取彼此的结果。深度保留在每个排队项上仅用于诊断。
	// 见 SubagentConfig.Background / BackgroundResults。
	if s.opts.Subagent != nil && s.opts.Subagent.Background != nil {
		pending = append(pending, s.opts.Subagent.Background.DrainFor(s.bgOwner)...)
	}
	if len(pending) > 0 {
		// 用户插话是一个新的情节边界：清空循环检测的事件水位与去重状态，
		// 使纠正之前的重复调用不再算进当前窗口（#52）。只在使用真实的
		// steering 消息时重置；一次性 nudge 不重置，否则同一情节会重复告警。
		s.loopWatermark = len(s.events)
		s.loopGuidance.Reset()
	}
	for _, text := range pending {
		s.messages = append(s.messages, llm.Message{Role: "user", Content: text})
		s.record("steer", text)
		s.emit(Event{Kind: EventNotice, Text: steeringNoticePrefix + text})
	}
	for _, text := range extra {
		s.messages = append(s.messages, llm.Message{Role: "user", Content: text})
		payload := any(text)
		if payloadFor != nil {
			payload = payloadFor(text)
		}
		s.record("steer", payload)
		s.emit(Event{Kind: EventNotice, Text: steeringNoticePrefix + text})
	}
	return len(pending)+len(extra) > 0
}

// budgetReminderPrefix 在记录中标记一条模型可见的预算提醒，
// 使测试和前端无需解析英文正文即可识别它。
const budgetReminderPrefix = "[budget reminder] "

// budgetReminderWindow 返回用于提醒的上下文占用窗口，以及本次运行是否启用提醒。
// 提醒以压缩阈值作为选择性启用的条件，它是循环管理的显式上下文边界：
// 未配置阈值的运行不改动其消息，因此默认行为（包括仅裁剪的 MaxContextTokens 路径）不变。
func (s *runState) budgetReminderWindow() (int, bool) {
	if s.compactThreshold > 0 {
		return s.compactThreshold, true
	}
	return 0, false
}

// resetBudgetReminder 在压缩后清除按窗口划分的投递状态。下一次检查会把摘要后的上下文
// 当作一个新窗口，并可以再次播报其层级。
func (s *runState) resetBudgetReminder() {
	s.reminderDelivered = nil
	s.reminderWindow = 0
}

// maybeBudgetReminder 在当前上下文占用率跨越新里程碑时，向 s.messages 追加一条模型可见的提醒。
// 它以只读方式复用纯决策层（BudgetTier/ShouldRemind），对没有配置窗口的运行是空操作。
//
// 该提醒是一条独立的 "user" 轮次，与控制/错误指引注入器类似：调用方在循环顶部、
// 停止检查和裁剪之后、记录处于配对的轮末视图时调用它。这个位置保证了消息会在下一次请求中
// 真正被发送（模型会读到它并自行收尾），同时不会拆散 tool_use/tool_result 对，
// 也不会改变任何停止语义。
func (s *runState) maybeBudgetReminder() {
	window, ok := s.budgetReminderWindow()
	if !ok || window <= 0 {
		return
	}
	if s.reminderDelivered == nil {
		s.reminderDelivered = make(map[int]bool)
	}
	// 不同的窗口大小（压缩后全新的 run state，或配置发生变化）意味着新窗口；
	// ShouldRemind 随后会清除投递记录，并允许相同层级再次告警。
	newWindow := s.reminderWindow != window
	s.reminderWindow = window

	curTier := BudgetTier(s.promptTokens, window)
	// delivered 恰好保存已播报的层级，因此其最大值就是决策层应比较的上一层级。
	prevTier := 0
	for tier := range s.reminderDelivered {
		if tier > prevTier {
			prevTier = tier
		}
	}
	if !ShouldRemind(prevTier, curTier, s.reminderDelivered, newWindow) {
		return
	}

	text := budgetReminderPrefix + BudgetReminderText(window-s.promptTokens, window)
	s.messages = append(s.messages, llm.Message{Role: "user", Content: text})
	s.emit(Event{Kind: EventBudgetReminder, Turn: s.turns, Text: text})
}

// maxParallel 是只读批次的 worker 数量。
func (s *runState) maxParallel() int {
	if s.opts.MaxParallel <= 1 {
		return 1
	}
	return s.opts.MaxParallel
}

// mutating 报告某工具是否会改变状态、因而需要审批。
func (s *runState) mutating(name string) bool {
	if s.opts.Mutating != nil {
		return s.opts.Mutating(name)
	}
	if len(s.opts.MutatingTools) > 0 {
		for _, candidate := range s.opts.MutatingTools {
			if candidate == name {
				return true
			}
		}
		return false
	}
	for _, candidate := range defaultMutatingTools {
		if candidate == name {
			return true
		}
	}
	return false
}

func (s *runState) needsApproval(name string) bool {
	return s.opts.Approve != nil && s.mutating(name)
}

func (s *runState) budgetBreach() (string, string, bool) {
	return s.opts.Budget.Breach(s.usage, s.promptTokens, s.costUSD, s.costKnown)
}

// result 把本次运行快照为公开的 Result 类型。
func (s *runState) result(stopped string) Result {
	return Result{
		Text:     s.lastText,
		Messages: append([]llm.Message(nil), s.messages...),
		Usage:    s.usage,
		Turns:    s.turns,
		Stopped:  stopped,
	}
}

// appendAbortedAssistant 在被取消的运行上留下一条终结的助手轮次。
// 没有它，从最后一条助手消息推断结果的消费者会看到一个工具使用轮次（或根本没有助手消息），
// 而非中止。只有记录发生变化：Result.Stopped 仍为 StopCancelled。
func (s *runState) appendAbortedAssistant() {
	aborted := llm.Message{
		Role:         "assistant",
		Content:      "Operation aborted",
		FinishReason: "aborted",
	}
	s.messages = append(s.messages, aborted)
	s.record("assistant", aborted)
}

// emit 投递一个事件，打上子 agent 深度标记，并把文本增量镜像到旧版 Out 写入器。
//
// 记录与投递被刻意分离：eventsMu 只保护追加操作，
// 因此缓慢的 emitFn（管道写入、SSE 刷新、UI 渲染）绝不会阻塞进度回调或轮次边界的记录。
// 投递由追加顺序票号门控，使 emitFn 观察到的事件顺序与追加顺序完全一致，即使有多个并发发出者。
func (s *runState) emit(event Event) {
	event.Depth = s.depth
	// 前端可能想显示"N 条排队"的边界事件会携带控制消息积压的快照。
	// 这是非抽取式的读取，因此报告数量绝不会消费排队的纠正消息。
	// 其他所有事件种类保持零值。Pending 是 nil 安全的，因此没有 steering 的 runState 也没问题。
	switch event.Kind {
	case EventTurnStart, EventTurnEnd, EventStop:
		if s.steer != nil {
			event.PendingMessages = s.steer.Pending()
		}
	}
	// sync.Once 使 emit 在未经 newRunState 构建的 runState 上仍可用。
	s.emitOnce.Do(func() { s.emitCond = sync.NewCond(&s.emitSendMu) })

	s.eventsMu.Lock()
	seq := s.emitSeq
	s.emitSeq++
	s.events = append(s.events, event)
	s.eventsMu.Unlock()

	s.emitSendMu.Lock()
	for s.emitDelivered != seq {
		s.emitCond.Wait()
	}
	if event.Kind == EventTextDelta && s.opts.Out != nil {
		_, _ = io.WriteString(s.opts.Out, event.Text)
	}
	if s.emitFn != nil {
		s.emitFn(event)
	}
	s.emitDelivered++
	s.emitCond.Broadcast()
	s.emitSendMu.Unlock()
}

// eventsSnapshot 在 eventsMu 下复制已记录的事件。调用方获得自己的切片，
// 因此 worker 之后的追加不会改变它们观察到的内容。
func (s *runState) eventsSnapshot() []Event {
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	return append([]Event(nil), s.events...)
}

// record 持久化一条记录项。recorder 失败绝不会停止运行。
func (s *runState) record(kind string, payload any) {
	if s.rec == nil {
		return
	}
	s.recordMu.Lock()
	_ = s.rec.Append(kind, payload)
	s.recordMu.Unlock()
}

// reasoningSuffix 返回 full 相对 streamed 尚未发出的后缀。
//
// 流式路径下 streamed 是 full 的前缀，后缀通常为空；不流式时 streamed 为空，
// 后缀即全文（行为与流式化之前一致）。若提供方在流中途重写/修正了推理文本
// （streamed 不是 full 的前缀），退回发出全文——宁可重复一次，也不能丢失思考。
func reasoningSuffix(streamed, full string) string {
	if full == "" {
		return ""
	}
	if streamed == "" {
		return full
	}
	if strings.HasPrefix(full, streamed) {
		return full[len(streamed):]
	}
	return full
}
