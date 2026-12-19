// SPDX-License-Identifier: GPL-3.0-only

package doctor

import (
	"strings"
	"testing"
	"time"

	corestatus "vole/internal/core/status"
	"vole/internal/core/sysenv"
)

func baseInput() Input {
	return Input{
		Version:     "0.3.0",
		Now:         time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
		HasSnapshot: true,
		FDA:         sysenv.AccessGranted,
		LogDir:      "/tmp/logs",
		LogWritable: true,
		Language:    "中文",
		Snapshot: corestatus.Snapshot{
			Host:   "test-mac",
			Model:  "MacBook Pro",
			Chip:   "Apple M1 Pro",
			OS:     "macOS 14.6.1",
			Uptime: 2 * time.Hour,
			Disks: []corestatus.Disk{
				{Mount: "/", UsedPercent: 50, Used: 250e9, Total: 500e9},
			},
			Memory: corestatus.Memory{UsedPercent: 40, Pressure: "normal", Used: 8e9, Total: 16e9},
			Batteries: []corestatus.Battery{
				{Capacity: 95, Cycles: 100},
			},
		},
		SIP:       "已启用",
		FileVault: "已关闭",
	}
}

func issueTitles(r Report) []string {
	var out []string
	for _, is := range r.Issues {
		out = append(out, is.Title)
	}
	return out
}

func hasIssue(r Report, title, target string) bool {
	for _, is := range r.Issues {
		if is.Title == title && is.Target == target {
			return true
		}
	}
	return false
}

func TestCollectHealthy(t *testing.T) {
	r := Collect(baseInput())
	if len(r.Issues) != 0 {
		t.Fatalf("不该有问题：%v", issueTitles(r))
	}
	if len(r.Sections) != 5 {
		t.Fatalf("sections = %d", len(r.Sections))
	}
	if !strings.Contains(r.Markdown, "# Vole Doctor Report") || !strings.Contains(r.Markdown, "没有发现问题") {
		t.Fatalf("markdown = %s", r.Markdown)
	}
	if !strings.Contains(r.Markdown, "MacBook Pro") || !strings.Contains(r.Markdown, "已启用") {
		t.Fatalf("markdown 缺内容：%s", r.Markdown)
	}
}

func TestCollectThresholds(t *testing.T) {
	in := baseInput()
	in.FDA = sysenv.AccessDenied
	in.LogWritable = false
	in.Snapshot.Disks[0].UsedPercent = 90
	in.Snapshot.Memory.Pressure = "warn"
	in.Snapshot.Batteries[0] = corestatus.Battery{Capacity: 79, Cycles: 1000}
	in.Snapshot.TrashBytes = 5_000_000_001
	in.Snapshot.Uptime = 7 * 24 * time.Hour
	in.Snapshot.TopProcs = []corestatus.Proc{{Name: "node", CPU: 100}}
	r := Collect(in)
	for _, want := range []struct{ title, target string }{
		{"未开启完全磁盘访问权限", "settings"},
		{"启动磁盘空间不足", "clean"},
		{"内存压力偏高", "status"},
		{"电池健康度偏低", "status"},
		{"电池循环次数较多", "status"},
		{"废纸篓较大", "clean"},
		{"建议重启", "status"},
		{"操作日志写入失败", ""},
	} {
		if !hasIssue(r, want.title, want.target) {
			t.Fatalf("缺问题 %q(%q)：%v", want.title, want.target, issueTitles(r))
		}
	}
	if !strings.Contains(r.Markdown, "## 待处理项") || !strings.Contains(r.Markdown, "node") {
		t.Fatalf("markdown = %s", r.Markdown)
	}
}

func TestCollectJustBelowThresholds(t *testing.T) {
	in := baseInput()
	in.FDA = sysenv.AccessUnknown
	in.Snapshot.Disks[0].UsedPercent = 89.9
	in.Snapshot.Batteries[0] = corestatus.Battery{Capacity: 80, Cycles: 999}
	in.Snapshot.TrashBytes = 5_000_000_000
	in.Snapshot.Uptime = 7*24*time.Hour - time.Second
	in.Snapshot.TopProcs = []corestatus.Proc{{Name: "node", CPU: 99.9}}
	r := Collect(in)
	if len(r.Issues) != 0 {
		t.Fatalf("刚好不到阈值不该报：%v", issueTitles(r))
	}
}

func TestCollectNoSnapshot(t *testing.T) {
	in := baseInput()
	in.HasSnapshot = false
	r := Collect(in)
	if len(r.Sections) != 5 {
		t.Fatalf("sections = %d", len(r.Sections))
	}
	if !strings.Contains(r.Markdown, "暂无数据") {
		t.Fatalf("markdown = %s", r.Markdown)
	}
}

func TestParseSystemStatus(t *testing.T) {
	if got := parseSIP("System Integrity Protection status: enabled.\n"); got != "已启用" {
		t.Fatalf("sip = %q", got)
	}
	if got := parseSIP("System Integrity Protection status: disabled.\n"); got != "已关闭" {
		t.Fatalf("sip = %q", got)
	}
	if got := parseSIP(""); got != "未知" {
		t.Fatalf("sip = %q", got)
	}
	if got := parseFileVault("FileVault is On.\n"); got != "已启用" {
		t.Fatalf("fv = %q", got)
	}
	if got := parseFileVault("FileVault is Off.\n"); got != "已关闭" {
		t.Fatalf("fv = %q", got)
	}
	if got := parseFileVault(""); got != "未知" {
		t.Fatalf("fv = %q", got)
	}
}
