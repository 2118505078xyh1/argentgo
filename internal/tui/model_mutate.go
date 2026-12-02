package tui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// 工具输出在进入模型时就被限制：单次读取生成的
// 文件不得把 100 MB 钉在内存中直到进程退出。
// 头+尾窗口同时保留有趣的开头和最后几行（错误
// 通常在那里）。截断感知字节和行，且绝不在
// UTF-8 rune 中间切开。
const (
	maxToolOutputBytes = 64 << 10
	maxToolOutputLines = 2000

	// markerReserve 为 "[…N 字节省略…]" 标记预留空间，使存储的
	// 字符串即使追加提示后仍在 maxToolOutputBytes 之内。
	markerReserve = 64
)

// SetPromptStore 给输入编辑器装上可选的持久化提示历史。
// 传 nil（默认）时编辑器不接触文件系统，行为与接线之前逐字节一致。
// 非 nil 时容错加载磁盘内容，并把最近 200 条按旧→新灌入内存环，
// 使重启后的第一次 Up 就能召回旧输入。加载/恢复的失败被吞掉：
// 历史只是便利功能，绝不能因为一个坏文件阻止 TUI 启动。
// 从任何 goroutine 调用都安全（由 Model.mu 保护）。
func (m *Model) SetPromptStore(s *PromptStore) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.editor.store = s
	if s == nil {
		return
	}
	_ = s.Load()
	m.editor.SeedHistory(s.Recent(200))
}

// AppendAttempt 向记录添加未提交的尝试徽章。
func (m *Model) AppendAttempt(kind AttemptKind, detail string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appendAttemptLocked(kind, detail)
}

func (m *Model) appendAttemptLocked(kind AttemptKind, detail string) {
	m.flushStreamLocked()
	m.entries = append(m.entries, Entry{Kind: EntryNotice, Attempt: kind, Text: detail})
	m.version++
	m.markDirtyLocked()
}

// SetStatus 在状态行显示一条短暂的信息消息。
func (m *Model) SetStatus(text string) {
	m.mu.Lock()
	m.setStatusLocked(text)
	m.mu.Unlock()
}

// SetStatusSeverity 显示一条带显式严重度的短暂消息。
// 高严重度通知在存活期间优先于信息性通知。
func (m *Model) SetStatusSeverity(sev Severity, text string) {
	m.mu.Lock()
	m.setStatusSeverityLocked(sev, text)
	m.mu.Unlock()
}

// Scroll 把记录向后（正）或向底部（负）滚动。
func (m *Model) Scroll(delta int) {
	m.mu.Lock()
	m.scrollByLocked(delta)
	m.mu.Unlock()
}

// transcriptMetricsLocked 返回纯滚动算术所需的输入。
// Paint 每帧缓存已渲染的行数和视口高度；在
// 首次绘制之前（或刚追加条目之后）我们重新推导一个计数，
// 使按键仍能滚动，而不会被钳制到陈旧的零。
func (m *Model) transcriptMetricsLocked() (total, viewport int) {
	total, viewport = m.bodyLines, m.bodyH
	if viewport <= 0 {
		viewport = 10
	}
	if total <= 0 || m.version != m.bodyVersion {
		total = 0
		if len(m.entries) > 0 {
			width := m.bodyW
			if width <= 0 {
				width = 80
			}
			total = len(m.renderBodyLocked(width))
		}
	}
	return total, viewport
}

func (m *Model) scrollByLocked(delta int) {
	m.markDirtyLocked()
	total, viewport := m.transcriptMetricsLocked()
	m.scroll = scrollTranscript(m.scroll, delta, total, viewport)
	if m.showTasks {
		m.tasksScroll = clampScroll(m.tasksScroll+delta, len(m.tasks))
	}
	if m.showPlan {
		max := 0
		if m.plan != nil {
			max = len(m.plan.Steps) + 1
		}
		m.planScroll = clampScroll(m.planScroll+delta, max)
	}
	if m.showWorkspace {
		m.workspaceScroll = clampScroll(m.workspaceScroll+delta, maxInt(len(m.workspace)-1, 0))
		m.previewScroll = clampScroll(m.previewScroll+delta, len(m.previewLines))
	}
	if m.showSessions {
		m.sessionsScroll = clampScroll(m.sessionsScroll+delta, maxInt(len(m.sessions)-1, 0))
	}
	if m.showCommands {
		count := 0
		if m.completion != nil {
			count = m.completion.Count()
		}
		m.commandsScroll = clampScroll(m.commandsScroll+delta, maxInt(count-1, 0))
	}
}

// clampCommandsScrollLocked 让命令光标始终落在滚动视口内，
// 与会话栏的 clampSessionScrollLocked 行为一致。
func (m *Model) clampCommandsScrollLocked() {
	visible := maxInt(m.bodyH/4-1, 1)
	if m.commandsCursor < m.commandsScroll {
		m.commandsScroll = m.commandsCursor
	}
	if m.commandsCursor >= m.commandsScroll+visible {
		m.commandsScroll = m.commandsCursor - visible + 1
	}
}

func (m *Model) clampSessionScrollLocked() {
	visible := maxInt(m.bodyH/4-1, 1)
	if m.sessionsCursor < m.sessionsScroll {
		m.sessionsScroll = m.sessionsCursor
	}
	if m.sessionsCursor >= m.sessionsScroll+visible {
		m.sessionsScroll = m.sessionsCursor - visible + 1
	}
}

func (m *Model) setStatusLocked(text string) {
	m.setStatusSeverityLocked(SeverityInfo, text)
}

// setStatusSeverityLocked 发布一条状态通知。空文本退休所有
// 存活的通知，保留旧 setStatusLocked("") "清空状态行"
// 在提交时和动作成功后使用的行为。
func (m *Model) setStatusSeverityLocked(sev Severity, text string) {
	if text == "" {
		clearNoticeStack(&m.notices)
		m.status, m.statusAt = "", time.Time{}
		m.markDirtyLocked()
		return
	}
	now := m.now()
	switch sev {
	case SeverityInfo:
		m.notices.ReportInfo(text, DefaultNoticeTTL, now)
	case SeverityWarn:
		m.notices.ReportWarn(text, DefaultNoticeTTL, now)
	case SeverityError:
		m.notices.ReportError(text, DefaultNoticeTTL, now)
	default:
		m.notices.Push(sev, text, DefaultNoticeTTL, now)
	}
	m.markDirtyLocked()
}

// clearNoticeStack 退休所有存活通知而不重建栈，因此
// 其中的互斥锁从不被复制，序号保持唯一。
func clearNoticeStack(s *NoticeStack) {
	s.mu.Lock()
	s.notices = nil
	s.mu.Unlock()
}

// PruneNotices 退休 TTL 已过的通知。run 循环每次 tick
// 调用它，使过期不依赖状态行的重绘。
func (m *Model) PruneNotices(now time.Time) {
	m.mu.Lock()
	if m.notices.Prune(now) > 0 {
		m.markDirtyLocked()
	}
	m.mu.Unlock()
}

// AppendUser 添加一个用户块。
func (m *Model) AppendUser(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appendUserLocked(text)
}

func (m *Model) appendUserLocked(text string) {
	m.flushStreamLocked()
	m.entries = append(m.entries, Entry{Kind: EntryUser, Text: text})
	m.version++
	m.markDirtyLocked()
	m.scroll = 0
}

func attemptFromFailed(failed bool) AttemptKind {
	if failed {
		return AttemptFailed
	}
	return ""
}

// SetBindings 注入用户自定义的键位覆盖表。传 nil 或空表时恢复默认分派
// （主 switch 逐字节不变）。重绑定通过"把动作翻译回默认键再走主 switch"
// 执行，因此覆盖表里的键串须是规范形式（见 Key.Canonical / ParseKeySpec）。
func (m *Model) SetBindings(b Bindings) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(b) == 0 {
		m.bindings = nil
		return
	}
	m.bindings = b
}

// SetTranscript 用一批历史条目整体替换当前 transcript。它用于 resume /
// --session / 会话栏切换时把旧会话的对话呈现出来——此前 entries 只由本轮
// 开始的流增量与实时事件填充，导致 resume 首屏只有欢迎卡。
//
// 调用方须传已经投影好的 tui.Entry（tui 不 import session，依赖方向单向）。
// 传入的切片会被复制，调用方后续修改不影响模型。替换后滚动到顶部（最新
// 消息在正文末尾，由渲染层决定初始视口）。
func (m *Model) SetTranscript(entries []Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flushStreamLocked()
	m.entries = append([]Entry(nil), entries...)
	m.version++
	m.markDirtyLocked()
	m.scroll = 0
}

// AppendReasoning 添加（或扩展）一个推理块。
func (m *Model) AppendReasoning(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appendReasoningLocked(text)
}

// appendReasoningLocked 是 AppendReasoning 的持锁内核，供已持有 m.mu 的
// 调用方（如 HandleEvent）直接调用，避免自锁死锁。调用方必须持有 m.mu。
func (m *Model) appendReasoningLocked(text string) {
	m.appendReasoningWithDurationLocked(text, 0)
}

// appendReasoningWithDurationLocked 与 appendReasoningLocked 相同，但允许调用方
// 传入推理的真实墙上时长。渲染层用 thinkingAt/thinkingEnd 的差值展示时长；
// 预先填好这两个字段可避免首帧才打时间戳导致"0ms"。duration<=0 时退回旧行为
// （首帧计时），因此没有计时的推理事件帧字节不变。调用方须持有 m.mu。
func (m *Model) appendReasoningWithDurationLocked(text string, duration time.Duration) {
	// 先 flush 已缓冲的回答文本：思考是在回答之后到达的（旧路径），
	// 不能把它合进上一轮的 assistant 块。
	m.flushStreamLocked()
	if n := len(m.entries); n > 0 && m.entries[n-1].Kind == EntryReasoning {
		m.entries[n-1].Text += text
	} else {
		entry := Entry{Kind: EntryReasoning, Text: text}
		if duration > 0 {
			entry.thinkingEnd = m.now() // 固定结束时刻，之后不再随帧变化
			entry.thinkingAt = entry.thinkingEnd.Add(-duration)
		}
		// 关键：思考块必须排在它所属的回答之前。流式路径下，llm 会先发
		// reasoning delta、后发 text delta，因此自然有序；但若先到了回答
		// （例如回合末整块补发、或 provider 不流式推理），直接 append 会让
		// 思考显示在回答下面，与模型真实输出顺序相反。
		//
		// 这里把它插到尾部那条 live 回答之前；没有 live 回答时就是普通 append。
		if n := len(m.entries); n > 0 && m.entries[n-1].live && m.entries[n-1].Kind == EntryAssistant {
			m.entries = append(m.entries, Entry{})
			copy(m.entries[n:], m.entries[n-1:])
			m.entries[n-1] = entry
		} else {
			m.entries = append(m.entries, entry)
		}
	}
	m.version++
	m.markDirtyLocked()
}

// AppendTool 添加一个已完成或运行中的工具调用。输出在这里、在入口处
// 受限，使单个条目绝无法在内存中钉住无界字符串。
func (m *Model) AppendTool(name, args, output string, failed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flushStreamLocked()
	m.entries = append(m.entries, Entry{
		Kind:    EntryTool,
		Name:    name,
		Args:    args,
		Output:  truncateToolOutput(output),
		Failed:  failed,
		Attempt: attemptFromFailed(failed),
	})
	m.version++
	m.markDirtyLocked()
	m.scroll = 0
}

// truncateToolOutput 保留输出的头尾窗口，丢弃
// 中间。同时强制字节和行预算，且每次切割都落在
// UTF-8 rune 边界，使 CJK 文本和 emoji 永不损坏。
func truncateToolOutput(output string) string {
	if len(output) <= maxToolOutputBytes && strings.Count(output, "\n") < maxToolOutputLines {
		return output
	}
	budget := maxToolOutputBytes - markerReserve
	headBytes, tailBytes := budget/2, budget-budget/2
	headLines, tailLines := maxToolOutputLines/2, maxToolOutputLines-maxToolOutputLines/2

	// 头窗口：至多 headBytes 字节和 headLines 行。
	headEnd := runeFloor(output, headBytes)
	if cut := prefixLineEnd(output[:headEnd], headLines); cut < headEnd {
		headEnd = cut
	}
	// 尾窗口：至多 tailBytes 字节和 tailLines 行。
	tailStart := runeCeil(output, len(output)-tailBytes)
	if cut := suffixLineStart(output[tailStart:], tailLines); cut > 0 {
		tailStart += cut
	}
	if headEnd > tailStart {
		mid := runeFloor(output, len(output)/2)
		headEnd, tailStart = mid, runeCeil(output, mid)
	}

	head, tail := output[:headEnd], output[tailStart:]
	omitted := len(output) - len(head) - len(tail)
	marker := fmt.Sprintf("[…%d 字节省略…]", omitted)
	return head + marker + tail
}

// runeFloor 返回 <= limit 且开启一个 UTF-8 rune 的最大 i。
func runeFloor(s string, limit int) int {
	if limit >= len(s) {
		return len(s)
	}
	if limit <= 0 {
		return 0
	}
	i := limit
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

// runeCeil 返回 >= limit 且开启一个 UTF-8 rune 的最小 i。
func runeCeil(s string, limit int) int {
	if limit <= 0 {
		return 0
	}
	if limit >= len(s) {
		return len(s)
	}
	i := limit
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

// prefixLineEnd 返回紧接第 n 个换行之后的字节索引，或 len(s)。
func prefixLineEnd(s string, n int) int {
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			count++
			if count == n {
				return i + 1
			}
		}
	}
	return len(s)
}

// suffixLineStart 返回一个 s 中的偏移，使后缀最多覆盖 n 行。
// 换行是 ASCII，因此结果始终是 rune 边界。
func suffixLineStart(s string, n int) int {
	if n <= 0 {
		return len(s)
	}
	count := 0
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '\n' {
			count++
			if count == n {
				return i + 1
			}
		}
	}
	return 0
}

// AppendNotice 添加一条系统通知。
func (m *Model) AppendNotice(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appendNoticeLocked(text)
}

func (m *Model) appendNoticeLocked(text string) {
	m.flushStreamLocked()
	m.entries = append(m.entries, Entry{Kind: EntryNotice, Text: text})
	m.version++
	m.markDirtyLocked()
}

// AppendStream 在助手文本流入时追加。它不提升
// 渲染版本：文本每帧被折叠进条目一次，因此一千个增量的回合
// 每次重绘只复制一次，而不是每个增量复制一次。
// 可能是未完成 markdown 标记开头的文本会被
// streamBuf 暂时保留，直到该结构完成（或回合结束），因此半个
// `**` 或 ``` 围栏绝不会闪现在已渲染的记录中。
func (m *Model) AppendStream(delta string) {
	if delta == "" {
		return
	}
	m.mu.Lock()
	m.stream.WriteString(m.streamBuf.Push(delta))
	m.markDirtyLocked()
	m.mu.Unlock()
}

func (m *Model) flushStreamLocked() {
	if m.stream.Len() == 0 {
		return
	}
	text := m.stream.String()
	m.stream.Reset()
	if n := len(m.entries); n > 0 && m.entries[n-1].live {
		m.entries[n-1].Text += text
	} else {
		m.entries = append(m.entries, Entry{Kind: EntryAssistant, Text: text, live: true})
	}
	m.version++
	m.markDirtyLocked()
}

// maxTokenRate 限制显示的速度上界，防止极短 elapsed 产生天文数字。
const maxTokenRate = 1e6

// formatTokenRate 把每秒 token 数格式化为一行文本。非有限值返回空
// 字符串，使异常输入永远不能把 "NaN"/"+Inf" 泄漏到统计行或用量行。
func formatTokenRate(rate float64) string {
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 {
		return ""
	}
	return fmt.Sprintf("%.0f tok/s", rate)
}

// finalizeTurnStatsLocked 结算一轮的统计行。调用方已持有 m.mu。
// 守卫覆盖三种缺失信息：没有 TurnStart 打点、时钟没有前进、没有输出
// token 或模型名为空；任一成立都不产生记录，因此异常回合不会留下
// 一行 NaN 或半截信息。结算后清掉打点，重复 Usage 不会重复追加。
//
// 注意：整轮对话只允许一行统计（见 finalizeConversationLocked），
// 因此这里只清理打点，不再追加记录。
func (m *Model) finalizeTurnStatsLocked() {
	m.turnStartAt = time.Time{}
	m.turnStatsPending = false
	m.turnOutTokens = 0
}

// beginConversationLocked 开始一轮对话的统计打点。调用方已持有 m.mu。
// 上一轮若已结束但尚未结算（例如最后一个 Usage 事件没有到达），
// 先把它结算掉，保证“每轮对话恰好一行”。
func (m *Model) beginConversationLocked() {
	if m.convDone && !m.convFinalized {
		m.finalizeConversationLocked()
	}
	m.convStartAt = m.now()
	m.convOutTokens = 0
	m.convToolCounts = nil
	m.convAnyTool = false
	m.convDone = false
	m.convFinalized = false
}

// MarkConversationDone 标记整轮对话结束（Prompt 已返回）。
// 真正的统计行要等随后的 Usage 事件把最终 token 数补齐后才追加。
func (m *Model) MarkConversationDone() {
	m.mu.Lock()
	m.convDone = true
	m.mu.Unlock()
}

// finalizeConversationLocked 追加整轮对话的唯一收尾行。调用方持有 m.mu。
//
// 内容是动作摘要而不是模型/速度：用户关心的是“这一轮到底做了什么”，
// 而不是自己用的是哪个模型、跑了多快。形状：
//
//	Ran 70 commands, read 2 files, edited 2 files · 4.1s
//
// 没调过任何工具时不产生这一行（纯问答不需要“Ran 0 commands”）。
func (m *Model) finalizeConversationLocked() {
	if m.convFinalized || m.convStartAt.IsZero() || !m.convDone {
		return
	}
	if !m.convAnyTool {
		// 纯对话：不刷一条动作摘要。但仍标记已结算，避免下轮重复判定。
		m.convFinalized = true
		return
	}
	elapsed := m.now().Sub(m.convStartAt)
	summary := m.convActionSummary()
	if summary == "" {
		m.convFinalized = true
		return
	}
	if elapsed > 0 {
		summary += " · " + formatDuration(elapsed)
	}
	m.flushStreamLocked()
	m.entries = append(m.entries, Entry{Kind: EntryStats, Text: summary})
	m.version++
	m.markDirtyLocked()
	m.convFinalized = true
}

// convActionSummary 把本轮的工具计数渲染成一句动作摘要。
//
// 只列出现过的类别，按固定顺序排列（跑命令 → 读文件 → 改文件 → 搜索 → 其他），
// 使同一组动作总是产生同一句话——可预测性比“智能排序”更重要。
// 计数为 0 的类别不出现；英文单复数分开处理。
func (m *Model) convActionSummary() string {
	if len(m.convToolCounts) == 0 {
		return ""
	}
	var parts []string
	for _, cat := range toolSummaryOrder {
		if n := m.convToolCounts[cat.key]; n > 0 {
			parts = append(parts, tuiTextf(m.locale, pluralKey(cat.phrase, n), n))
		}
	}
	// 未归类的工具（未知 MCP 工具等）合并为一句“用了 N 次工具”，
	// 避免把任意工具名直接写进界面。
	if n := m.convToolCounts[toolSummaryOther]; n > 0 {
		parts = append(parts, tuiTextf(m.locale, pluralKey("summary_other_tools", n), n))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ")
}

// pluralKey 在 n != 1 时选复数变体。中文两栏同值，因此对 zh 无影响。
func pluralKey(base string, n int) string {
	if n == 1 {
		return base
	}
	return base + "_pl"
}

// EndTurn 结束正在进行的回合。非 nil 错误变成一条通知。
func (m *Model) EndTurn(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// 释放回合结束时仍被保留的任何标记前缀，使
	// 没有流式字节丢失；flushStreamLocked 把它折叠进存活的条目。
	m.stream.WriteString(m.streamBuf.Flush())
	m.flushStreamLocked()
	if n := len(m.entries); n > 0 {
		m.entries[n-1].live = false
	}
	m.working = false
	if err != nil {
		// 错误通知带完整详情与 /retry 动作提示，且标记为 sticky 免过期。
		m.appendNoticeEntryLocked(errorNoticeEntry(m.locale, err))
	}
	m.version++
	m.markDirtyLocked()
}

// toolSummaryOther 是「未归类工具」的计数键。
const toolSummaryOther = "other"

// toolSummaryCategory 把一个工具名归入收尾摘要的一类，并给出该类的中英文案。
type toolSummaryCategory struct {
	key    string
	phrase string // tuiTextf 的 key，%d 会被替换为次数
}

// toolSummaryOrder 固定摘要里类别的出现顺序：先说他做了什么动作，
// 再说看了什么、改了什么。顺序稳定，同一组动作总是同一句话。
var toolSummaryOrder = []toolSummaryCategory{
	{key: "command", phrase: "summary_commands"},
	{key: "read", phrase: "summary_read_files"},
	{key: "edit", phrase: "summary_edited_files"},
	{key: "search", phrase: "summary_searches"},
}

// classifyToolForSummary 把工具名映射到摘要类别。未知工具归入 other，
// 使新增的 MCP 工具不需要改这张表也能被计数。
func classifyToolForSummary(name string) string {
	switch name {
	case "bash", "shell", "powershell", "run", "exec":
		return "command"
	case "read", "read_file", "view":
		return "read"
	case "edit", "write", "multi_edit", "apply_patch", "patch", "create", "delete":
		return "edit"
	case "grep", "find", "ls", "glob", "search", "codegraph_query":
		return "search"
	default:
		return toolSummaryOther
	}
}

// countConversationTool 把一次工具调用计入本轮摘要。调用方须持有 m.mu。
func (m *Model) countConversationTool(name string) {
	if name == "" {
		return
	}
	if m.convToolCounts == nil {
		m.convToolCounts = make(map[string]int, len(toolSummaryOrder)+1)
	}
	m.convToolCounts[classifyToolForSummary(name)]++
	m.convAnyTool = true
}
