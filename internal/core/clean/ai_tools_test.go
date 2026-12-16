// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"vole/internal/core/fsops"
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

	// AIToolRules() 的前 len(aiRules()) 个 ID 与 aiRules() 逐一相同；所有规则都属于 CatAI。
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
	for _, r := range all {
		if r.Category != CatAI {
			t.Errorf("AIToolRules() 规则 %s 的 Category = %q，want %q", r.ID, r.Category, CatAI)
		}
	}

	// ScanAITools 只扫 CatAI 一个类别，能扫到现有 aiRules() 和新规则的项，且项的 Category 都是 CatAI。
	f := newFakeEnv(t)
	f.file(t, "Library/Caches/Codex/Default/Cache/a", 1024)
	f.file(t, ".claude/cache/changelog.md", 1024)
	res := scanAITools(t, f)
	if len(res.Categories) != 1 || res.Categories[0].ID != CatAI {
		t.Fatalf("应只返回 CatAI 一个类别：%+v", res.Categories)
	}
	if _, ok := find(res, "ai.codex:~/Library/Caches/Codex/Default/Cache"); !ok {
		t.Fatal("应扫到 ai.codex 缓存项")
	}
	sawNewRule := false
	for _, it := range res.Items() {
		if it.Category != CatAI {
			t.Errorf("扫描项 %s 的 Category = %q，want %q", it.ID, it.Category, CatAI)
		}
		if it.RuleID == "ai.claude.cache" {
			sawNewRule = true
		}
	}
	if !sawNewRule {
		t.Fatal("应扫到新规则 ai.claude.cache 的项")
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

func TestAIToolCacheRules(t *testing.T) {
	f := newFakeEnv(t)
	f.file(t, ".claude/cache/changelog.md", 1024)
	f.file(t, ".codex/.tmp/plugins/a", 1024)
	f.file(t, ".codex/.tmp/plugins.sha", 1024)
	f.file(t, ".codex/.tmp/x.lock", 1024)
	f.file(t, "Library/Application Support/Codex/component_crx_cache/a", 1024)
	f.file(t, "Library/Application Support/Codex/WasmTtsEngine/b", 1024)
	f.file(t, "Library/Application Support/Codex/GraphiteDawnCache/c", 1024)
	f.file(t, "Library/Application Support/Codex/Default/secret", 1024)
	f.file(t, ".cache/magpie/x", 1024)
	f.file(t, "Library/Caches/magpie/y", 1024)
	f.file(t, "Library/Caches/com.yetone.magpie/z", 1024)
	f.file(t, "Library/Caches/Codex/Default/Cache/x", 1024)

	res := scanAITools(t, f)

	// Claude Code 缓存：Contents、默认勾选、永久删除。
	claude := itemsByRule(res, "ai.claude.cache")
	if len(claude) != 1 {
		t.Fatalf("ai.claude.cache 应列 1 项，实际 %d：%+v", len(claude), claude)
	}
	it := claude[0]
	if it.ID != "ai.claude.cache:~/.claude/cache" {
		t.Errorf("ID = %q", it.ID)
	}
	if it.Target != Contents || !it.Default || it.Disposal != Permanent {
		t.Errorf("Target/Default/Disposal = %v/%v/%v", it.Target, it.Default, it.Disposal)
	}
	if it.Title != "Claude Code 缓存" || it.Note != "下次打开时会重新生成。" {
		t.Errorf("Title/Note = %q/%q", it.Title, it.Note)
	}

	// Codex 临时文件：只列 plugins 目录，排除 *.lock 和 plugins.sha；Target 为 Whole。
	tmp := itemsByRule(res, "ai.codex.tmp")
	if len(tmp) != 1 {
		t.Fatalf("ai.codex.tmp 应只列 1 项，实际 %d：%+v", len(tmp), tmp)
	}
	if tmp[0].ID != "ai.codex.tmp:~/.codex/.tmp/plugins" {
		t.Errorf("ID = %q", tmp[0].ID)
	}
	if tmp[0].Target != Whole {
		t.Errorf("Target = %v，want Whole", tmp[0].Target)
	}
	if tmp[0].Note != "Codex 的临时文件；需要时会重新生成。" {
		t.Errorf("Note = %q", tmp[0].Note)
	}
	for _, it := range res.Items() {
		if strings.Contains(it.ID, "plugins.sha") || strings.Contains(it.ID, "x.lock") {
			t.Errorf("不应列出被排除的临时文件：%s", it.ID)
		}
	}

	// Codex Application Support 下的三个缓存叶子目录各列 1 项，Target 为 Contents。
	for _, c := range []struct {
		rule, id, title string
	}{
		{"ai.codex.components", "ai.codex.components:~/Library/Application Support/Codex/component_crx_cache", "Codex 组件缓存"},
		{"ai.codex.tts", "ai.codex.tts:~/Library/Application Support/Codex/WasmTtsEngine", "Codex TTS Engine"},
		{"ai.codex.graphite", "ai.codex.graphite:~/Library/Application Support/Codex/GraphiteDawnCache", "Codex Graphite Dawn Cache"},
	} {
		items := itemsByRule(res, c.rule)
		if len(items) != 1 {
			t.Fatalf("%s 应列 1 项，实际 %d：%+v", c.rule, len(items), items)
		}
		if items[0].ID != c.id {
			t.Errorf("%s 的 ID = %q", c.rule, items[0].ID)
		}
		if items[0].Target != Contents || !items[0].Default || items[0].Disposal != Permanent {
			t.Errorf("%s 的 Target/Default/Disposal = %v/%v/%v", c.rule, items[0].Target, items[0].Default, items[0].Disposal)
		}
		if items[0].Title != c.title || items[0].Note != "下次打开时会重新生成。" {
			t.Errorf("%s 的 Title/Note = %q/%q", c.rule, items[0].Title, items[0].Note)
		}
	}

	// Codex 的其他数据（Default/）不出现在任何项里。
	defaultRoot := filepath.Join(f.Home, "Library", "Application Support", "Codex", "Default")
	for _, it := range res.Items() {
		if strings.Contains(it.ID, "Application Support/Codex/Default") || strings.HasPrefix(it.Path, defaultRoot) {
			t.Errorf("Application Support/Codex/Default 不应被列出：%s", it.ID)
		}
	}

	// Magpie 三个缓存路径各 1 项。
	magpie := itemsByRule(res, "ai.magpie.cache")
	if len(magpie) != 3 {
		t.Fatalf("ai.magpie.cache 应列 3 项，实际 %d：%+v", len(magpie), magpie)
	}
	for _, wantID := range []string{
		"ai.magpie.cache:~/.cache/magpie",
		"ai.magpie.cache:~/Library/Caches/magpie",
		"ai.magpie.cache:~/Library/Caches/com.yetone.magpie",
	} {
		it, ok := find(res, wantID)
		if !ok {
			t.Errorf("缺少 %s", wantID)
			continue
		}
		if it.Target != Contents || !it.Default || it.Disposal != Permanent {
			t.Errorf("%s 的 Target/Default/Disposal = %v/%v/%v", wantID, it.Target, it.Default, it.Disposal)
		}
		if it.Note != "下次打开时会重新生成。" {
			t.Errorf("%s 的 Note = %q", wantID, it.Note)
		}
	}

	// 现有规则也被扫到。
	if _, ok := find(res, "ai.codex:~/Library/Caches/Codex/Default/Cache"); !ok {
		t.Fatal("应扫到现有 ai.codex 缓存项")
	}

	// Codex 在运行时，三条 Codex 缓存项被挡住；清掉后恢复可选。
	f.procs.Names["Codex"] = true
	res = scanAITools(t, f)
	for _, ruleID := range []string{"ai.codex.components", "ai.codex.tts", "ai.codex.graphite"} {
		items := itemsByRule(res, ruleID)
		if len(items) != 1 {
			t.Fatalf("%s 应列 1 项，实际 %d", ruleID, len(items))
		}
		if items[0].Block != BlockRunning || items[0].BlockApp != "Codex" {
			t.Errorf("%s 应被 Codex 挡住：Block=%v BlockApp=%q", ruleID, items[0].Block, items[0].BlockApp)
		}
	}
	delete(f.procs.Names, "Codex")
	res = scanAITools(t, f)
	for _, ruleID := range []string{"ai.codex.components", "ai.codex.tts", "ai.codex.graphite"} {
		items := itemsByRule(res, ruleID)
		if len(items) != 1 {
			t.Fatalf("%s 应列 1 项，实际 %d", ruleID, len(items))
		}
		if items[0].Block != BlockNone || items[0].Blocked != "" {
			t.Errorf("%s 清掉守卫后应可选：Block=%v Blocked=%q", ruleID, items[0].Block, items[0].Blocked)
		}
	}

	// Magpie 在运行时按进程名挡住前两项，再加 bundle id 时第三项也挡住；清空后全部恢复可选。
	f.procs.Names["magpie"] = true
	res = scanAITools(t, f)
	for _, id := range []string{"ai.magpie.cache:~/.cache/magpie", "ai.magpie.cache:~/Library/Caches/magpie"} {
		it := mustFind(t, res, id)
		if it.Block != BlockRunning {
			t.Errorf("%s 应被 magpie 挡住：Block=%v", id, it.Block)
		}
	}
	f.procs.BundleIDs["com.yetone.magpie"] = "/Applications/Magpie.app"
	res = scanAITools(t, f)
	if it := mustFind(t, res, "ai.magpie.cache:~/Library/Caches/com.yetone.magpie"); it.Block != BlockRunning {
		t.Errorf("com.yetone.magpie 应被挡住：Block=%v", it.Block)
	}
	delete(f.procs.Names, "magpie")
	delete(f.procs.BundleIDs, "com.yetone.magpie")
	res = scanAITools(t, f)
	for _, it := range itemsByRule(res, "ai.magpie.cache") {
		if it.Block != BlockNone || it.Blocked != "" {
			t.Errorf("%s 清空守卫后应可选：Block=%v Blocked=%q", it.ID, it.Block, it.Blocked)
		}
	}
}

func TestScanExtraAndModTime(t *testing.T) {
	scanExtra := func(f *fakeEnv, main string, extra []string) Item {
		t.Helper()
		rule := Rule{
			ID: "test.extra", Title: "t", Disposal: ToTrash,
			Custom: func(ctx context.Context, env *Env) ([]Candidate, error) {
				return []Candidate{{Path: main, Target: Whole, Extra: extra, Confirm: true}}, nil
			},
		}
		cat := scanCategory(context.Background(), f.Env, CategoryDef{ID: CatAI, Title: "t", Rules: []Rule{rule}}, nil, nil)
		if len(cat.Items) != 1 {
			t.Fatalf("应返回 1 项，实际 %d：%+v", len(cat.Items), cat.Items)
		}
		return cat.Items[0]
	}

	f := newFakeEnv(t)
	main := f.file(t, "main.jsonl", 1024)
	mainTime := time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(main, mainTime, mainTime); err != nil {
		t.Fatal(err)
	}
	f.file(t, "companion/a", 2048)
	companion := filepath.Join(f.Home, "companion")
	companionTime := time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(companion, companionTime, companionTime); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.Home, "link")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}

	it := scanExtra(f, main, []string{companion, link})
	if len(it.Extra) != 1 {
		t.Fatalf("Extra 应只含 companion（跳过 symlink），实际 %+v", it.Extra)
	}
	if it.Extra[0].Path != companion {
		t.Errorf("Extra[0].Path = %q，want %q", it.Extra[0].Path, companion)
	}
	if it.Extra[0].Ident == (Identity{}) {
		t.Error("Extra[0].Ident 应非零")
	}
	mainSize, err := diskUsage(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	companionSize, err := diskUsage(context.Background(), companion)
	if err != nil {
		t.Fatal(err)
	}
	if want := mainSize + companionSize; it.Size != want || it.Size <= mainSize {
		t.Errorf("Size = %d，want %d（主路径 %d）", it.Size, want, mainSize)
	}
	if !it.ModTime.Equal(companionTime) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, companionTime)
	}
	if it.Default {
		t.Error("Confirm 项 Default 应为 false")
	}

	// Extra 是 symlink：跳过，Extra 为空，大小只含主路径。
	f2 := newFakeEnv(t)
	main2 := f2.file(t, "main.jsonl", 1024)
	link2 := filepath.Join(f2.Home, "link")
	if err := os.Symlink(main2, link2); err != nil {
		t.Fatal(err)
	}
	it2 := scanExtra(f2, main2, []string{link2})
	if len(it2.Extra) != 0 {
		t.Fatalf("symlink 的 Extra 应跳过，实际 %+v", it2.Extra)
	}
	mainSize2, err := diskUsage(context.Background(), main2)
	if err != nil {
		t.Fatal(err)
	}
	if it2.Size != mainSize2 {
		t.Errorf("Size = %d，want 仅主路径 %d", it2.Size, mainSize2)
	}
}

func TestRunExtraFailureFreed(t *testing.T) {
	// scanItem 用 Custom 规则扫出一个带附加路径的 Whole 项（Extra/Size/Ident 都是真实值）。
	scanItem := func(t *testing.T, f *fakeEnv, main, extra string) Item {
		t.Helper()
		rule := Rule{
			ID: "test.extra", Title: "t", Disposal: Permanent, Target: Whole,
			Custom: func(ctx context.Context, env *Env) ([]Candidate, error) {
				return []Candidate{{Path: main, Target: Whole, Extra: []string{extra}, Confirm: true}}, nil
			},
		}
		cat := scanCategory(context.Background(), f.Env, CategoryDef{ID: CatAI, Title: "t", Rules: []Rule{rule}}, nil, nil)
		if len(cat.Items) != 1 {
			t.Fatalf("应返回 1 项，实际 %d：%+v", len(cat.Items), cat.Items)
		}
		it := cat.Items[0]
		it.RuleID = "ai.claude.cache" // 注册表里没有 test.extra；用一条无守卫、无 Custom 的已注册规则复核
		return it
	}
	runOneItem := func(t *testing.T, f *fakeEnv, it Item) Outcome {
		t.Helper()
		eligible := map[string]map[string]Candidate{
			it.RuleID: {it.Path: {Path: it.Path, Target: it.Target, Extra: extraPaths(it.Extra)}},
		}
		return runOne(context.Background(), f.Env, it, false, eligible)
	}

	t.Run("main removal fails", func(t *testing.T) {
		f := newFakeEnv(t)
		main := filepath.Join(f.Home, "extra-a", "main")
		if err := os.MkdirAll(filepath.Join(main, "locked"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(main, "locked", "f"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join(f.Home, "extra-a", "extra")
		if err := os.MkdirAll(extra, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(extra, "g"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		locked := filepath.Join(main, "locked")
		if err := os.Chmod(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		old := fsops.CurrentUID
		fsops.CurrentUID = func() int { return os.Getuid() + 1 }
		t.Cleanup(func() { fsops.CurrentUID = old; _ = os.Chmod(locked, 0o755) })

		it := scanItem(t, f, main, extra)
		o := runOneItem(t, f, it)
		if o.Status != StatusFailed || o.Freed != 0 {
			t.Fatalf("主路径删除失败应 Failed 且 Freed=0：%+v（Size=%d）", o, it.Size)
		}
		if !exists(main) || !exists(extra) {
			t.Fatal("失败时主路径和附加路径都应还在")
		}
	})

	t.Run("extra removal fails", func(t *testing.T) {
		f := newFakeEnv(t)
		main := filepath.Join(f.Home, "extra-b", "main")
		if err := os.MkdirAll(main, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(main, "f"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join(f.Home, "extra-b", "extra")
		if err := os.MkdirAll(filepath.Join(extra, "locked"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(extra, "locked", "g"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		locked := filepath.Join(extra, "locked")
		if err := os.Chmod(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		old := fsops.CurrentUID
		fsops.CurrentUID = func() int { return os.Getuid() + 1 }
		t.Cleanup(func() { fsops.CurrentUID = old; _ = os.Chmod(locked, 0o755) })

		it := scanItem(t, f, main, extra)
		mainSize, err := diskUsage(context.Background(), main)
		if err != nil {
			t.Fatal(err)
		}
		o := runOneItem(t, f, it)
		if o.Status != StatusFailed {
			t.Fatalf("附加路径删除失败应 Failed：%+v", o)
		}
		if o.Freed != mainSize || o.Freed >= it.Size {
			t.Fatalf("Freed = %d，want 主路径大小 %d（总大小 %d）", o.Freed, mainSize, it.Size)
		}
		if exists(main) {
			t.Fatal("主路径应已删除")
		}
		if !exists(extra) {
			t.Fatal("删除失败的附加路径应还在")
		}
	})
}

const (
	claudeSessionA      = "11111111-2222-3333-4444-555555555555"
	claudeSessionB      = "66666666-2222-3333-4444-555555555555"
	claudeSessionActive = "77777777-2222-3333-4444-555555555555"
	claudeSessionC      = "88888888-2222-3333-4444-555555555555"
	claudeSessionDead   = "99999999-2222-3333-4444-555555555555"
)

type claudeHistoryFixture struct {
	f           *fakeEnv
	jsonlA      string
	dirA        string
	jsonlB      string
	jsonlActive string
	jsonlC      string
	memory      string
	notes       string
	notUUID     string
	jsonlATime  time.Time
	dirATime    time.Time
}

func setupClaudeHistory(t *testing.T) *claudeHistoryFixture {
	t.Helper()
	f := newFakeEnv(t)
	write := func(rel, content string) string {
		p := filepath.Join(f.Home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	projA := ".claude/projects/-Users-x-Project-a"
	projB := ".claude/projects/-Users-x-Project-b"

	jsonlA := write(filepath.Join(projA, claudeSessionA+".jsonl"), `{"type":"x","cwd":"/Users/x/Project/a"}`)
	jsonlATime := time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(jsonlA, jsonlATime, jsonlATime); err != nil {
		t.Fatal(err)
	}
	dirA := filepath.Join(f.Home, projA, claudeSessionA)
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "sub.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	dirATime := time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(dirA, dirATime, dirATime); err != nil {
		t.Fatal(err)
	}

	jsonlB := write(filepath.Join(projA, claudeSessionB+".jsonl"), `{"type":"x"}`)
	jsonlActive := write(filepath.Join(projA, claudeSessionActive+".jsonl"), `{"type":"x"}`)
	memory := write(filepath.Join(projA, "memory", "notes.md"), strings.Repeat("m", 1024))
	notes := write(filepath.Join(projA, "notes.txt"), strings.Repeat("n", 1024))
	notUUID := write(filepath.Join(projA, "not-a-uuid.jsonl"), strings.Repeat("u", 1024))
	jsonlC := write(filepath.Join(projB, claudeSessionC+".jsonl"), `{"type":"x"}`)

	write(".claude/sessions/1.json", `{"pid":111,"sessionId":"`+claudeSessionActive+`"}`)
	write(".claude/sessions/2.json", `{"pid":222,"sessionId":"`+claudeSessionDead+`"}`)
	f.Env.PidAlive = func(pid int) bool { return pid == 111 }

	return &claudeHistoryFixture{
		f: f, jsonlA: jsonlA, dirA: dirA, jsonlB: jsonlB, jsonlActive: jsonlActive,
		jsonlC: jsonlC, memory: memory, notes: notes, notUUID: notUUID,
		jsonlATime: jsonlATime, dirATime: dirATime,
	}
}

func TestClaudeHistoryScan(t *testing.T) {
	fx := setupClaudeHistory(t)
	res := scanAITools(t, fx.f)
	items := itemsByRule(res, "ai.history.claude")
	if len(items) != 3 {
		t.Fatalf("ai.history.claude 应列 3 项，实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	itA, ok := byPath[fx.jsonlA]
	if !ok {
		t.Fatalf("缺少 %s；实际 %+v", fx.jsonlA, items)
	}
	if len(itA.Extra) != 1 || itA.Extra[0].Path != fx.dirA {
		t.Fatalf("1111 项 Extra = %+v，want [%s]", itA.Extra, fx.dirA)
	}
	if itA.Extra[0].Ident == (Identity{}) {
		t.Error("1111 项 Extra[0].Ident 应非零")
	}
	mainSize, err := diskUsage(context.Background(), fx.jsonlA)
	if err != nil {
		t.Fatal(err)
	}
	dirSize, err := diskUsage(context.Background(), fx.dirA)
	if err != nil {
		t.Fatal(err)
	}
	if want := mainSize + dirSize; itA.Size != want {
		t.Errorf("1111 项 Size = %d，want %d（主路径 %d + 同名目录 %d）", itA.Size, want, mainSize, dirSize)
	}
	if !itA.ModTime.Equal(fx.dirATime) {
		t.Errorf("1111 项 ModTime = %v，want %v", itA.ModTime, fx.dirATime)
	}
	if itA.Group != "Claude Code" {
		t.Errorf("1111 项 Group = %q，want Claude Code", itA.Group)
	}
	if want := fx.jsonlATime.Format("1月2日 15:04") + " · /Users/x/Project/a"; itA.Title != want {
		t.Errorf("1111 项 Title = %q，want %q", itA.Title, want)
	}
	if itA.Disposal != ToTrash || itA.Default || itA.Target != Whole {
		t.Errorf("1111 项 Disposal/Default/Target = %v/%v/%v", itA.Disposal, itA.Default, itA.Target)
	}
	if itA.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("1111 项 Note = %q", itA.Note)
	}

	itB, ok := byPath[fx.jsonlB]
	if !ok {
		t.Fatalf("缺少 %s；实际 %+v", fx.jsonlB, items)
	}
	if len(itB.Extra) != 0 {
		t.Errorf("6666 项不应有 Extra：%+v", itB.Extra)
	}
	if itB.Group != "Claude Code" {
		t.Errorf("6666 项 Group = %q，want Claude Code", itB.Group)
	}
	jsonlBInfo, err := os.Lstat(fx.jsonlB)
	if err != nil {
		t.Fatal(err)
	}
	if want := jsonlBInfo.ModTime().Local().Format("1月2日 15:04") + " · /Users/x/Project/a"; itB.Title != want {
		t.Errorf("6666 项 Title = %q，want %q，应取同目录 1111 的 cwd", itB.Title, want)
	}

	itC, ok := byPath[fx.jsonlC]
	if !ok {
		t.Fatalf("缺少 %s；实际 %+v", fx.jsonlC, items)
	}
	if len(itC.Extra) != 0 {
		t.Errorf("8888 项不应有 Extra：%+v", itC.Extra)
	}
	if itC.Group != "Claude Code" {
		t.Errorf("8888 项 Group = %q，want Claude Code", itC.Group)
	}
	jsonlCInfo, err := os.Lstat(fx.jsonlC)
	if err != nil {
		t.Fatal(err)
	}
	if want := jsonlCInfo.ModTime().Local().Format("1月2日 15:04") + " · -Users-x-Project-b"; itC.Title != want {
		t.Errorf("8888 项 Title = %q，want %q", itC.Title, want)
	}

	excluded := []string{fx.jsonlActive, fx.memory, fx.notes, fx.notUUID, filepath.Dir(fx.memory)}
	for _, it := range res.Items() {
		for _, p := range excluded {
			if it.Path == p {
				t.Errorf("不应出现在结果里：%s（项 %s）", p, it.ID)
			}
		}
	}
}

func TestClaudeHistoryRunExtra(t *testing.T) {
	runCase := func(t *testing.T) (*claudeHistoryFixture, Item) {
		t.Helper()
		fx := setupClaudeHistory(t)
		fx.f.Env.Finder = false
		res := scanAITools(t, fx.f)
		it, ok := find(res, "ai.history.claude:~/.claude/projects/-Users-x-Project-a/"+claudeSessionA+".jsonl")
		if !ok {
			t.Fatal("未扫到 1111 会话项")
		}
		return fx, it
	}

	t.Run("moves session and companion dir to trash", func(t *testing.T) {
		fx, it := runCase(t)
		rep := Run(context.Background(), fx.f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
			t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
		}
		if exists(fx.jsonlA) || exists(fx.dirA) {
			t.Error("会话文件和同名目录应已移走")
		}
		if !exists(filepath.Join(fx.f.Home, ".Trash", claudeSessionA+".jsonl")) {
			t.Error("废纸篓里应有会话文件")
		}
		if !exists(filepath.Join(fx.f.Home, ".Trash", claudeSessionA)) {
			t.Error("废纸篓里应有同名目录")
		}
		if !exists(fx.memory) || !exists(fx.jsonlB) {
			t.Error("memory/notes.md 和其他会话不应被删")
		}
	})

	t.Run("companion replaced after scan is skipped", func(t *testing.T) {
		fx, it := runCase(t)
		other := filepath.Join(fx.f.Home, "other")
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(fx.dirA, fx.dirA+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(other, fx.dirA); err != nil {
			t.Fatal(err)
		}
		rep := Run(context.Background(), fx.f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped {
			t.Fatalf("Run 结果 = %+v，want StatusSkipped", rep.Outcomes)
		}
		if !exists(fx.jsonlA) {
			t.Error("主 .jsonl 应仍在原处")
		}
	})

	t.Run("companion removed after scan is skipped", func(t *testing.T) {
		fx, it := runCase(t)
		if err := os.RemoveAll(fx.dirA); err != nil {
			t.Fatal(err)
		}
		rep := Run(context.Background(), fx.f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped {
			t.Fatalf("Run 结果 = %+v，want StatusSkipped", rep.Outcomes)
		}
		if !exists(fx.jsonlA) {
			t.Error("主 .jsonl 应仍在原处")
		}
	})
}

func TestRunExtraTrashFailureReason(t *testing.T) {
	fx := setupClaudeHistory(t)
	fx.f.Env.Finder = false
	res := scanAITools(t, fx.f)
	it, ok := find(res, "ai.history.claude:~/.claude/projects/-Users-x-Project-a/"+claudeSessionA+".jsonl")
	if !ok {
		t.Fatal("未扫到 1111 会话项")
	}
	projDir := filepath.Dir(fx.jsonlA)
	if err := os.Chmod(projDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(projDir, 0o755) })

	rep := Run(context.Background(), fx.f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusFailed {
		t.Fatalf("附加路径移到废纸篓失败应 Failed：%+v", rep.Outcomes)
	}
	if got := rep.Outcomes[0].Reason; got != "没有权限" {
		t.Fatalf("附加路径失败原因 = %q，want %q", got, "没有权限")
	}
	if !exists(fx.jsonlA) || !exists(fx.dirA) {
		t.Fatal("附加路径失败时主路径和附加路径都应还在")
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

const (
	codexThreadActive = "019f5470-a5f7-77a2-92ce-4e24b212c559"
	codexThreadLocked = "019f5590-e421-7e52-9b8f-6ac7024aeacc"
	codexThreadArch   = "019f5e25-2a24-7073-8b45-246f0f791e31"
	codexThreadOct    = "019f0000-0000-7000-8000-000000000001"
)

type codexHistoryFixture struct {
	f        *fakeEnv
	active   string
	locked   string
	archived string
	notes    string
	oct      string
	lockPath string
	lockFile *os.File
}

func setupCodexHistory(t *testing.T) *codexHistoryFixture {
	t.Helper()
	f := newFakeEnv(t)
	active := f.file(t, ".codex/sessions/2026/11/18/rollout-2026-11-18T10-42-05-"+codexThreadActive+".jsonl.zst", 1024)
	locked := f.file(t, ".codex/sessions/2026/11/18/rollout-2026-11-18T11-00-00-"+codexThreadLocked+".jsonl", 1024)
	archived := f.file(t, ".codex/archived_sessions/rollout-2026-09-02T09-00-00-"+codexThreadArch+".jsonl.zst", 1024)
	notes := f.file(t, ".codex/archived_sessions/notes.jsonl", 1024)
	oct := f.file(t, ".codex/sessions/2026/10/03/rollout-2026-10-03T08-05-00-"+codexThreadOct+".jsonl.zst", 1024)

	index := strings.Join([]string{
		`{"id":"` + codexThreadActive + `","thread_name":"整理笔记"}`,
		`{"id":"` + codexThreadLocked + `","thread_name":"被锁的会话"}`,
		`{"id":"` + codexThreadArch + `","thread_name":"审查应用优化"}`,
	}, "\n") + "\n"
	idxPath := filepath.Join(f.Home, ".codex", "session_index.jsonl")
	if err := os.WriteFile(idxPath, []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}

	lockPath := f.file(t, ".codex/thread-writer-locks/"+codexThreadLocked+".lock", 0)
	lf, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(lf.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lf.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = unix.Flock(int(lf.Fd()), unix.LOCK_UN)
		_ = lf.Close()
	})

	return &codexHistoryFixture{
		f: f, active: active, locked: locked, archived: archived, notes: notes, oct: oct,
		lockPath: lockPath, lockFile: lf,
	}
}

func TestCodexHistoryScan(t *testing.T) {
	fx := setupCodexHistory(t)
	res := scanAITools(t, fx.f)
	items := itemsByRule(res, "ai.history.codex")
	if len(items) != 3 {
		t.Fatalf("ai.history.codex 应列 3 项，实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	arch, ok := byPath[fx.archived]
	if !ok {
		t.Fatalf("缺少归档项 %s；实际 %+v", fx.archived, items)
	}
	if arch.Title != "审查应用优化" {
		t.Errorf("归档项 Title = %q，want %q", arch.Title, "审查应用优化")
	}
	if arch.Group != "Codex" {
		t.Errorf("归档项 Group = %q，want %q", arch.Group, "Codex")
	}
	if arch.Disposal != ToTrash || arch.Default || arch.Target != Whole {
		t.Errorf("归档项 Disposal/Default/Target = %v/%v/%v", arch.Disposal, arch.Default, arch.Target)
	}

	oct, ok := byPath[fx.oct]
	if !ok {
		t.Fatalf("缺少 10月3日 项 %s；实际 %+v", fx.oct, items)
	}
	if oct.Title != "10月3日 08:05" {
		t.Errorf("10月3日 项 Title = %q，want %q", oct.Title, "10月3日 08:05")
	}
	if oct.Group != "Codex" {
		t.Errorf("10月3日 项 Group = %q，want %q", oct.Group, "Codex")
	}

	for _, it := range res.Items() {
		if it.Path == fx.locked {
			t.Errorf("被锁的会话不应出现：%s", it.Path)
		}
		if it.Path == fx.notes {
			t.Errorf("notes.jsonl 不应出现：%s", it.Path)
		}
	}

	// 解锁后重扫，被锁的会话出现。
	if err := unix.Flock(int(fx.lockFile.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	res = scanAITools(t, fx.f)
	items = itemsByRule(res, "ai.history.codex")
	if len(items) != 4 {
		t.Fatalf("解锁后 ai.history.codex 应列 4 项，实际 %d：%+v", len(items), items)
	}
	var lockedItem *Item
	for i := range items {
		if items[i].Path == fx.locked {
			lockedItem = &items[i]
		}
	}
	if lockedItem == nil {
		t.Fatalf("解锁后应出现被锁的会话 %s；实际 %+v", fx.locked, items)
	}
	if lockedItem.Title != "被锁的会话" {
		t.Errorf("解锁后 Title = %q，want %q", lockedItem.Title, "被锁的会话")
	}
	if lockedItem.Group != "Codex" {
		t.Errorf("解锁后 Group = %q，want %q", lockedItem.Group, "Codex")
	}
}

func TestCodexHistoryRun(t *testing.T) {
	fx := setupCodexHistory(t)
	fx.f.Env.Finder = false
	res := scanAITools(t, fx.f)
	it, ok := find(res, "ai.history.codex:~/.codex/archived_sessions/rollout-2026-09-02T09-00-00-"+codexThreadArch+".jsonl.zst")
	if !ok {
		t.Fatal("未扫到归档会话项")
	}
	if it.Group != "Codex" {
		t.Errorf("归档项 Group = %q，want Codex", it.Group)
	}
	rep := Run(context.Background(), fx.f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(fx.archived) {
		t.Error("归档会话应已移走")
	}
	if !exists(filepath.Join(fx.f.Home, ".Trash", filepath.Base(fx.archived))) {
		t.Error("废纸篓里应有归档会话")
	}
	for _, p := range []string{fx.active, fx.locked, fx.notes, fx.oct} {
		if !exists(p) {
			t.Errorf("其他文件不应被删：%s", p)
		}
	}
}

func gitBin(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("没有 git")
	}
	return p
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitBin(t), append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
	return string(out)
}

func newRepo(t *testing.T, f *fakeEnv, rel string) string {
	t.Helper()
	repo := filepath.Join(f.Home, rel)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "init")
	return repo
}

func newWorktreeEnv(t *testing.T) *fakeEnv {
	t.Helper()
	f := newFakeEnv(t)
	f.tools["git"] = gitBin(t)
	f.runFn = func(name string, args []string) ([]byte, error) {
		return runCommand(context.Background(), name, args...)
	}
	return f
}

func TestWorktreeScanAndRemove(t *testing.T) {
	f := newWorktreeEnv(t)
	projects := filepath.Join(f.Home, "projects")
	repo := newRepo(t, f, "projects/vole")
	fixWt := filepath.Join(repo, ".claude", "worktrees", "fix-login")
	if err := os.MkdirAll(filepath.Join(repo, ".claude", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "worktree", "add", "-b", "fix-login", fixWt)
	notesWt := filepath.Join(repo, ".worktrees", "notes")
	if err := os.MkdirAll(filepath.Join(repo, ".worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "worktree", "add", "-b", "notes", notesWt)
	other := filepath.Join(f.Home, "other")
	runGit(t, repo, "worktree", "add", "-b", "other", other)
	f.Env.ProjectRoots = []string{projects}

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.worktrees")
	if len(items) != 2 {
		t.Fatalf("ai.worktrees 应列 2 项，实际 %d：%+v", len(items), items)
	}
	byTitle := map[string]Item{}
	for _, it := range items {
		byTitle[it.Title] = it
	}
	git := gitBin(t)
	for _, c := range []struct{ title, wt string }{{"fix-login", fixWt}, {"notes", notesWt}} {
		it, ok := byTitle[c.title]
		if !ok {
			t.Fatalf("缺少 %s 项；实际 %+v", c.title, items)
		}
		if it.Group != "vole" {
			t.Errorf("%s 的 Group = %q，want vole", c.title, it.Group)
		}
		if want := []string{git, "-C", repo, "worktree", "remove", c.wt}; !slices.Equal(it.Command, want) {
			t.Errorf("%s 的 Command = %v，want %v", c.title, it.Command, want)
		}
		if it.Default || it.Disposal != Permanent || it.Blocked != "" || it.Block != BlockNone {
			t.Errorf("%s 的 Default/Disposal/Blocked/Block = %v/%v/%q/%v", c.title, it.Default, it.Disposal, it.Blocked, it.Block)
		}
	}
	for _, it := range res.Items() {
		if it.Path == other || it.Path == repo {
			t.Errorf("不应列出 %s（项 %s）", it.Path, it.ID)
		}
	}

	rep := Run(context.Background(), f.Env, items, RunOptions{})
	if len(rep.Outcomes) != 2 {
		t.Fatalf("Run 结果数 = %d，want 2", len(rep.Outcomes))
	}
	for _, o := range rep.Outcomes {
		if o.Status != StatusDone {
			t.Errorf("%s 的 Run 状态 = %s（%s），want %s", o.Item.Path, o.Status, o.Reason, StatusDone)
		}
	}
	if exists(fixWt) || exists(notesWt) {
		t.Error("两个 worktree 目录都应已删除")
	}
	for _, branch := range []string{"fix-login", "notes"} {
		if out := strings.TrimSpace(runGit(t, repo, "branch", "--list", branch)); out == "" {
			t.Errorf("分支 %s 应保留", branch)
		}
	}
}

func TestWorktreeBlocked(t *testing.T) {
	f := newWorktreeEnv(t)
	projects := filepath.Join(f.Home, "projects")
	repo := newRepo(t, f, "projects/vole")
	if err := os.MkdirAll(filepath.Join(repo, ".claude", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(repo, ".claude", "worktrees", "fix-login")
	runGit(t, repo, "worktree", "add", "-b", "fix-login", wt)
	f.Env.ProjectRoots = []string{projects}

	findWT := func(t *testing.T, res *ScanResult) Item {
		t.Helper()
		for _, it := range itemsByRule(res, "ai.worktrees") {
			if it.Path == wt {
				return it
			}
		}
		t.Fatalf("未扫到 worktree %s：%+v", wt, itemsByRule(res, "ai.worktrees"))
		return Item{}
	}

	// dirty：有未跟踪文件
	if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	it := findWT(t, scanAITools(t, f))
	if it.Blocked != "有未提交的改动" || it.Block != BlockOther {
		t.Errorf("dirty 项 Blocked/Block = %q/%v，want 有未提交的改动/BlockOther", it.Blocked, it.Block)
	}
	if err := os.Remove(filepath.Join(wt, "wip.txt")); err != nil {
		t.Fatal(err)
	}

	// locked：<gitdir>/locked 存在
	gitdirs, err := filepath.Glob(filepath.Join(repo, ".git", "worktrees", "*", "gitdir"))
	if err != nil {
		t.Fatal(err)
	}
	lockedPath := ""
	for _, gd := range gitdirs {
		data, err := os.ReadFile(gd)
		if err != nil {
			t.Fatal(err)
		}
		target := strings.TrimSpace(string(data))
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(gd), target)
		}
		if filepath.Dir(filepath.Clean(target)) != wt {
			continue
		}
		lockedPath = filepath.Join(filepath.Dir(gd), "locked")
		if err := os.WriteFile(lockedPath, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if lockedPath == "" {
		t.Fatalf("没有找到 %s 的 gitdir 文件", wt)
	}
	it = findWT(t, scanAITools(t, f))
	if it.Blocked != "被 git 锁定" || it.Block != BlockOther {
		t.Errorf("locked 项 Blocked/Block = %q/%v，want 被 git 锁定/BlockOther", it.Blocked, it.Block)
	}
	if err := os.Remove(lockedPath); err != nil {
		t.Fatal(err)
	}

	// 扫描后变 dirty：Run 跳过
	res := scanAITools(t, f)
	clean := findWT(t, res)
	if clean.Blocked != "" || clean.Block != BlockNone {
		t.Fatalf("干净 worktree 应可选：Blocked=%q Block=%v", clean.Blocked, clean.Block)
	}
	if err := os.WriteFile(filepath.Join(wt, "later.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := Run(context.Background(), f.Env, []Item{clean}, RunOptions{})
	if len(rep.Outcomes) != 1 {
		t.Fatalf("Run 结果数 = %d，want 1", len(rep.Outcomes))
	}
	o := rep.Outcomes[0]
	if o.Status != StatusSkipped || o.Reason != "有未提交的改动" {
		t.Errorf("扫描后变 dirty：Status/Reason = %s/%q，want %s/有未提交的改动", o.Status, o.Reason, StatusSkipped)
	}
	if !exists(wt) {
		t.Error("变 dirty 的 worktree 目录应还在")
	}
}

func TestWorktreeSymlinkSkipped(t *testing.T) {
	f := newWorktreeEnv(t)
	repo := newRepo(t, f, "repo")
	wtsDir := filepath.Join(repo, ".claude", "worktrees")
	if err := os.MkdirAll(wtsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkWT := filepath.Join(wtsDir, "link-wt")
	runGit(t, repo, "worktree", "add", "-b", "link-wt", linkWT)
	realWT := filepath.Join(wtsDir, "real-wt")
	if err := os.Rename(linkWT, realWT); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realWT, linkWT); err != nil {
		t.Fatal(err)
	}
	f.Env.ProjectRoots = []string{f.Home}

	res := scanAITools(t, f)
	for _, it := range itemsByRule(res, "ai.worktrees") {
		if it.Path == linkWT {
			t.Errorf("symlink 的 worktree 不应列出：%s", it.Path)
		}
	}
}

func TestCodexWorktreeDiscovery(t *testing.T) {
	f := newWorktreeEnv(t)
	f.Env.ProjectRoots = nil
	repo := newRepo(t, f, "repo")
	codexRoot := filepath.Join(f.Home, ".codex", "worktrees")
	if err := os.MkdirAll(codexRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(codexRoot, "ctx-menu")
	runGit(t, repo, "worktree", "add", "-b", "ctx-menu", wt)

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.worktrees")
	if len(items) != 1 {
		t.Fatalf("ai.worktrees 应列 1 项，实际 %d：%+v", len(items), items)
	}
	it := items[0]
	if it.Group != "repo" {
		t.Errorf("Group = %q，want repo", it.Group)
	}
	if it.Title != "ctx-menu" {
		t.Errorf("Title = %q，want ctx-menu", it.Title)
	}
	if it.Path != wt {
		t.Errorf("Path = %q，want %q", it.Path, wt)
	}
}

func TestCodexWorktreeRepoOutsideHomeSkipped(t *testing.T) {
	f := newWorktreeEnv(t)
	f.Env.ProjectRoots = nil
	repo := newRepo(t, f, "repo")
	codexRoot := filepath.Join(f.Home, ".codex", "worktrees")
	if err := os.MkdirAll(codexRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(codexRoot, "ctx-menu")
	runGit(t, repo, "worktree", "add", "-b", "ctx-menu", wt)

	// 家目录外的仓库（在测试临时目录树里）：它的 worktree 不应列出。
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outsideRepo := filepath.Join(outside, "repo")
	if err := os.MkdirAll(outsideRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, outsideRepo, "init", "-q")
	runGit(t, outsideRepo, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "init")
	evilWT := filepath.Join(codexRoot, "outside")
	runGit(t, outsideRepo, "worktree", "add", "-b", "outside", evilWT)

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.worktrees")
	if len(items) != 1 || items[0].Path != wt {
		t.Fatalf("只应列出家目录内的 worktree %s，实际 %+v", wt, items)
	}
}

func TestWorktreeGitMissing(t *testing.T) {
	f := newFakeEnv(t)
	res := scanAITools(t, f)
	if items := itemsByRule(res, "ai.worktrees"); len(items) != 0 {
		t.Errorf("没有 git 时不应列出 worktree：%+v", items)
	}
	if len(res.Categories) != 1 {
		t.Fatalf("应返回 1 个类别：%+v", res.Categories)
	}
	if note := res.Categories[0].Note; !strings.Contains(note, "Worktree：没有找到 git，无法检查 Worktree") {
		t.Errorf("类别 Note = %q，应包含 Worktree 找不到 git 的说明", note)
	}
}
