package uri

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestResolveWithFallbackRegistered(t *testing.T) {
	h, err := NewDocsHandler(fstest.MapFS{"A.md": {Data: []byte("alpha")}})
	if err != nil {
		t.Fatal(err)
	}
	old := defaultRegistry
	defaultRegistry = New()
	defer func() { defaultRegistry = old }()
	if err := Default().Register("docs", h); err != nil {
		t.Fatal(err)
	}
	res, err := ResolveWithFallback("argent://docs/A.md", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "alpha" {
		t.Fatalf("content = %q", res.Content)
	}
}

func TestResolveWithFallbackFilesystem(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "GUIDE.md"), []byte("# Guide\nfallback content"), 0o644)
	if _, err := ResolveWithFallback("argent://unknown/x", dir); !errors.Is(err, ErrUnknownScheme) {
		t.Fatalf("unknown scheme err = %v", err)
	}
	res, err := resolveDocsFSEmptyRegistry("argent://docs/GUIDE.md", dir)
	if err != nil || res.Content != "# Guide\nfallback content" {
		t.Fatalf("fs fallback = %+v %v", res, err)
	}
}

func TestResolveWithFallbackPathEscape(t *testing.T) {
	dir := t.TempDir()
	if _, err := resolveDocsFSEmptyRegistry("argent://docs/../secret.md", dir); err == nil {
		t.Fatal("path escape should be rejected")
	}
}

func TestResolveWithFallbackMissing(t *testing.T) {
	dir := t.TempDir()
	if _, err := resolveDocsFSEmptyRegistry("argent://docs/NOPE.md", dir); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func TestResolveWithFallbackNoRoot(t *testing.T) {
	// 无回退根目录时，未注册 scheme 仅返回 ErrUnknownScheme。
	old := defaultRegistry
	defaultRegistry = New()
	defer func() { defaultRegistry = old }()
	if _, err := ResolveWithFallback("argent://docs/A.md", ""); !errors.Is(err, ErrUnknownScheme) {
		t.Fatalf("err = %v", err)
	}
}

func resolveDocsFSEmptyRegistry(raw, root string) (Resource, error) {
	old := defaultRegistry
	defaultRegistry = New()
	defer func() { defaultRegistry = old }()
	return ResolveWithFallback(raw, root)
}

func TestStringsContainsHelper(t *testing.T) {
	if !strings.Contains("hello world", "world") {
		t.Fatal("stdlib contains")
	}
}

// TestResolveWithFallbackStaleHandlerFallsBack 锁定一个真实缺陷：
// 默认注册表是进程级全局状态，里面的 docs handler 可能绑定着另一个
// 根目录（另一个工作目录的 docs/）。它返回 ErrNotFound 时必须回退到
// 调用方给的 fallbackRoot，否则「先 doctor 后 docs show」这类同进程
// 多根目录场景会永久失效。
func TestResolveWithFallbackStaleHandlerFallsBack(t *testing.T) {
	stale, err := NewDocsHandler(fstest.MapFS{"A.md": {Data: []byte("stale")}})
	if err != nil {
		t.Fatal(err)
	}
	old := defaultRegistry
	defaultRegistry = New()
	defer func() { defaultRegistry = old }()
	if err := Default().Register("docs", stale); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "GUIDE.md"), []byte("# Guide\nfresh root"), 0o644)
	res, err := ResolveWithFallback("argent://docs/GUIDE.md", dir)
	if err != nil {
		t.Fatalf("stale handler should fall back to filesystem: %v", err)
	}
	if res.Content != "# Guide\nfresh root" {
		t.Fatalf("content = %q, want the fallback root's copy", res.Content)
	}

	// 已注册 handler 能解析的路径仍以注册表为准，不被文件系统覆盖。
	if res, err := ResolveWithFallback("argent://docs/A.md", dir); err != nil || res.Content != "stale" {
		t.Fatalf("registered handler must win: %+v %v", res, err)
	}

	// 两边都没有时保留 ErrNotFound，且错误信息指向被请求的名字。
	if _, err := ResolveWithFallback("argent://docs/NOPE.md", dir); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

// TestResolveWithFallbackDoesNotMaskInvalidURI 锁定回退不得吞掉格式错误。
func TestResolveWithFallbackDoesNotMaskInvalidURI(t *testing.T) {
	dir := t.TempDir()
	old := defaultRegistry
	defaultRegistry = New()
	defer func() { defaultRegistry = old }()
	if _, err := ResolveWithFallback("argent://docs/../secret.md", dir); !errors.Is(err, ErrInvalidURI) {
		t.Fatalf("path escape err = %v, want ErrInvalidURI", err)
	}
}

// TestRegistryReplaceOverridesExisting 锁定 Replace 的语义：覆盖而非报错，
// 且不重复追加 order。
func TestRegistryReplaceOverridesExisting(t *testing.T) {
	first, err := NewDocsHandler(fstest.MapFS{"A.md": {Data: []byte("first")}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewDocsHandler(fstest.MapFS{"A.md": {Data: []byte("second")}})
	if err != nil {
		t.Fatal(err)
	}
	old := defaultRegistry
	defaultRegistry = New()
	defer func() { defaultRegistry = old }()

	if err := Default().Register("docs", first); err != nil {
		t.Fatal(err)
	}
	if err := Default().Register("docs", second); err == nil {
		t.Fatal("Register must still reject a duplicate scheme")
	}
	if err := ReplaceDefault("docs", second); err != nil {
		t.Fatalf("Replace must overwrite: %v", err)
	}
	res, err := ResolveDefault("argent://docs/A.md")
	if err != nil || res.Content != "second" {
		t.Fatalf("after Replace = %+v %v", res, err)
	}
	if got := Schemes(); len(got) != 1 {
		t.Fatalf("schemes = %v, want exactly one entry", got)
	}
	// 新 scheme 经 Replace 注册时仍要进入 order 列表。
	if err := ReplaceDefault("skill", first); err != nil {
		t.Fatal(err)
	}
	if got := Schemes(); len(got) != 2 {
		t.Fatalf("schemes after new scheme = %v", got)
	}
}
