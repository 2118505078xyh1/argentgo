package tui

import (
	"fmt"

	"example.com/argentgo/internal/i18n"
	"example.com/argentgo/internal/redact"
)

// localizedString 是一条用户可见文案的中英两栏。
type localizedString struct{ en, zh string }

// tuiLocalStrings 是产品打磨阶段新增文案的单一数据表。它们暂不进入
// internal/i18n 的主目录（该目录由另一路维护，且与本包解耦），因此在本包内
// 以一张表收集中英两栏；所有调用方统一走 tuiText / tuiTextf，不在代码里
// 写死英文短句，从而不增长 i18n 的英文硬编码基线。
var tuiLocalStrings = map[string]localizedString{
	"quit_armed": {en: "press Ctrl+C again to quit", zh: "再按一次 Ctrl+C 退出"},
	// Ctrl+C 的两个语义常驻显示，用户不必猜它现在会中止还是退出。
	"ctrl_c_stop": {en: "Ctrl+C stop", zh: "Ctrl+C 中止"},
	"ctrl_c_quit": {en: "Ctrl+C quit", zh: "Ctrl+C 退出"},
	// transcript 内搜索（/find）。
	"find_none":        {en: "no match for %q", zh: "没有匹配 %q 的内容"},
	"find_hits":        {en: "%q · hit %d/%d · F3 next / Shift+F3 prev", zh: "%q · 第 %d/%d 处 · F3 下一个 / Shift+F3 上一个"},
	"find_none_active": {en: "no active search · use /find <text>", zh: "当前没有搜索 · 用 /find <关键词>"},
	"approval_queue":   {en: "%d more pending", zh: "还有 %d 个待确认"},
	// 待审批时的状态行：动作、工具名与可用按键。审批会阻塞运行，
	// 因此必须在固定位置持续可见，而不是只躺在 transcript 里。
	"approval_pending": {en: "! approval needed: %s · y allow / n deny / a allow once", zh: "! 待批准：%s · y 允许 / n 拒绝 / a 仅此调用"},
	"allow_exact":      {en: "allow this call only", zh: "仅此调用不再询问"},
	"approved_exact":   {en: "allowed this call", zh: "已允许此调用"},
	"hint_modal_local": {en: "y allow · n deny · a allow this call only · enter confirm default · esc deny", zh: "y 允许 · n 拒绝 · a 仅此调用不再询问 · enter 确认默认项 · esc 拒绝"},
	"error_action":     {en: "retry: /retry", zh: "重试：/retry"},
	"error_expand":     {en: "[+] details", zh: "[+] 详情"},
	"error_collapse":   {en: "[-] hide", zh: "[-] 收起"},
	"retry_line":       {en: "⟳ retry %s in %dms (%d/%d)", zh: "⟳ 重试 %s，%dms 后（第%d/%d次）"},
	"goal_status":      {en: "goal loop: %s (%d/%d)", zh: "目标循环：%s（第 %d/%d 次）"},
	// 折叠思考块的摘要行：形如 "Thought for 678ms · 5 more lines"。
	// 用「已思考 X」而非直译 "Thought for"，中文更自然；时长与行数都来自
	// 真实计时与真实行数，不编造。
	"reasoning_thought_for": {en: "Thought for %s", zh: "已思考 %s"},
	// 行数文案分单复数：英文 "1 more line" / "5 more lines"。
	"reasoning_more_line":  {en: "%d more line", zh: "还有 %d 行"},
	"reasoning_more_lines": {en: "%d more lines", zh: "还有 %d 行"},
	// 每轮收尾的动作摘要。形状对齐 "Ran 70 commands, read 2 files, edited 2 files"。
	// 英文单复数分开成两条："1 file" 与 "2 files" 不能共用一条；
	// 中文两栏同值，因此对 zh 无影响。
	"summary_commands":        {en: "Ran %d command", zh: "运行了 %d 条命令"},
	"summary_commands_pl":     {en: "Ran %d commands", zh: "运行了 %d 条命令"},
	"summary_read_files":      {en: "read %d file", zh: "读取了 %d 个文件"},
	"summary_read_files_pl":   {en: "read %d files", zh: "读取了 %d 个文件"},
	"summary_edited_files":    {en: "edited %d file", zh: "修改了 %d 个文件"},
	"summary_edited_files_pl": {en: "edited %d files", zh: "修改了 %d 个文件"},
	"summary_searches":        {en: "searched %d time", zh: "搜索了 %d 次"},
	"summary_searches_pl":     {en: "searched %d times", zh: "搜索了 %d 次"},
	"summary_other_tools":     {en: "used %d tool", zh: "调用了 %d 次工具"},
	"summary_other_tools_pl":  {en: "used %d tools", zh: "调用了 %d 次工具"},
}

// goalStatusStateLocal 是 /goal 状态的封闭枚举短句。未知状态由 localGoalState
// 有界透传，绝不把整段 JSON 或自由格式文本带进界面。
var goalStatusStateLocal = map[string]localizedString{
	"running":     {en: "running", zh: "运行中"},
	"complete":    {en: "complete", zh: "已完成"},
	"capped":      {en: "capped", zh: "已达上限"},
	"interrupted": {en: "interrupted", zh: "已中断"},
}

// localGoalState 把封闭状态标记本地化；未知标记折叠并限长后原样返回，
// 既不会漏显示新状态，也不会被异常生产者撑宽 transcript。
func localGoalState(locale, state string) string {
	if s, ok := goalStatusStateLocal[state]; ok {
		if language(locale) == i18n.ZhCN {
			return s.zh
		}
		return s.en
	}
	return Truncate(collapseSpace(redact.Text(state)), 32)
}

// retryReasonLocal 把 agent/llm 发出的封闭 reason 标记映射成短句。
// 未知标记原样返回（它已经过脱敏与折叠），不会被本表改写。
var retryReasonLocal = map[string]localizedString{
	"":             {en: "stream", zh: "请求失败"},
	"stream":       {en: "stream", zh: "流式错误"},
	"status":       {en: "server busy", zh: "服务繁忙"},
	"not_sent":     {en: "not sent", zh: "请求未发出"},
	"unreachable":  {en: "unreachable", zh: "网络不可达"},
	"timeout":      {en: "timeout", zh: "请求超时"},
	"overloaded":   {en: "overloaded", zh: "服务过载"},
	"rate_limit":   {en: "rate limit", zh: "触发限流"},
	"sse reset":    {en: "connection reset", zh: "连接中断"},
	"stream reset": {en: "connection reset", zh: "连接中断"},
}

// tuiText 返回本包文案表中 key 的本地化文本。未知 key 返回空串，
// 让调用方立刻暴露漏登记，而不是把英文键名泄漏到界面上。
func tuiText(locale, key string) string {
	s, ok := tuiLocalStrings[key]
	if !ok {
		return ""
	}
	if language(locale) == i18n.ZhCN {
		return s.zh
	}
	return s.en
}

// tuiTextf 是 tuiText 的格式化包装，供带计数的文案使用。
func tuiTextf(locale, key string, args ...any) string {
	return fmt.Sprintf(tuiText(locale, key), args...)
}

// localRetryReason 把封闭的重试原因标记映射成本地化短句。
func localRetryReason(locale, reason string) string {
	s, ok := retryReasonLocal[reason]
	if !ok {
		return reason
	}
	if language(locale) == i18n.ZhCN {
		return s.zh
	}
	return s.en
}
