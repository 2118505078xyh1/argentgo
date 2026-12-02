//go:build frozen_native

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStatusStatsEmptyWhenNoData 锁定关键契约：没有任何真实数据时
// statusStats() 必须返回空串。渲染层据此不追加元素，因此 demo 帧与
// 既有逐字节测试保持一致。
func TestStatusStatsEmptyWhenNoData(t *testing.T) {
	app := newTestChat()
	if got := app.statusStats(); got != "" {
		t.Fatalf("statusStats() = %q, want empty with no usage/timing/config", got)
	}
}

// TestStatusStatsOmitsUnavailableParts 锁定「缺数据就省略，不显示假数字」：
// 只有 input token 时只出现 token 数，不出现 0% 上下文条、0 tok/s 或 $0。
func TestStatusStatsOmitsUnavailableParts(t *testing.T) {
	app := newTestChat()
	app.usage.input = 1234
	got := app.statusStats()
	if !strings.Contains(got, "1.2k") {
		t.Errorf("statusStats() = %q, want the token count", got)
	}
	for _, unwanted := range []string{"0 tok/s", "0%", "$", "TTFT"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("statusStats() = %q, must not fabricate %q", got, unwanted)
		}
	}
}

// TestStatusStatsContextBar 锁定上下文占用条与百分比，并确认不会除零。
func TestStatusStatsContextBar(t *testing.T) {
	app := newTestChat()
	app.stats.contextWindow = 10000
	app.usage.input = 2500
	got := app.statusStats()
	// 25% -> 2 格填充 + 8 格空。
	if !strings.Contains(got, "25%") {
		t.Errorf("statusStats() = %q, want 25%%", got)
	}
	if !strings.Contains(got, "██░░░░░░░░") {
		t.Errorf("statusStats() = %q, want a 10-cell bar with 2 filled", got)
	}
	if !strings.Contains(got, "2.5k/10.0k") {
		t.Errorf("statusStats() = %q, want used/window", got)
	}

	// contextWindow 为 0 时退化为纯 token 数，不产生 NaN/Inf 百分比。
	bare := newTestChat()
	bare.usage.input = 2500
	if got := bare.statusStats(); strings.Contains(got, "%") || strings.Contains(got, "NaN") {
		t.Errorf("no contextWindow should omit percentage, got %q", got)
	}
}

// TestStatusStatsTTFTAndSpeed 锁定计时口径：TTFT 从 sendAt 到首 token，
// 速度只按首 token→末 token 的纯流式区间计算。
func TestStatusStatsTTFTAndSpeed(t *testing.T) {
	app := newTestChat()
	base := time.Now()
	app.sendAt = base
	app.firstTokenAt = base.Add(2 * time.Second)
	app.lastTokenAt = base.Add(4 * time.Second)
	app.usage.output = 200

	got := app.statusStats()
	if !strings.Contains(got, "TTFT 2.0s") {
		t.Errorf("statusStats() = %q, want TTFT 2.0s", got)
	}
	// 200 token / 2s = 100 tok/s；若把 TTFT 计入会得到 50。
	if !strings.Contains(got, "100 tok/s") {
		t.Errorf("statusStats() = %q, want 100 tok/s (TTFT must not count)", got)
	}
}

// TestStatusStatsCacheAndCost 锁定缓存命中率与花费，并确认二者都需要
// 非零输入才出现。
func TestStatusStatsCacheAndCost(t *testing.T) {
	app := newTestChat()
	app.stats.pricePerMTok = 3
	app.usage.input = 1000
	app.usage.output = 1000
	app.usage.cached = 500

	got := app.statusStats()
	if !strings.Contains(got, "cache 50%") {
		t.Errorf("statusStats() = %q, want cache 50%%", got)
	}
	// (1000+1000)/1e6*3 = 0.006
	if !strings.Contains(got, "$0.0060") {
		t.Errorf("statusStats() = %q, want $0.0060", got)
	}

	// 只有 cached 没有 input 时不得出现命中率（分母为零）。
	bare := newTestChat()
	bare.usage.cached = 500
	if got := bare.statusStats(); strings.Contains(got, "cache") {
		t.Errorf("cache rate without input must be omitted, got %q", got)
	}
}

// TestLoadStatusExtrasRejectsInvalidValues 锁定非法配置被当作「未配置」，
// 而不是让负占比流到渲染层。
func TestLoadStatusExtrasRejectsInvalidValues(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".argentgo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"thinking":"  high  ","contextWindow":-5,"pricePerMTok":-1}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	got := loadStatusExtras()
	if got.thinking != "high" {
		t.Errorf("thinking = %q, want trimmed %q", got.thinking, "high")
	}
	if got.contextWindow != 0 {
		t.Errorf("contextWindow = %d, want 0 for a negative value", got.contextWindow)
	}
	if got.pricePerMTok != 0 {
		t.Errorf("pricePerMTok = %v, want 0 for a negative value", got.pricePerMTok)
	}
}

// TestLoadStatusExtrasMissingFile 锁定文件缺失时返回零值而不是 panic。
func TestLoadStatusExtrasMissingFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got := loadStatusExtras(); got != (statusExtras{}) {
		t.Fatalf("missing config = %+v, want zero value", got)
	}
}
