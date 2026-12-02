// Package redact 移除文本中的凭据形态的值。
//
// 它原本长在 internal/llm（线协议层）里，但脱敏是中立能力：TUI、server、
// workflow、agent 都需要它，而它们不该为此依赖线协议包。把它下沉成零依赖
// 叶子包后，前端 → llm 这条无意义的边就消失了。
//
// 纯标准库、无 I/O、无状态。规则只在凭据形态上动手，普通措辞原样保留。
package redact

import (
	"regexp"
	"strings"
)

var (
	// authorizationRE 在一次匹配中吞掉 Authorization 风格字段的
	// 整个值：可选的方案词（Bearer、Basic 等）加上 token。
	// 同时匹配方案和 token 至关重要——只匹配字段名会脱敏 "Bearer"
	// 而留下真正的密钥。它在 credentialFieldRE 之前运行，使通用字段规则
	// 永远不会先对 Authorization 头部做部分
	// 匹配。
	authorizationRE = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?)([^\s"',;}]+(?:\s+[^\s"',;}]+)?)`)
	// 字段名允许词之间有空格、'_' 或 '-'，因此 "API key"、
	// "api_key" 和 "api-key" 都能覆盖。结尾的 [:=] 要求
	// 防止普通文本被当作凭据字段。
	credentialFieldRE = regexp.MustCompile(`(?i)(api[\s_\-]*key|access[\s_\-]*token|refresh[\s_\-]*token|authorization|bearer|password|passwd|secret|token)(["']?\s*[:=]\s*["']?)([^\s"',;}]+)`)
	// 已知的密钥前缀用 '-' 或 '_' 作分隔符。值字符类也
	// 包含 '-'/'_'，因此 sk-ant-api03- 和 sk-proj- 这样的多段前缀
	// 无需列举每一种变体即可覆盖。
	knownSecretRE = regexp.MustCompile(`(?i)\b(?:sk|rk|pk|xoxb|ghp|gho|github_pat)[-_][A-Za-z0-9_\-]{12,}\b`)
	emailRE       = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	hexBlobRE     = regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`)
)

// mayContainCredential 是 RedactText 的廉价守卫。五条正则中，前三条分别需要
// ':'/'='（字段赋值）、'-'/'_'（密钥前缀分隔符）、'@'（邮箱）；只有 hexBlobRE
// 不需要任何分隔符，因此单独线性扫描 32 位连续 hex。普通源码行一次扫描即可
// 跳过全部正则，避免每行都跑五遍 ReplaceAllString。
func mayContainCredential(text string) bool {
	if strings.ContainsAny(text, ":=@-_") {
		return true
	}
	if len(text) < 32 {
		return false
	}
	run := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			run++
			if run >= 32 {
				return true
			}
		} else {
			run = 0
		}
	}
	return false
}

// RedactText 在提供方文本被记录或附加到尝试记录之前，移除其中
// 凭据形态的值。普通的错误措辞会保留。
// Text 在提供方文本被记录或附加到尝试记录之前，移除其中
// 凭据形态的值。普通的错误措辞会保留。
func Text(text string) string {
	if !mayContainCredential(text) {
		return text
	}
	text = authorizationRE.ReplaceAllString(text, "${1}[redacted]")
	text = credentialFieldRE.ReplaceAllString(text, "${1}${2}[redacted]")
	text = knownSecretRE.ReplaceAllString(text, "[redacted]")
	text = emailRE.ReplaceAllString(text, "[email]")
	text = hexBlobRE.ReplaceAllString(text, "[redacted]")
	return text
}

// RedactError 是面向错误的 RedactText；nil 错误渲染为空字符串。
// Error 是面向错误的 Text；nil 错误渲染为空字符串。
func Error(err error) string {
	if err == nil {
		return ""
	}
	return Text(err.Error())
}
