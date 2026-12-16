// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"errors"
	"strings"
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
		item(core.CatAI, aiHistA, "11月6日 10:00 · /Users/test/Project/a", 10_000_000, false, ""),
		item(core.CatAI, aiHistB, "12月6日 10:00 · /Users/test/Project/a", 5_000_000, false, ""),
		item(core.CatAI, aiHistC, "9月7日 10:00 · /Users/test/Project/b", 30_000_000, false, ""),
		item(core.CatAI, aiHistX, "重构清理规则", 20_000_000, false, ""),
		item(core.CatAI, aiHistD, "排查构建脚本", 2_000_000, false, ""),
		item(core.CatAI, aiHistE, "12月12日 10:00", 1_000_000, false, ""),
		item(core.CatAI, "ai.worktrees:~/Project/tools/vole/.claude/worktrees/fix-login", "fix-login", 8_000_000, false, "",
			"/usr/bin/git", "-C", "/Users/test/Project/tools/vole", "worktree", "remove", "/Users/test/Project/tools/vole/.claude/worktrees/fix-login"),
		item(core.CatAI, "ai.worktrees:~/Project/tools/vole/.worktrees/wip", "wip", 4_000_000, false, "有未提交的改动"),
	}
	for i := range items[:2] {
		items[i].Disposal = core.ToTrash
		items[i].Note = "Claude Code 的旧版本，当前使用的是 2.1.347"
	}
	items[7].Disposal, items[7].Group, items[7].ModTime = core.ToTrash, "Claude Code", now.AddDate(0, 0, -40)
	items[8].Disposal, items[8].Group, items[8].ModTime = core.ToTrash, "Claude Code", now.AddDate(0, 0, -10)
	items[9].Disposal, items[9].Group, items[9].ModTime = core.ToTrash, "Claude Code", now.AddDate(0, 0, -100)
	items[10].Disposal, items[10].Group, items[10].ModTime = core.ToTrash, "Codex", now.AddDate(0, 0, -70)
	items[11].Disposal, items[11].Group, items[11].ModTime = core.Permanent, "OpenCode", now.AddDate(0, 0, -20)
	items[11].Path = "/Users/test/.local/share/opencode/opencode.db"
	items[11].Note = "从数据库删除并压缩数据库，删除后无法恢复"
	items[12].Disposal, items[12].Group, items[12].ModTime = core.Permanent, "OpenCode", now.AddDate(0, 0, -5)
	items[12].Path = "/Users/test/.local/share/opencode/opencode.db"
	items[12].Note = "从数据库删除并压缩数据库，删除后无法恢复"
	items[13].Group = "vole"
	items[14].Group = "vole"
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

const (
	aiHistA = "ai.history.claude:~/.claude/projects/-Users-test-Project-a/11111111-2222-3333-4444-555555555555.jsonl"
	aiHistB = "ai.history.claude:~/.claude/projects/-Users-test-Project-a/22222222-2222-3333-4444-555555555555.jsonl"
	aiHistC = "ai.history.claude:~/.claude/projects/-Users-test-Project-b/33333333-3333-3333-3333-333333333333.jsonl"
	aiHistX = "ai.history.codex:~/.codex/archived_sessions/rollout-2026-10-03T08-05-00-019f0000-0000-7000-8000-000000000001.jsonl.zst"
	aiHistD = "ai.history.opencode:~/.local/share/opencode/opencode.db#ses_d"
	aiHistE = "ai.history.opencode:~/.local/share/opencode/opencode.db#ses_e"
)

func TestAIResultsView(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	enterAI(h)
	h.want(
		"AI 工具清理与维护",
		"可清理 2.49 GB · 旧版本、缓存和临时文件、对话历史、Worktree",
		"关闭 ChatGPT、magpie 后可再清理 197 MB · 2 项",
		"缓存与旧版本",
		"2.41 GB",
		"缓存可重新生成，旧版本已不再使用",
		"旧版本",
		"已选 2/2 · 2.40 GB",
		"2.40 GB",
		"Claude Code 的旧版本，当前使用的是 2.1.347",
		"缓存和临时文件",
		"已选 3/5 · 13.5 MB",
		"13.5 MB",
		"对话历史",
		"68.0 MB",
		"旧会话：文件型的移到废纸篓，数据库里的直接删除",
		"15 天前",
		"30 天前",
		"60 天前",
		"90 天前",
		"需确认",
		"Claude Code",
		"Codex",
		"OpenCode",
		"已选 0/3",
		"已选 0/1",
		"已选 0/2",
		"Worktree",
		"8.00 MB",
		"fix-login",
		"有未提交的改动",
		"—",
		"已选 5 项",
		"清理 · 2.41 GB",
	)
	for _, s := range []string{
		"Claude Code 旧版本 2.1.337",
		"~/.local/share/claude/versions/2.1.337",
		"11月6日 10:00 · /Users/test/Project/a",
		"重构清理规则",
		"排查构建脚本",
	} {
		if h.tt.HasText(s) {
			t.Fatalf("默认收起的分组不应显示 %q", s)
		}
	}

	h.click("展开 旧版本")
	h.want(
		"Claude Code 旧版本 2.1.337",
		"~/.local/share/claude/versions/2.1.337",
		"1.40 GB",
		"Claude Code 旧版本 2.1.345",
		"1.00 GB",
	)

	h.click("展开 Claude Code")
	h.want(
		"11月6日 10:00 · /Users/test/Project/a",
		"12月6日 10:00 · /Users/test/Project/a",
		"9月7日 10:00 · /Users/test/Project/b",
	)
	if h.tt.HasText("重构清理规则") {
		t.Fatal("未展开 Codex 时不应显示其会话")
	}
	h.click("展开 Codex")
	h.want("重构清理规则")
	if h.tt.HasText("排查构建脚本") {
		t.Fatal("未展开 OpenCode 时不应显示其会话")
	}
	h.click("展开 OpenCode")
	h.want(
		"排查构建脚本",
		"12月12日 10:00",
		"~/.local/share/opencode/opencode.db#ses_d",
	)

	h.click("展开 缓存和临时文件")
	h.want(
		"Codex 网页缓存",
		"~/Library/Caches/Codex/Default/Cache",
		"10.0 MB",
		"Codex Temp",
		"共 2 项，位于 ~/.codex/.tmp",
		"3.50 MB",
		"Codex 组件缓存",
		"使用中",
		"57.0 MB",
		"Magpie Cache",
		"140 MB",
	)
	h.click("勾选 Codex 组件缓存") // 被挡住，禁用
	if len(h.m.aiSelected()) != 5 {
		t.Fatalf("点被挡住的缓存行不应改变勾选：%d", len(h.m.aiSelected()))
	}
	h.click("勾选 Codex Temp") // 原来已选：整行取消
	if len(h.m.aiSelected()) != 3 {
		t.Fatalf("取消 Codex Temp 后应剩旧版本 2 项 + ai.codex：%d", len(h.m.aiSelected()))
	}
	if !h.m.aiSel["ai.claude.versions:~/.local/share/claude/versions/2.1.337"] ||
		!h.m.aiSel["ai.claude.versions:~/.local/share/claude/versions/2.1.345"] ||
		!h.m.aiSel["ai.codex:~/Library/Caches/Codex/Default/Cache"] {
		t.Fatal("取消 Codex Temp 后旧版本和 ai.codex 应仍选中")
	}
}

func TestAIHistoryCollapsedByDefault(t *testing.T) {
	now := time.Now()
	items := []core.Item{
		item(core.CatAI, aiHistA, "11月6日 10:00 · /Users/test/Project/a", 10_000_000, false, ""),
	}
	items[0].Disposal, items[0].Group, items[0].ModTime = core.ToTrash, "Claude Code", now.AddDate(0, 0, -40)
	be := &fakeBackend{res: fakeResult(), aiRes: &core.ScanResult{Categories: []core.CategoryResult{{
		ID: core.CatAI, Title: "AI 工具清理与维护", Items: items,
	}}}}
	h := newHarness(t, be)
	enterAI(h)
	h.want(
		"对话历史",
		"旧会话移到废纸篓，需要时可以找回",
		"Claude Code",
		"已选 0/1",
	)
	if h.tt.HasText("11月6日 10:00 · /Users/test/Project/a") {
		t.Fatal("历史分组应默认收起")
	}
	h.click("展开 Claude Code")
	h.want(
		"11月6日 10:00 · /Users/test/Project/a",
		"~/.claude/projects/-Users-test-Project-a/11111111-2222-3333-4444-555555555555.jsonl",
	)
}

func TestAIOpenCodeOnlyConfirm(t *testing.T) {
	const (
		permID  = "ai.history.opencode:~/.local/share/opencode/opencode.db#ses_perm"
		trashID = "ai.history.opencode:~/.opencode/sessions/ses_old.jsonl"
	)
	items := []core.Item{
		item(core.CatAI, permID, "排查构建脚本", 2_000_000, false, ""),
		item(core.CatAI, trashID, "旧会话", 10_000_000, false, ""),
	}
	items[0].Disposal, items[0].Group = core.Permanent, "OpenCode"
	items[0].Path = "/Users/test/.local/share/opencode/opencode.db"
	items[0].Note = "从数据库删除并压缩数据库，删除后无法恢复"
	items[1].Disposal, items[1].Group = core.ToTrash, "OpenCode"
	be := &fakeBackend{res: fakeResult(), aiRes: &core.ScanResult{Categories: []core.CategoryResult{{
		ID: core.CatAI, Title: "AI 工具清理与维护", Items: items,
	}}}}
	h := newHarness(t, be)
	enterAI(h)
	h.want("旧会话：文件型的移到废纸篓，数据库里的直接删除", "OpenCode", "已选 0/2")
	h.click("展开 OpenCode")
	h.want("排查构建脚本", "旧会话")

	h.click("勾选 排查构建脚本")
	h.want("已选 1 项", "清理 · 2.00 MB")
	h.click("清理 · 2.00 MB")
	h.want(
		"清理 1 项？",
		"将释放约 2.00 MB",
		"永久删除 1 项（2.00 MB）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。",
	)
	if h.tt.HasText("移到废纸篓 1 项") {
		t.Fatal("只有永久删除的历史项时不应出现移到废纸篓行")
	}
	h.click("取消")
	if h.m.confirm {
		t.Fatal("取消后应关闭确认框")
	}

	h.click("勾选 旧会话")
	h.want("已选 2 项", "清理 · 12.0 MB")
	h.click("清理 · 12.0 MB")
	h.want(
		"清理 2 项？",
		"将释放约 12.0 MB",
		"永久删除 1 项（2.00 MB）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。",
		"移到废纸篓 1 项（10.0 MB）：对话历史，需要时可以从废纸篓找回。",
	)
	h.click("确认清理")
	h.drain(150 * time.Millisecond)
	if h.m.phase != phaseDone || len(h.runs()) != 1 {
		t.Fatalf("确认后应清理完成：phase=%v runs=%d", h.m.phase, len(h.runs()))
	}
	wantIDs := map[string]bool{permID: true, trashID: true}
	got := h.runs()[0]
	if len(got) != 2 {
		t.Fatalf("清理清单应有 2 项：%s", ids(got))
	}
	for _, it := range got {
		if !wantIDs[it.ID] {
			t.Fatalf("清理清单里不应有 %s", it.ID)
		}
	}
}

func TestAIQuickSelectChips(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	enterAI(h)
	h.click("清空")
	h.want("已选 0 项", "清理 · 0 B")

	h.click("15 天前")
	if h.m.aiChip != 15 {
		t.Fatalf("aiChip = %d，want 15", h.m.aiChip)
	}
	for _, id := range []string{aiHistA, aiHistC, aiHistX, aiHistD} {
		if !h.m.aiSel[id] {
			t.Fatalf("15 天前应选中 %s", id)
		}
	}
	for _, id := range []string{aiHistB, aiHistE} {
		if h.m.aiSel[id] {
			t.Fatalf("15 天前不应选中 %s", id)
		}
	}
	if len(h.m.aiSelected()) != 4 {
		t.Fatalf("15 天前应选 4 项：%d", len(h.m.aiSelected()))
	}
	h.want(
		"已选 4 项",
		"清理 · 62.0 MB",
		"62.0 MB / 68.0 MB",
		"已选 2/3 · 40.0 MB",
		"已选 1/1 · 20.0 MB",
		"已选 1/2 · 2.00 MB",
	)
	h.click("15 天前") // 再点一次取消
	if h.m.aiChip != 0 || len(h.m.aiSelected()) != 0 {
		t.Fatalf("再点 15 天前应取消：chip=%d sel=%d", h.m.aiChip, len(h.m.aiSelected()))
	}
	h.want("已选 0 项", "清理 · 0 B", "68.0 MB")
	if h.tt.HasText("62.0 MB / 68.0 MB") {
		t.Fatal("取消后分区标题不应再显示选中大小")
	}

	h.click("30 天前")
	if h.m.aiChip != 30 {
		t.Fatalf("aiChip = %d，want 30", h.m.aiChip)
	}
	for _, id := range []string{aiHistA, aiHistC, aiHistX} {
		if !h.m.aiSel[id] {
			t.Fatalf("30 天前应选中 %s", id)
		}
	}
	if h.m.aiSel[aiHistB] || h.m.aiSel[aiHistD] || h.m.aiSel[aiHistE] {
		t.Fatal("30 天前不应选中更近的会话")
	}
	if len(h.m.aiSelected()) != 3 {
		t.Fatalf("30 天前应选 3 项：%d", len(h.m.aiSelected()))
	}
	h.want(
		"已选 3 项",
		"移到废纸篓 · 60.0 MB",
		"60.0 MB / 68.0 MB",
		"已选 0/2",
	)

	h.click("60 天前")
	if h.m.aiChip != 60 {
		t.Fatalf("aiChip = %d，want 60", h.m.aiChip)
	}
	if h.m.aiSel[aiHistA] || h.m.aiSel[aiHistB] || !h.m.aiSel[aiHistC] || !h.m.aiSel[aiHistX] {
		t.Fatal("60 天前应只选 100 天前与 70 天前的会话")
	}
	if len(h.m.aiSelected()) != 2 {
		t.Fatalf("60 天前应选 2 项：%d", len(h.m.aiSelected()))
	}
	h.want("已选 2 项", "移到废纸篓 · 50.0 MB", "50.0 MB / 68.0 MB")

	h.click("90 天前")
	if h.m.aiChip != 90 {
		t.Fatalf("aiChip = %d，want 90", h.m.aiChip)
	}
	if !h.m.aiSel[aiHistC] || h.m.aiSel[aiHistA] || h.m.aiSel[aiHistX] {
		t.Fatal("90 天前应只选 100 天前的会话")
	}
	if len(h.m.aiSelected()) != 1 {
		t.Fatalf("90 天前应选 1 项：%d", len(h.m.aiSelected()))
	}
	h.want("已选 1 项", "移到废纸篓 · 30.0 MB", "30.0 MB / 68.0 MB")

	h.click("90 天前") // 再点一次取消
	if h.m.aiChip != 0 || len(h.m.aiSelected()) != 0 {
		t.Fatalf("再点 90 天前应取消：chip=%d sel=%d", h.m.aiChip, len(h.m.aiSelected()))
	}
	h.want("已选 0 项", "清理 · 0 B")

	h.click("15 天前")
	h.click("展开 Claude Code")
	h.click("勾选 11月6日 10:00 · /Users/test/Project/a")
	if h.m.aiChip != 0 {
		t.Fatalf("手动改勾选应清掉 chip：%d", h.m.aiChip)
	}
	if h.m.aiSel[aiHistA] || !h.m.aiSel[aiHistC] || !h.m.aiSel[aiHistX] || !h.m.aiSel[aiHistD] {
		t.Fatal("手动取消 11月6日 后其余历史项应仍选中")
	}
	if len(h.m.aiSelected()) != 3 {
		t.Fatalf("应选 3 项：%d", len(h.m.aiSelected()))
	}
	h.want("已选 3 项", "清理 · 52.0 MB")

	h.click("推荐")
	if h.m.aiChip != 0 {
		t.Fatalf("推荐应清掉 chip：%d", h.m.aiChip)
	}
	if len(h.m.aiSelected()) != 5 {
		t.Fatalf("推荐应选 5 项（旧版本 2 + 缓存 3）：%d", len(h.m.aiSelected()))
	}
	for _, id := range []string{
		"ai.claude.versions:~/.local/share/claude/versions/2.1.337",
		"ai.claude.versions:~/.local/share/claude/versions/2.1.345",
		"ai.codex:~/Library/Caches/Codex/Default/Cache",
		"ai.codex.tmp:~/.codex/.tmp/plugins",
		"ai.codex.tmp:~/.codex/.tmp/tmp-1",
	} {
		if !h.m.aiSel[id] {
			t.Fatalf("推荐应选中 %s", id)
		}
	}
	h.click("30 天前")
	if !h.m.aiSel["ai.claude.versions:~/.local/share/claude/versions/2.1.337"] {
		t.Fatal("时间筛选不应改动旧版本的勾选")
	}
	if len(h.m.aiSelected()) != 8 {
		t.Fatalf("推荐 + 30 天前应选 8 项：%d", len(h.m.aiSelected()))
	}
}

func TestAIConfirmDialogAndDone(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	enterAI(h)

	h.click("清理 · 2.41 GB")
	h.want(
		"清理 5 项？",
		"将释放约 2.41 GB",
		"永久删除 3 项（13.5 MB）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。",
		"移到废纸篓 2 项（2.40 GB）：旧版本，需要时可以从废纸篓找回。",
		"清理时相关 app 如果正在运行，会自动跳过；过程中可以取消，当前这一项做完就停。",
		"取消",
		"确认清理",
	)
	if !h.m.confirm {
		t.Fatal("点清理应打开确认框")
	}
	h.click("取消")
	if h.m.confirm || len(h.runs()) != 0 {
		t.Fatalf("取消后应关闭确认框且不开始清理：confirm=%v runs=%d", h.m.confirm, len(h.runs()))
	}

	h.click("清理 · 2.41 GB")
	h.click("确认清理")
	h.drain(150 * time.Millisecond)
	if h.m.phase != phaseDone || len(h.runs()) != 1 {
		t.Fatalf("确认后应清理完成：phase=%v runs=%d", h.m.phase, len(h.runs()))
	}
	wantIDs := map[string]bool{
		"ai.claude.versions:~/.local/share/claude/versions/2.1.337": true,
		"ai.claude.versions:~/.local/share/claude/versions/2.1.345": true,
		"ai.codex:~/Library/Caches/Codex/Default/Cache":             true,
		"ai.codex.tmp:~/.codex/.tmp/plugins":                        true,
		"ai.codex.tmp:~/.codex/.tmp/tmp-1":                          true,
	}
	got := h.runs()[0]
	if len(got) != len(wantIDs) {
		t.Fatalf("清理清单应有 %d 项：%s", len(wantIDs), ids(got))
	}
	for _, it := range got {
		if !wantIDs[it.ID] {
			t.Fatalf("清理清单里不应有 %s", it.ID)
		}
	}
	h.want("已释放 2.41 GB", "清理了 5 项", "完成")
	h.click("完成")
	if h.m.phase != phaseHome || h.m.aiRes != nil || len(h.m.aiSel) != 0 || h.m.aiChip != 0 || h.m.FullPage() {
		t.Fatalf("完成后应回到首屏并清空 AI 状态：phase=%v aiRes=%v aiSel=%d aiChip=%d full=%v",
			h.m.phase, h.m.aiRes, len(h.m.aiSel), h.m.aiChip, h.m.FullPage())
	}

	// 全移到废纸篓的确认框
	enterAI(h)
	h.click("清空")
	h.click("30 天前")
	h.want("已选 3 项", "移到废纸篓 · 60.0 MB")
	h.click("移到废纸篓 · 60.0 MB")
	h.want(
		"移到废纸篓 3 项？",
		"将释放约 60.0 MB",
		"移到废纸篓 3 项（60.0 MB）：对话历史，需要时可以从废纸篓找回。",
	)
	if !h.m.confirm {
		t.Fatal("点移到废纸篓应打开确认框")
	}
	h.click("取消")
	if h.m.confirm {
		t.Fatal("取消后应关闭确认框")
	}

	// 混合 + 永久删除的数据库历史 + Worktree + 「旧版本和对话历史」
	h.click("推荐")
	h.click("15 天前")
	h.click("勾选 fix-login")
	h.want("已选 10 项")
	h.click("清理 · 2.48 GB")
	h.want(
		"清理 10 项？",
		"将释放约 2.48 GB",
		"永久删除 3 项（13.5 MB）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。",
		"永久删除 1 项（2.00 MB）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。",
		"移到废纸篓 5 项（2.46 GB）：旧版本和对话历史，需要时可以从废纸篓找回。",
		"移除 1 个 Worktree（8.00 MB）：用 git worktree remove 移除干净的工作树，分支保留。",
		"确认清理",
	)
	h.click("取消")
}

func TestHistoryOlderThan(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)
	it := core.Item{}
	for _, days := range []int{15, 30, 60, 90} {
		it.ModTime = now.Add(-time.Duration(days) * 24 * time.Hour)
		if historyOlderThan(it, days, now) {
			t.Fatalf("刚好 %d 天不应算更早", days)
		}
		it.ModTime = now.Add(-time.Duration(days)*24*time.Hour - time.Second)
		if !historyOlderThan(it, days, now) {
			t.Fatalf("超过 %d 天 1 秒应算更早", days)
		}
		it.ModTime = now.Add(-time.Duration(days)*24*time.Hour + time.Second)
		if historyOlderThan(it, days, now) {
			t.Fatalf("不到 %d 天不应算更早", days)
		}
	}
}

func TestAIMixedCacheRowSelection(t *testing.T) {
	const (
		tmpOK    = "ai.codex.tmp:~/.codex/.tmp/ok"
		tmpBusy  = "ai.codex.tmp:~/.codex/.tmp/busy"
		lmStudio = "ai.others:~/Library/Caches/com.lmstudio.lmstudio"
		filo     = "ai.others:~/Library/Caches/com.filo.client"
	)
	items := []core.Item{
		item(core.CatAI, tmpOK, "ok", 1_000, true, ""),
		item(core.CatAI, tmpBusy, "busy", 2_000, true, "ChatGPT 正在运行"),
		item(core.CatAI, lmStudio, "LM Studio", 3_000, true, ""),
		item(core.CatAI, filo, "Filo", 4_000, true, ""),
	}
	be := &fakeBackend{res: fakeResult(), aiRes: &core.ScanResult{Categories: []core.CategoryResult{{
		ID: core.CatAI, Title: "AI 工具清理与维护", Items: items,
	}}}}
	h := newHarness(t, be)
	enterAI(h)

	wantSel := lmStudio + "," + filo
	if got := ids(h.m.aiSelected()); got != wantSel {
		t.Fatalf("混合缓存行被挡住时，整行（含未挡住项）都不应默认勾选：%s", got)
	}
	h.want("已选 2 项", "已选 2/4 · 7.00 KB", "清理 · 7.00 KB", "7.00 KB")

	h.click("展开 缓存和临时文件")
	h.want("Codex Temp", "使用中", "AI app 缓存")
	h.click("勾选 Codex Temp") // 整行被挡住，禁用
	if got := ids(h.m.aiSelected()); got != wantSel {
		t.Fatalf("点被挡住的混合缓存行不应改变勾选：%s", got)
	}

	// 即使直接调用勾选方法，整行被挡住时也不能选中其中未挡住的项。
	var codexItems []core.Item
	for _, it := range h.m.aiItems() {
		if it.RuleID == "ai.codex.tmp" {
			codexItems = append(codexItems, it)
		}
	}
	if len(codexItems) != 2 {
		t.Fatalf("应有 2 个 ai.codex.tmp 项：%+v", codexItems)
	}
	h.m.aiToggleItems(codexItems)
	h.m.aiToggleItem(codexItems[0])
	if h.m.aiSel[tmpOK] || h.m.aiSel[tmpBusy] {
		t.Fatal("整行被挡住时不应勾选其中任何一项")
	}

	// 残留的旧勾选也不应计入已选和分组计数。
	h.m.aiSel[tmpOK] = true
	if got := ids(h.m.aiSelected()); got != wantSel {
		t.Fatalf("aiSelected 不应包含被挡住行里的项：%s", got)
	}
	h.tt.Frame()
	h.want("已选 2 项", "已选 2/4 · 7.00 KB")
	delete(h.m.aiSel, tmpOK)

	h.click("全选")
	if got := ids(h.m.aiSelected()); got != wantSel {
		t.Fatalf("全选不应选中被挡住行里的项：%s", got)
	}
	h.want("已选 2 项")

	// 全部可选的混合行照常整行勾选/取消。
	h.click("勾选 AI app 缓存")
	if len(h.m.aiSelected()) != 0 {
		t.Fatalf("取消全可选的缓存行后应 0 项：%d", len(h.m.aiSelected()))
	}
	h.want("已选 0 项", "已选 0/4")
	h.click("勾选 AI app 缓存")
	if got := ids(h.m.aiSelected()); got != wantSel {
		t.Fatalf("全可选的缓存行应整行选中：%s", got)
	}
	h.want("已选 2 项", "已选 2/4 · 7.00 KB")
}

func TestAIScanErrorFromResultsDoesNotLeakToHome(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiErr: errors.New("ai scan failed")}
	h := newHarness(t, be)
	h.click("扫描")
	h.drain(100 * time.Millisecond)
	h.click("清空")
	h.click("展开 AI 工具")
	h.click("清理与维护 ›")
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseResults || h.m.aiReturn != phaseResults {
		t.Fatalf("AI 扫描失败应回到结果页：phase=%v return=%v err=%v", h.m.phase, h.m.aiReturn, h.m.scanErr)
	}
	if h.m.scanErr != nil {
		t.Fatalf("回到结果页不应留下隐藏的扫描错误：%v", h.m.scanErr)
	}
	h.click("关闭，回到首屏")
	if h.m.phase != phaseHome {
		t.Fatalf("关闭结果页应回到首屏：phase=%v", h.m.phase)
	}
	h.tt.Frame()
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, "扫描失败") {
			t.Fatalf("首屏不应显示过期的扫描失败：%q", s)
		}
	}
}

func TestAISelectionControls(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	enterAI(h)
	if len(h.m.aiSelected()) != 5 {
		t.Fatalf("默认应选 5 项：%d", len(h.m.aiSelected()))
	}
	for _, id := range []string{
		"ai.claude.versions:~/.local/share/claude/versions/2.1.337",
		"ai.claude.versions:~/.local/share/claude/versions/2.1.345",
		"ai.codex:~/Library/Caches/Codex/Default/Cache",
		"ai.codex.tmp:~/.codex/.tmp/plugins",
		"ai.codex.tmp:~/.codex/.tmp/tmp-1",
	} {
		if !h.m.aiSel[id] {
			t.Fatalf("默认应选中 %s", id)
		}
	}
	for _, it := range h.m.aiItems() {
		if strings.HasPrefix(it.RuleID, "ai.history.") || it.RuleID == "ai.worktrees" {
			if h.m.aiSel[it.ID] {
				t.Fatalf("历史 / Worktree 默认不选：%s", it.ID)
			}
		}
	}
	h.want("已选 5 项")

	h.click("全选")
	if len(h.m.aiSelected()) != 12 {
		t.Fatalf("全选应选 12 项：%d", len(h.m.aiSelected()))
	}
	for _, id := range []string{
		"ai.codex.components:~/Library/Application Support/Codex/component_crx_cache",
		"ai.magpie.cache:~/.cache/magpie",
		"ai.worktrees:~/Project/tools/vole/.worktrees/wip",
	} {
		if h.m.aiSel[id] {
			t.Fatalf("被挡住的项不应选中：%s", id)
		}
	}
	h.want("已选 12 项")

	h.click("清空")
	if len(h.m.aiSelected()) != 0 {
		t.Fatalf("清空后应 0 项：%d", len(h.m.aiSelected()))
	}
	h.click("清理 · 0 B")
	if h.m.confirm {
		t.Fatal("没选时不应弹确认框")
	}

	h.click("展开 缓存和临时文件")
	h.click("勾选 Codex 组件缓存") // 禁用
	if len(h.m.aiSelected()) != 0 {
		t.Fatalf("禁用勾选框不应改变选择：%d", len(h.m.aiSelected()))
	}
	h.click("勾选 缓存和临时文件")
	if len(h.m.aiSelected()) != 3 {
		t.Fatalf("勾选缓存组应选 3 项：%d", len(h.m.aiSelected()))
	}
	h.want("清理 · 13.5 MB")
	h.click("勾选 缓存和临时文件")
	if len(h.m.aiSelected()) != 0 {
		t.Fatalf("再点缓存组应全不选：%d", len(h.m.aiSelected()))
	}

	h.click("勾选 Codex Temp")
	if len(h.m.aiSelected()) != 2 {
		t.Fatalf("勾选 Codex Temp 应选 2 项：%d", len(h.m.aiSelected()))
	}
	h.want("清理 · 3.50 MB")
	h.click("勾选 Codex Temp")
	if len(h.m.aiSelected()) != 0 {
		t.Fatalf("再点 Codex Temp 应全不选：%d", len(h.m.aiSelected()))
	}

	h.click("勾选 fix-login")
	if len(h.m.aiSelected()) != 1 {
		t.Fatalf("勾选 fix-login 应选 1 项：%d", len(h.m.aiSelected()))
	}
	h.want("清理 · 8.00 MB")
}

func TestAISectionSelectedSizesAllSections(t *testing.T) {
	be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}
	h := newHarness(t, be)
	enterAI(h)
	h.click("清空")
	h.click("展开 缓存和临时文件")
	h.click("勾选 Codex 网页缓存")
	h.want("10.0 MB / 2.41 GB", "已选 1/5 · 10.0 MB")
	h.click("勾选 fix-login")
	h.want("8.00 MB")
	if h.tt.HasText("8.00 MB / 8.00 MB") {
		t.Fatal("Worktree 选中大小等于总大小时不应显示「8.00 MB / 8.00 MB」")
	}
}
