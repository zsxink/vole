// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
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
