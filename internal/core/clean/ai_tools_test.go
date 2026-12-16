// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func scanAITools(t *testing.T, f *fakeEnv) *ScanResult {
	t.Helper()
	res, err := ScanAITools(context.Background(), f.Env, ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func itemsByRule(res *ScanResult, ruleID string) []Item {
	var out []Item
	for _, it := range res.Items() {
		if it.RuleID == ruleID {
			out = append(out, it)
		}
	}
	return out
}

func TestAIToolFramework(t *testing.T) {
	// Categories() 的 AI 类目仍只有 aiRules()，不含 AI 页面的新规则。
	var catRules []Rule
	found := false
	for _, c := range Categories() {
		if c.ID == CatAI {
			catRules, found = c.Rules, true
		}
	}
	if !found {
		t.Fatal("Categories() 里应有 AI 工具类目")
	}
	if len(catRules) != len(aiRules()) {
		t.Fatalf("通用清理 AI 类目的规则数应等于 aiRules()：%d != %d", len(catRules), len(aiRules()))
	}
	for _, id := range []string{"ai.claude.versions", "ai.worktrees", "ai.history.claude"} {
		for _, r := range catRules {
			if r.ID == id {
				t.Fatalf("通用清理 AI 类目不应包含新规则 %s", id)
			}
		}
	}

	// AIToolRules() 的前 len(aiRules()) 个 ID 与 aiRules() 逐一相同。
	all := AIToolRules()
	base := aiRules()
	if len(all) < len(base) {
		t.Fatalf("AIToolRules() 应至少包含 aiRules()：%d < %d", len(all), len(base))
	}
	for i := range base {
		if all[i].ID != base[i].ID {
			t.Fatalf("AIToolRules()[%d] = %s，应为 %s", i, all[i].ID, base[i].ID)
		}
	}

	// ScanAITools 只扫 CatAI 一个类别，能扫到现有 aiRules() 的项。
	f := newFakeEnv(t)
	f.file(t, "Library/Caches/Codex/Default/Cache/a", 1024)
	res := scanAITools(t, f)
	if len(res.Categories) != 1 || res.Categories[0].ID != CatAI {
		t.Fatalf("应只返回 CatAI 一个类别：%+v", res.Categories)
	}
	if _, ok := find(res, "ai.codex:~/Library/Caches/Codex/Default/Cache"); !ok {
		t.Fatal("应扫到 ai.codex 缓存项")
	}
}

func TestAICleanException(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home

	// Codex Application Support 的三个叶子缓存目录放行，其余仍受保护。
	for _, leaf := range []string{"component_crx_cache", "WasmTtsEngine", "GraphiteDawnCache"} {
		root := filepath.Join(home, "Library", "Application Support", "Codex", leaf)
		if protectedPath(root, home) {
			t.Errorf("%s 应放行", root)
		}
		if protectedPath(filepath.Join(root, "x"), home) {
			t.Errorf("%s 的子项应放行", root)
		}
	}
	for _, p := range []string{
		filepath.Join(home, "Library", "Application Support", "Codex", "Default"),
		filepath.Join(home, "Library", "Application Support", "Codex", "component_crx_cache2"),
	} {
		if !protectedPath(p, home) {
			t.Errorf("%s 仍应受保护", p)
		}
	}

	uuid := "11111111-2222-3333-4444-555555555555"
	projects := filepath.Join(home, ".claude", "projects", "-Users-a")
	claudeSession := filepath.Join(projects, uuid+".jsonl")
	claudeDir := filepath.Join(projects, uuid)

	if !aiCleanException(claudeSession, home) {
		t.Errorf("Claude 会话 jsonl 应放行：%s", claudeSession)
	}
	// 同名目录只有在旁边有对应 .jsonl 时才放行。
	if aiCleanException(filepath.Join(claudeDir, "sub"), home) {
		t.Error("没有同名 .jsonl 时会话目录不应放行")
	}
	f.file(t, ".claude/projects/-Users-a/"+uuid+".jsonl", 10)
	if !aiCleanException(filepath.Join(claudeDir, "sub"), home) {
		t.Error("有同名 .jsonl 时会话目录应放行")
	}
	if aiCleanException(filepath.Join(projects, "memory", "x"), home) {
		t.Error("memory/ 不应放行")
	}
	if aiCleanException(filepath.Join(projects, "not-a-uuid.jsonl"), home) {
		t.Error("非 UUID 会话文件不应放行")
	}

	codex := filepath.Join(home, ".codex")
	for _, rel := range []string{
		filepath.Join("sessions", "2026", "11", "18", "rollout-2026-11-18T10-42-05-x.jsonl.zst"),
		filepath.Join("sessions", "2026", "11", "18", "rollout-2026-11-18T10-42-05-x.jsonl"),
		filepath.Join("archived_sessions", "rollout-a.jsonl.zst"),
	} {
		if !aiCleanException(filepath.Join(codex, rel), home) {
			t.Errorf("Codex 会话应放行：%s", rel)
		}
	}
	for _, rel := range []string{
		filepath.Join("sessions", "2026", "11", "18", "notes.jsonl"),
		filepath.Join("archived_sessions", "sub", "rollout-a.jsonl.zst"),
	} {
		if aiCleanException(filepath.Join(codex, rel), home) {
			t.Errorf("Codex 非会话文件不应放行：%s", rel)
		}
	}
}

func TestClaudeOldVersions(t *testing.T) {
	f := newFakeEnv(t)
	versions := filepath.Join(f.Home, ".local/share/claude/versions")
	for _, name := range []string{"2.1.337", "2.1.345", "2.1.347"} {
		f.file(t, filepath.Join(".local/share/claude/versions", name), 1024)
	}
	binDir := filepath.Join(f.Home, ".local/bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(binDir, "claude")
	if err := os.Symlink("../share/claude/versions/2.1.347", link); err != nil {
		t.Fatal(err)
	}
	f.procs.Paths = []string{"/users/test/.local/share/claude/versions/2.1.345"}

	// symlink 指向 2.1.347，进程在跑 2.1.345：只列 2.1.337。
	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.claude.versions")
	if len(items) != 1 {
		t.Fatalf("应只列 1 个旧版本，实际 %d：%+v", len(items), items)
	}
	it := items[0]
	if it.ID != "ai.claude.versions:~/.local/share/claude/versions/2.1.337" {
		t.Errorf("ID = %q", it.ID)
	}
	if it.Disposal != ToTrash || !it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Title != "Claude Code 旧版本 2.1.337" {
		t.Errorf("Title = %q", it.Title)
	}
	if it.Note != "Claude Code 的旧版本，当前使用的是 2.1.347" {
		t.Errorf("Note = %q", it.Note)
	}

	// 删掉 symlink 后：保留版本号最大的 2.1.347，列出 2.1.337、2.1.345。
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	f.procs.Paths = nil
	checkOldVersions := func(wantIDs ...string) {
		t.Helper()
		res := scanAITools(t, f)
		items := itemsByRule(res, "ai.claude.versions")
		if len(items) != len(wantIDs) {
			t.Fatalf("应列 %d 项，实际 %d：%+v", len(wantIDs), len(items), items)
		}
		byID := map[string]Item{}
		for _, it := range items {
			byID[it.ID] = it
		}
		for _, id := range wantIDs {
			it, ok := byID["ai.claude.versions:~/.local/share/claude/versions/"+id]
			if !ok {
				t.Fatalf("缺少 %s，实际：%v", id, byID)
			}
			if it.Note != "Claude Code 的旧版本，当前使用的是 2.1.347" {
				t.Errorf("%s 的 Note = %q", id, it.Note)
			}
		}
	}
	checkOldVersions("2.1.337", "2.1.345")

	// symlink 指向 versions 目录之外：仍按最高版本保留 2.1.347。
	if err := os.MkdirAll(filepath.Join(f.Home, ".local/share/other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../share/other/9.9.9", link); err != nil {
		t.Fatal(err)
	}
	checkOldVersions("2.1.337", "2.1.345")

	// 子目录和 symlink 都不列。
	if err := os.Mkdir(filepath.Join(versions, "old-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("2.1.347", filepath.Join(versions, "9.9.9")); err != nil {
		t.Fatal(err)
	}
	checkOldVersions("2.1.337", "2.1.345")

	// 进程快照报错时返回 error（判断不了运行中版本就不列）。
	f.procErr = errors.New("ps failed")
	if _, err := claudeOldVersions(context.Background(), f.Env); err == nil {
		t.Error("进程快照报错时应返回 error")
	}
	f.procErr = nil

	// 只剩一个版本时为空。
	for _, name := range []string{"2.1.337", "2.1.345"} {
		if err := os.Remove(filepath.Join(versions, name)); err != nil {
			t.Fatal(err)
		}
	}
	if items := itemsByRule(scanAITools(t, f), "ai.claude.versions"); len(items) != 0 {
		t.Errorf("只剩一个版本时不应列出：%+v", items)
	}

	// 删掉整个 versions 目录不报错。
	if err := os.RemoveAll(versions); err != nil {
		t.Fatal(err)
	}
	if cands, err := claudeOldVersions(context.Background(), f.Env); err != nil || cands != nil {
		t.Errorf("versions 目录不存在时应返回 nil, nil：%v, %v", cands, err)
	}

	// compareVersions：按点分段数字比较，缺段按 0；空段或非数字段返回 0。
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"2.1.10", "2.1.9", 1},
		{"2.1.9", "2.1.10", -1},
		{"2.2", "2.2.0", 0},
		{"abc", "2.1", 0},
		{"2.1.", "2.1", 0},
		{"2.1", "", 0},
	} {
		got := compareVersions(c.a, c.b)
		if c.want > 0 && got <= 0 || c.want < 0 && got >= 0 || c.want == 0 && got != 0 {
			t.Errorf("compareVersions(%q, %q) = %d，want 符号 %d", c.a, c.b, got, c.want)
		}
	}

	// runningClaudeVersions：从可执行文件路径里取 /claude/versions/ 后的版本名。
	gotRunning := runningClaudeVersions(&ProcSnapshot{Paths: []string{
		"/users/a/.local/share/claude/versions/2.1.345/claude",
		"/users/a/.local/share/claude/versions/2.1.347",
	}})
	wantRunning := map[string]bool{"2.1.345": true, "2.1.347": true}
	if len(gotRunning) != len(wantRunning) || !gotRunning["2.1.345"] || !gotRunning["2.1.347"] {
		t.Errorf("runningClaudeVersions = %v，want %v", gotRunning, wantRunning)
	}
}

func TestProjectRootsDefault(t *testing.T) {
	f := newFakeEnv(t)
	for _, name := range []string{"Project", "code"} {
		if err := os.MkdirAll(filepath.Join(f.Home, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{filepath.Join(f.Home, "Project"), filepath.Join(f.Home, "code")}
	if got := existingProjectRoots(f.Home); !slices.Equal(got, want) {
		t.Fatalf("existingProjectRoots = %v，want %v", got, want)
	}
}
