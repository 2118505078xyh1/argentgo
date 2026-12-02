package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/argentgo/internal/memory"
)

func TestTouchedPathCollectorReminderOnly(t *testing.T) {
	base := t.TempDir()
	secret := "LOCAL_RULE_BODY_NOT_INJECTED"
	if err := os.MkdirAll(filepath.Join(base, "src", "parser"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "src", "parser", "AGENTS.md"), []byte(secret), 0o644); err != nil {
		t.Fatal(err)
	}

	c := NewTouchedPathCollector(base, memory.NestedInstructionHint)
	c.Add(filepath.Join("src", "parser", "x.go"), filepath.Join("src", "parser", "x.go"))
	if c.Count() != 1 {
		t.Fatalf("duplicate paths should collapse, count = %d", c.Count())
	}

	reminder := c.Reminder()
	if reminder == "" {
		t.Fatal("expected a reminder for the touched nested path")
	}
	if strings.Contains(reminder, secret) {
		t.Fatalf("reminder must not carry document bodies: %q", reminder)
	}
	if !strings.Contains(reminder, "src/parser/AGENTS.md") {
		t.Fatalf("reminder missing nested path: %q", reminder)
	}
	if len(reminder) > memory.NestedHintMaxBytes {
		t.Fatalf("reminder exceeds byte budget: %d", len(reminder))
	}

	c.Reset()
	if c.Count() != 0 || c.Reminder() != "" {
		t.Fatal("Reset should drop collected paths")
	}
}

func TestTouchedPathCollectorBounding(t *testing.T) {
	c := NewTouchedPathCollector(t.TempDir(), memory.NestedInstructionHint)
	for i := 0; i < memory.TouchedPathLimit+50; i++ {
		c.Add(filepath.Join("dir", "file"+string(rune(i%251))+string(rune(i/251))+".go"))
	}
	if c.Count() > memory.TouchedPathLimit {
		t.Fatalf("collector exceeded limit: %d", c.Count())
	}
}

// TestTouchedPathCollectorWithoutHintNeverReminds 锁定解环后的关键契约：
// 未注入 NestedHint 时收集器永不产生提醒（注入是空操作），
// 这使 agent 包不需要知道 internal/memory 的存在。
func TestTouchedPathCollectorWithoutHintNeverReminds(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "src", "AGENTS.md"), []byte("rule"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := NewTouchedPathCollector(base, nil)
	c.Add(filepath.Join("src", "x.go"))
	if c.Count() != 1 {
		t.Fatalf("collector should still track paths, count = %d", c.Count())
	}
	if got := c.Reminder(); got != "" {
		t.Fatalf("Reminder() = %q, want empty when no NestedHint is injected", got)
	}
}

// TestTouchedPathCollectorUsesInjectedHint 确认注入的实现拿到的是
// 工作区根与已收集路径，而不是别的什么。
func TestTouchedPathCollectorUsesInjectedHint(t *testing.T) {
	var gotRoot string
	var gotPaths []string
	c := NewTouchedPathCollector("/workspace", func(root string, paths []string) string {
		gotRoot, gotPaths = root, paths
		return "hint-from-injection"
	})
	c.Add("a.go", "b.go")
	if got := c.Reminder(); got != "hint-from-injection" {
		t.Fatalf("Reminder() = %q, want the injected hint", got)
	}
	if gotRoot != "/workspace" {
		t.Errorf("root = %q, want /workspace", gotRoot)
	}
	if len(gotPaths) != 2 {
		t.Fatalf("paths = %v, want the two collected paths", gotPaths)
	}
}
