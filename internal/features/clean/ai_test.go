// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"testing"
	"time"

	core "vole/internal/core/clean"
)

// aiResult 是 AI 工具清理与维护页的完整测试数据。
func aiResult() *core.ScanResult {
	now := time.Now()
	items := []core.Item{
		item(core.CatAI, "ai.claude.versions:~/.local/share/claude/versions/2.1.337", "Claude Code 旧版本 2.1.337", 1_400_000_000, true, ""),
		item(core.CatAI, "ai.claude.versions:~/.local/share/claude/versions/2.1.345", "Claude Code 旧版本 2.1.345", 1_000_000_000, true, ""),
		item(core.CatAI, "ai.codex:~/Library/Caches/Codex/Default/Cache", "Cache", 10_000_000, true, ""),
		item(core.CatAI, "ai.codex.tmp:~/.codex/.tmp/plugins", "plugins", 2_000_000, true, ""),
		item(core.CatAI, "ai.codex.tmp:~/.codex/.tmp/tmp-1", "tmp-1", 1_500_000, true, ""),
		item(core.CatAI, "ai.codex.components:~/Library/Application Support/Codex/component_crx_cache", "component_crx_cache", 57_000_000, true, "ChatGPT 正在运行"),
		item(core.CatAI, "ai.magpie.cache:~/.cache/magpie", "magpie", 140_000_000, true, "magpie 正在运行"),
		item(core.CatAI, "ai.history.claude:~/.claude/projects/-Users-test-Project-a/11111111-2222-3333-4444-555555555555.jsonl", "11月6日 10:00", 10_000_000, false, ""),
		item(core.CatAI, "ai.history.claude:~/.claude/projects/-Users-test-Project-a/22222222-2222-3333-4444-555555555555.jsonl", "12月6日 10:00", 5_000_000, false, ""),
		item(core.CatAI, "ai.history.claude:~/.claude/projects/-Users-test-Project-b/33333333-3333-3333-3333-333333333333.jsonl", "9月7日 10:00", 30_000_000, false, ""),
		item(core.CatAI, "ai.history.codex:~/.codex/archived_sessions/rollout-2026-10-03T08-05-00-019f0000-0000-7000-8000-000000000001.jsonl.zst", "重构清理规则", 20_000_000, false, ""),
		item(core.CatAI, "ai.worktrees:~/Project/tools/vole/.claude/worktrees/fix-login", "fix-login", 8_000_000, false, "",
			"/usr/bin/git", "-C", "/Users/test/Project/tools/vole", "worktree", "remove", "/Users/test/Project/tools/vole/.claude/worktrees/fix-login"),
		item(core.CatAI, "ai.worktrees:~/Project/tools/vole/.worktrees/wip", "wip", 4_000_000, false, "有未提交的改动"),
	}
	for i := range items[:2] {
		items[i].Disposal = core.ToTrash
		items[i].Note = "Claude Code 的旧版本，当前使用的是 2.1.347"
	}
	items[7].Disposal, items[7].Group, items[7].ModTime = core.ToTrash, "Claude Code · /Users/test/Project/a", now.AddDate(0, 0, -40)
	items[8].Disposal, items[8].Group, items[8].ModTime = core.ToTrash, "Claude Code · /Users/test/Project/a", now.AddDate(0, 0, -10)
	items[9].Disposal, items[9].Group, items[9].ModTime = core.ToTrash, "Claude Code · /Users/test/Project/b", now.AddDate(0, 0, -100)
	items[10].Disposal, items[10].Group, items[10].ModTime = core.ToTrash, "Codex · 2026-10", now.AddDate(0, 0, -70)
	items[11].Group = "vole"
	items[12].Group = "vole"
	return &core.ScanResult{Categories: []core.CategoryResult{{ID: core.CatAI, Title: "AI 工具清理与维护", Items: items}}}
}

func enterAI(h *harness) {
	h.t.Helper()
	h.click("AI 工具清理与维护")
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseAIResults {
		h.t.Fatalf("应进入 AI 结果页：%v %v", h.m.phase, h.m.scanErr)
	}
	h.tt.SetSize(1194, 1800)
	h.tt.Frame()
}

func TestAIEntryFromHomeAndClose(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	h.tt.Frame()
	h.want("AI 工具清理与维护", "旧版本、缓存、临时文件、对话历史与 Worktree", "扫描")
	h.click("AI 工具清理与维护")
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseAIResults || !h.m.FullPage() || h.m.aiReturn != phaseHome {
		t.Fatalf("应进入 AI 结果页：phase=%v full=%v return=%v", h.m.phase, h.m.FullPage(), h.m.aiReturn)
	}
	h.want("AI 工具清理与维护")
	h.click("关闭")
	if h.m.phase != phaseHome || h.m.aiRes != nil || h.m.FullPage() {
		t.Fatalf("关闭后应回到首屏：phase=%v res=%v full=%v", h.m.phase, h.m.aiRes, h.m.FullPage())
	}
}

func TestAIEntryFromResultsAndClose(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	h.click("扫描")
	h.drain(100 * time.Millisecond)
	h.click("清空")
	h.click("展开 AI 工具")
	h.click("清理与维护 ›")
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseAIResults || h.m.aiReturn != phaseResults || !h.m.expanded[core.CatAI] {
		t.Fatalf("应进入 AI 结果页且卡片保持展开：phase=%v return=%v expanded=%v", h.m.phase, h.m.aiReturn, h.m.expanded[core.CatAI])
	}
	h.click("关闭")
	if h.m.phase != phaseResults || len(h.m.selected()) != 0 || h.m.aiRes != nil || !h.m.FullPage() {
		t.Fatalf("关闭后应回到结果页：phase=%v selected=%d res=%v full=%v", h.m.phase, len(h.m.selected()), h.m.aiRes, h.m.FullPage())
	}
}

func TestAIScanCancel(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult(), aiScanGate: make(chan struct{})}
	h := newHarness(t, be)
	h.click("AI 工具清理与维护")
	h.drain(50 * time.Millisecond)
	h.want("扫描中", "正在查找AI 工具清理与维护", "取消")
	h.click("取消")
	if h.m.phase != phaseHome || h.m.aiRes != nil || h.m.scanErr != nil {
		t.Fatalf("取消 AI 扫描应回到首屏：phase=%v res=%v err=%v", h.m.phase, h.m.aiRes, h.m.scanErr)
	}
}
