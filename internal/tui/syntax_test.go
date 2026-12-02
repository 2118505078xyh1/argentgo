package tui

import (
	"testing"
)

func TestClassifyOutputLineRecognizesCategories(t *testing.T) {
	cases := []struct {
		line string
		want outputTokenStyle
	}{
		{"internal/foo/bar.go:12:3: undefined: x", outputError},
		{"main.go:7: syntax error", outputError},
		{"error: something broke", outputError},
		{"panic: runtime error", outputError},
		{"fatal: not a git repository", outputError},
		{"FAIL\texample.com/argentgo\t0.5s", outputError},
		{"warning: unused variable", outputWarn},
		{"WARN: disk almost full", outputWarn},
		{"deprecated: use X instead", outputWarn},
		{"ok  \texample.com/argentgo\t1.2s", outputSuccess},
		{"ok", outputSuccess},
		{"PASS", outputSuccess},
		{"✓ all checks passed", outputSuccess},
		{"+added line", outputAdd},
		{"-removed line", outputDel},
		{"plain output text", outputPlain},
		{"", outputPlain},
		// 差异文件头不能当成增删行，否则 ---/+++ 会被染色。
		{"--- a/file.go", outputPlain},
		{"+++ b/file.go", outputPlain},
	}
	for _, tc := range cases {
		if got := classifyOutputLine(tc.line); got != tc.want {
			t.Errorf("classify(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

// "note: something" 这类普通冒号行不能被当成编译器定位前缀。
func TestLocationPrefixRequiresNumericSegments(t *testing.T) {
	for _, line := range []string{"note: see docs", "http://example.com:80/x", "a:b:c", "key: value"} {
		if looksLikeLocationPrefix(line) {
			t.Errorf("%q must not be treated as a location prefix", line)
		}
	}
	for _, line := range []string{"f.go:1:2: msg", "f.go:1: msg"} {
		if !looksLikeLocationPrefix(line) {
			t.Errorf("%q should be a location prefix", line)
		}
	}
}

// 关闭开关时工具输出必须逐字节回到未着色版本，保证这个特性可回退。
func TestToolOutputHighlightOffKeepsPlainStyle(t *testing.T) {
	old := ToolOutputHighlight
	ToolOutputHighlight = false
	defer func() { ToolOutputHighlight = old }()

	m := New(Config{})
	entry := Entry{Kind: EntryTool, Name: "bash", Output: "error: boom"}
	lines := toolLines(entry, 60, false, m.palette)
	found := false
	for _, line := range lines {
		for _, span := range line.Spans {
			if span.Text == "error: boom" {
				found = true
				if span.Style != m.palette.muted() {
					t.Errorf("style = %+v, want the plain muted style", span.Style)
				}
			}
		}
	}
	if !found {
		t.Fatal("output line not rendered")
	}
}

// 开启时错误行必须换成错误色，且不再是 muted。
func TestToolOutputHighlightColorsErrorLine(t *testing.T) {
	old := ToolOutputHighlight
	ToolOutputHighlight = true
	defer func() { ToolOutputHighlight = old }()

	m := New(Config{})
	entry := Entry{Kind: EntryTool, Name: "bash", Output: "error: boom"}
	lines := toolLines(entry, 60, false, m.palette)
	want := mergeStyle(m.palette.muted(), m.palette.failure())
	found := false
	for _, line := range lines {
		for _, span := range line.Spans {
			if span.Text == "error: boom" {
				found = true
				if span.Style != want {
					t.Errorf("style = %+v, want %+v", span.Style, want)
				}
			}
		}
	}
	if !found {
		t.Fatal("output line not rendered")
	}
}

// 普通行不受影响：着色只作用于能明确识别的行。
func TestToolOutputHighlightLeavesPlainLinesAlone(t *testing.T) {
	m := New(Config{})
	entry := Entry{Kind: EntryTool, Name: "bash", Output: "just some output"}
	lines := toolLines(entry, 60, false, m.palette)
	for _, line := range lines {
		for _, span := range line.Spans {
			if span.Text == "just some output" && span.Style != m.palette.muted() {
				t.Errorf("plain line style = %+v, want muted", span.Style)
			}
		}
	}
}

// 无颜色模式下着色不能凭空造出样式：所有类别都返回空样式。
func TestOutputStyleForRespectsNoColor(t *testing.T) {
	p := Palette{noColor: true}
	for _, kind := range []outputTokenStyle{outputError, outputWarn, outputSuccess, outputAdd, outputDel} {
		if got := outputStyleFor(kind, p); got != (Style{}) {
			t.Errorf("kind %v produced style %+v in no-color mode", kind, got)
		}
	}
}
