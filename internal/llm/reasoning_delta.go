package llm

import "context"

// 推理增量的流式转发。
//
// 背景：llm 的三个 readStream 一直把 reasoning_content 累积到
// Message.Reasoning，只在请求结束时由 agent 作为一整个块发出。而回答文本是
// 逐 delta 实时转发的，于是前端必然先看到回答、后看到思考——顺序与模型真实
// 输出相反，用户会觉得"思考跑到回答后面去了"。
//
// 这里加一个与 ToolDeltaHook 同构的窄接缝：readStream 每收到一片推理就回调
// 一次，调用方（agent → app → tui）据此先建立思考块、再让回答追加在它后面。
// 未安装 hook 时零回调，既有 wire 行为与字节完全不变。

// ReasoningDeltaHook 是推理增量的消费者。它由调用方通过
// WithReasoningDeltaHook 注入；未注入时 llm 侧不做任何额外工作。
type ReasoningDeltaHook func(delta string)

// reasoningDeltaHookKey 是 context 中 hook 的私有键类型。零宽度空结构体，
// 保证只有本包能读写它，不会与其它包的 context key 相撞。
type reasoningDeltaHookKey struct{}

// WithReasoningDeltaHook 在 ctx 中安装一个推理增量 hook。h 为 nil 时原样
// 返回 ctx，使调用方可以无条件传入。
func WithReasoningDeltaHook(ctx context.Context, h ReasoningDeltaHook) context.Context {
	if h == nil {
		return ctx
	}
	return context.WithValue(ctx, reasoningDeltaHookKey{}, h)
}

// ReasoningHookFromContext 读取 ctx 中由 WithReasoningDeltaHook 安装的 hook。
// 未安装、被其它类型占用、或 ctx 为 nil 时返回 nil；调用方据此做空操作。
func ReasoningHookFromContext(ctx context.Context) ReasoningDeltaHook {
	if ctx == nil {
		return nil
	}
	h, _ := ctx.Value(reasoningDeltaHookKey{}).(ReasoningDeltaHook)
	return h
}
