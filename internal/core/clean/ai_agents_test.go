// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeAgentFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGeminiHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	proj1 := filepath.Join(home, ".gemini", "tmp", "proj-1")
	chats := filepath.Join(proj1, "chats")

	main := writeAgentFile(t, filepath.Join(chats, "session-2026-11-01T10-00-abcd.jsonl"),
		`{"sessionId":"sess-abc_123","projectHash":"x"}`+"\n"+strings.Repeat("x", 1024))
	mtime := time.Date(2026, 11, 1, 10, 0, 0, 0, time.Local)
	if err := os.Chtimes(main, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	earlier := time.Date(2026, 10, 31, 9, 0, 0, 0, time.Local)
	logFile := writeAgentFile(t, filepath.Join(proj1, "logs", "session-sess-abc_123.jsonl"), strings.Repeat("l", 512))
	toolOutDir := filepath.Join(proj1, "tool-outputs", "session-sess-abc_123")
	writeAgentFile(t, filepath.Join(toolOutDir, "out.bin"), strings.Repeat("o", 700))
	chatDir := filepath.Join(chats, "sess-abc_123")
	writeAgentFile(t, filepath.Join(chatDir, "agent.jsonl"), strings.Repeat("a", 300))
	for _, p := range []string{logFile, toolOutDir, chatDir} {
		if err := os.Chtimes(p, earlier, earlier); err != nil {
			t.Fatal(err)
		}
	}

	notes := writeAgentFile(t, filepath.Join(chats, "notes.txt"), "notes")
	foo := writeAgentFile(t, filepath.Join(chats, "session-foo.txt"), "foo")
	link := filepath.Join(chats, "session-link.jsonl")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	proj2 := writeAgentFile(t, filepath.Join(home, ".gemini", "tmp", "proj-2"), "not a dir")
	legacy := writeAgentFile(t, filepath.Join(home, ".gemini", "tmp", "proj-3", "chats", "session-legacy.json"),
		`{"sessionId":"chats","projectHash":"x"}`)
	if err := os.Chtimes(legacy, earlier, earlier); err != nil {
		t.Fatal(err)
	}

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.gemini")
	if len(items) != 2 {
		t.Fatalf("ai.history.gemini 应列 2 项，实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	it, ok := byPath[main]
	if !ok {
		t.Fatalf("缺少主文件项 %s；实际 %+v", main, items)
	}
	if it.Group != "Gemini CLI" {
		t.Errorf("Group = %q，want Gemini CLI", it.Group)
	}
	if want := mtime.Format("1月2日 15:04"); it.Title != want {
		t.Errorf("Title = %q，want %q", it.Title, want)
	}
	if it.Disposal != ToTrash {
		t.Errorf("Disposal = %v，want ToTrash", it.Disposal)
	}
	if it.Default {
		t.Error("Confirm 项 Default 应为 false")
	}
	if it.Target != Whole {
		t.Errorf("Target = %v，want Whole", it.Target)
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}
	if !it.ModTime.Equal(mtime) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, mtime)
	}
	if len(it.Extra) != 3 {
		t.Fatalf("Extra 应恰好 3 个路径，实际 %d：%+v", len(it.Extra), it.Extra)
	}
	wantExtra := map[string]bool{logFile: true, toolOutDir: true, chatDir: true}
	for _, ex := range it.Extra {
		if !wantExtra[ex.Path] {
			t.Errorf("Extra 含意外路径 %q", ex.Path)
		}
		delete(wantExtra, ex.Path)
	}
	for p := range wantExtra {
		t.Errorf("Extra 缺少 %s", p)
	}
	wantSize, err := diskUsage(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{logFile, toolOutDir, chatDir} {
		n, err := diskUsage(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		wantSize += n
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}

	legacyItem, ok := byPath[legacy]
	if !ok {
		t.Fatalf("缺少 legacy 项 %s；实际 %+v", legacy, items)
	}
	if len(legacyItem.Extra) != 0 {
		t.Errorf("保留名 sessionId 的 legacy 项不应有 Extra：%+v", legacyItem.Extra)
	}

	excluded := map[string]bool{notes: true, foo: true, link: true, proj2: true}
	for _, it := range res.Items() {
		if excluded[it.Path] {
			t.Errorf("干扰文件不应出现在结果里：%s（项 %s）", it.Path, it.ID)
		}
		for _, ex := range it.Extra {
			if excluded[ex.Path] {
				t.Errorf("干扰文件不应出现在 Extra 里：%s（项 %s）", ex.Path, it.ID)
			}
		}
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	for _, p := range []string{main, logFile, toolOutDir, chatDir} {
		if exists(p) {
			t.Errorf("%s 应已移走", p)
		}
	}
	trash := filepath.Join(home, ".Trash")
	for _, name := range []string{
		"session-2026-11-01T10-00-abcd.jsonl",
		"session-sess-abc_123.jsonl",
		"session-sess-abc_123",
		"sess-abc_123",
	} {
		if !exists(filepath.Join(trash, name)) {
			t.Errorf("废纸篓里应有 %s", name)
		}
	}
	for _, p := range []string{notes, foo, link, proj2, legacy} {
		if !exists(p) {
			t.Errorf("干扰文件应还在：%s", p)
		}
	}
}

func TestQwenHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	stem := "11111111-2222-3333-4444-555555555555"
	projChats := filepath.Join(home, ".qwen", "projects", "-Users-x-Project-a", "chats")
	main := writeAgentFile(t, filepath.Join(projChats, stem+".jsonl"),
		`{"type":"user"}`+"\n"+strings.Repeat("q", 1024))
	mtime := time.Date(2026, 11, 1, 10, 0, 0, 0, time.Local)
	if err := os.Chtimes(main, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	earlier := time.Date(2026, 10, 31, 9, 0, 0, 0, time.Local)
	sidecarSuffixes := []string{
		".title.json", ".recency.json", ".prompt-time.json", ".artifacts.json",
		".attribution.json", ".branch.json", ".goal.json",
	}
	sidecarContents := map[string]string{
		".title.json":       `{"version":1,"displayName":"重构清理规则","source":"manual","updatedAt":"2026-11-01T10:00:00.000Z"}`,
		".recency.json":     `{}`,
		".prompt-time.json": `{}`,
		".artifacts.json":   `{}`,
		".attribution.json": `{}`,
		".branch.json":      `{}`,
		".goal.json":        `{}`,
	}
	var sidecars []string
	for _, suf := range sidecarSuffixes {
		p := writeAgentFile(t, filepath.Join(projChats, stem+suf), sidecarContents[suf])
		if err := os.Chtimes(p, earlier, earlier); err != nil {
			t.Fatal(err)
		}
		sidecars = append(sidecars, p)
	}

	legacyStem := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	legacyChats := filepath.Join(home, ".qwen", "tmp", "projhash", "chats")
	legacy := writeAgentFile(t, filepath.Join(legacyChats, legacyStem+".jsonl"),
		`{"type":"user"}`+"\n"+strings.Repeat("l", 512))
	legacyMtime := time.Date(2026, 10, 15, 8, 30, 0, 0, time.Local)
	if err := os.Chtimes(legacy, legacyMtime, legacyMtime); err != nil {
		t.Fatal(err)
	}

	sessionsJSON := writeAgentFile(t, filepath.Join(projChats, "sessions.json"), `{}`)
	notesJSONL := writeAgentFile(t, filepath.Join(projChats, "notes.jsonl"), "notes")
	abcJSONL := writeAgentFile(t, filepath.Join(projChats, "abc.jsonl"), "abc")
	// 指向主会话标题文件的 symlink sidecar（另一会话 stem）：不能跟随，也不能进 Extra。
	legacyTitleLink := filepath.Join(legacyChats, legacyStem+".title.json")
	if err := os.Symlink(filepath.Join(projChats, stem+".title.json"), legacyTitleLink); err != nil {
		t.Fatal(err)
	}
	// 指向主会话文件的 symlink .title.json。
	dummyLink := filepath.Join(projChats, "99999999-2222-3333-4444-555555555555.title.json")
	if err := os.Symlink(main, dummyLink); err != nil {
		t.Fatal(err)
	}

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.qwen")
	if len(items) != 2 {
		t.Fatalf("ai.history.qwen 应列 2 项，实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	it, ok := byPath[main]
	if !ok {
		t.Fatalf("缺少主会话项 %s；实际 %+v", main, items)
	}
	if it.Group != "Qwen Code" {
		t.Errorf("Group = %q，want Qwen Code", it.Group)
	}
	if it.Title != "重构清理规则" {
		t.Errorf("Title = %q，want 重构清理规则", it.Title)
	}
	if len(it.Extra) != len(sidecars) {
		t.Fatalf("Extra 应有 %d 个 sidecar，实际 %d：%+v", len(sidecars), len(it.Extra), it.Extra)
	}
	wantExtra := map[string]bool{}
	for _, p := range sidecars {
		wantExtra[p] = true
	}
	for _, ex := range it.Extra {
		if !wantExtra[ex.Path] {
			t.Errorf("Extra 含意外路径 %q", ex.Path)
		}
		delete(wantExtra, ex.Path)
	}
	for p := range wantExtra {
		t.Errorf("Extra 缺少 %s", p)
	}
	wantSize, err := diskUsage(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range sidecars {
		n, err := diskUsage(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		wantSize += n
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}
	if it.Disposal != ToTrash || it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}

	legacyItem, ok := byPath[legacy]
	if !ok {
		t.Fatalf("缺少 legacy 项 %s；实际 %+v", legacy, items)
	}
	if want := legacyMtime.Format("1月2日 15:04"); legacyItem.Title != want {
		t.Errorf("legacy Title = %q，want %q", legacyItem.Title, want)
	}
	if len(legacyItem.Extra) != 0 {
		t.Errorf("legacy 项不应有 Extra（symlink sidecar 不能跟随）：%+v", legacyItem.Extra)
	}

	excluded := map[string]bool{
		sessionsJSON: true, notesJSONL: true, abcJSONL: true,
		legacyTitleLink: true, dummyLink: true,
	}
	for _, it := range res.Items() {
		if excluded[it.Path] {
			t.Errorf("干扰文件不应出现在结果里：%s（项 %s）", it.Path, it.ID)
		}
		for _, ex := range it.Extra {
			if excluded[ex.Path] {
				t.Errorf("干扰文件不应出现在 Extra 里：%s（项 %s）", ex.Path, it.ID)
			}
		}
	}

	// version != 1 的标题文件无效，标题回退到 mtime。
	v2Stem := "33333333-2222-3333-4444-555555555555"
	v2 := writeAgentFile(t, filepath.Join(projChats, v2Stem+".jsonl"),
		`{"type":"user"}`+"\n"+strings.Repeat("v", 256))
	v2Mtime := time.Date(2026, 11, 2, 11, 15, 0, 0, time.Local)
	if err := os.Chtimes(v2, v2Mtime, v2Mtime); err != nil {
		t.Fatal(err)
	}
	v2Title := writeAgentFile(t, filepath.Join(projChats, v2Stem+".title.json"), `{"version":2,"displayName":"x"}`)
	if err := os.Chtimes(v2Title, earlier, earlier); err != nil {
		t.Fatal(err)
	}
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.qwen")
	if len(items) != 3 {
		t.Fatalf("加入 version 2 会话后 ai.history.qwen 应列 3 项，实际 %d：%+v", len(items), items)
	}
	var v2Item *Item
	for i := range items {
		if items[i].Path == v2 {
			v2Item = &items[i]
		}
	}
	if v2Item == nil {
		t.Fatalf("缺少 version 2 会话项 %s；实际 %+v", v2, items)
	}
	if want := v2Mtime.Format("1月2日 15:04"); v2Item.Title != want {
		t.Errorf("version 2 会话 Title = %q，want %q", v2Item.Title, want)
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	for _, p := range append([]string{main}, sidecars...) {
		if exists(p) {
			t.Errorf("%s 应已移走", p)
		}
	}
	trash := filepath.Join(home, ".Trash")
	if !exists(filepath.Join(trash, stem+".jsonl")) {
		t.Errorf("废纸篓里应有主会话 %s.jsonl", stem)
	}
	for _, suf := range sidecarSuffixes {
		if !exists(filepath.Join(trash, stem+suf)) {
			t.Errorf("废纸篓里应有 sidecar %s%s", stem, suf)
		}
	}
	for _, p := range []string{sessionsJSON, notesJSONL, abcJSONL, legacy, legacyTitleLink, dummyLink, v2, v2Title} {
		if !exists(p) {
			t.Errorf("干扰文件应还在：%s", p)
		}
	}
}

func TestCopilotHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	stateDir := filepath.Join(home, ".copilot", "session-state")
	sessionDir := filepath.Join(stateDir, "11111111-2222-3333-4444-555555555555")
	events := writeAgentFile(t, filepath.Join(sessionDir, "events.jsonl"), strings.Repeat("e", 2048))
	writeAgentFile(t, filepath.Join(sessionDir, "workspace.yaml"), "cwd: /tmp\n")
	writeAgentFile(t, filepath.Join(sessionDir, "plan.md"), strings.Repeat("p", 256))
	mtime := time.Date(2026, 11, 2, 9, 30, 0, 0, time.Local)
	if err := os.Chtimes(events, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	dirTime := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	if err := os.Chtimes(sessionDir, dirTime, dirTime); err != nil {
		t.Fatal(err)
	}

	otherDir := filepath.Join(stateDir, "22222222-2222-3333-4444-555555555555")
	otherWorkspace := writeAgentFile(t, filepath.Join(otherDir, "workspace.yaml"), "cwd: /tmp\n")
	notes := writeAgentFile(t, filepath.Join(stateDir, "notes.txt"), "notes")
	linkDir := filepath.Join(stateDir, "33333333-2222-3333-4444-555555555555")
	if err := os.Symlink(sessionDir, linkDir); err != nil {
		t.Fatal(err)
	}

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.copilot")
	if len(items) != 1 {
		t.Fatalf("ai.history.copilot 应列 1 项，实际 %d：%+v", len(items), items)
	}
	it := items[0]
	if it.Path != sessionDir {
		t.Errorf("Path = %q，want %q", it.Path, sessionDir)
	}
	if it.Group != "GitHub Copilot" {
		t.Errorf("Group = %q，want GitHub Copilot", it.Group)
	}
	if want := mtime.Format("1月2日 15:04"); it.Title != want {
		t.Errorf("Title = %q，want %q", it.Title, want)
	}
	if !it.ModTime.Equal(mtime) {
		t.Errorf("ModTime = %v，want events.jsonl mtime %v", it.ModTime, mtime)
	}
	if it.Target != Whole {
		t.Errorf("Target = %v，want Whole", it.Target)
	}
	if it.Disposal != ToTrash {
		t.Errorf("Disposal = %v，want ToTrash", it.Disposal)
	}
	if it.Default {
		t.Error("Confirm 项 Default 应为 false")
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}
	wantSize, err := diskUsage(context.Background(), sessionDir)
	if err != nil {
		t.Fatal(err)
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}
	for _, it := range res.Items() {
		for _, p := range []string{otherDir, otherWorkspace, notes, linkDir} {
			if it.Path == p {
				t.Errorf("干扰项不应出现在结果里：%s（项 %s）", p, it.ID)
			}
		}
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(sessionDir) {
		t.Error("会话目录应已移走")
	}
	if !exists(filepath.Join(home, ".Trash", filepath.Base(sessionDir))) {
		t.Error("废纸篓里应有会话目录")
	}
	for _, p := range []string{otherWorkspace, notes, linkDir} {
		if !exists(p) {
			t.Errorf("干扰文件应还在：%s", p)
		}
	}
}
