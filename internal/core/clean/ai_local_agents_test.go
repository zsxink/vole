// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// holdFileLock 以独占非阻塞方式锁住 path，返回释放函数。
func holdFileLock(t *testing.T, path string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}
}

func TestPiHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	projectDir := filepath.Join(home, ".pi", "agent", "sessions", "--Users-x-Project-a--")

	main := writeAgentFile(t, filepath.Join(projectDir, "2026-11-11T09-04-51-151Z_01a1c9da-53cf-7478-8e6d-3f216f7e29e6.jsonl"),
		`{"type":"session","version":3,"id":"01a1c9da-53cf-7478-8e6d-3f216f7e29e6","timestamp":"2026-11-11T09:04:51.151Z","cwd":"/Users/x/Project/a"}`+"\n"+strings.Repeat("p", 1024))
	mtime := time.Date(2026, 11, 11, 9, 4, 0, 0, time.Local)
	if err := os.Chtimes(main, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	review := writeAgentFile(t, filepath.Join(projectDir, "2026-10-22T17-59-52-421Z_review-361-1792691992.jsonl"),
		`{"type":"session","version":3,"id":"review-361"}`+"\n"+strings.Repeat("r", 512))
	reviewTime := time.Date(2026, 10, 22, 17, 59, 0, 0, time.Local)
	if err := os.Chtimes(review, reviewTime, reviewTime); err != nil {
		t.Fatal(err)
	}

	notes := writeAgentFile(t, filepath.Join(projectDir, "notes.jsonl"), "notes")
	readme := writeAgentFile(t, filepath.Join(projectDir, "README.md"), "readme")
	link := filepath.Join(projectDir, "2026-11-12T09-04-51-151Z_aaaaaaaa-2222-3333-4444-555555555555.jsonl")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	linkProject := filepath.Join(home, ".pi", "agent", "sessions", "--link--")
	if err := os.Symlink(projectDir, linkProject); err != nil {
		t.Fatal(err)
	}
	stray := writeAgentFile(t, filepath.Join(home, ".pi", "agent", "sessions", "stray.jsonl"), "stray")

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.pi")
	if len(items) != 2 {
		t.Fatalf("ai.history.pi 应列 2 项，实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	it, ok := byPath[main]
	if !ok {
		t.Fatalf("缺少主文件项 %s；实际 %+v", main, items)
	}
	if it.Group != "Pi" {
		t.Errorf("Group = %q，want Pi", it.Group)
	}
	if want := mtime.Format("1月2日 15:04") + " · /Users/x/Project/a"; it.Title != want {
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
	if len(it.Extra) != 0 {
		t.Errorf("Pi 项不应有 Extra：%+v", it.Extra)
	}
	wantSize, err := diskUsage(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}

	reviewItem, ok := byPath[review]
	if !ok {
		t.Fatalf("缺少 review 项 %s；实际 %+v", review, items)
	}
	if want := reviewTime.Format("1月2日 15:04"); reviewItem.Title != want {
		t.Errorf("review Title = %q，want %q", reviewItem.Title, want)
	}

	excluded := map[string]bool{notes: true, readme: true, link: true, linkProject: true, stray: true}
	for _, it := range res.Items() {
		if excluded[it.Path] {
			t.Errorf("干扰文件不应出现在结果里：%s（项 %s）", it.Path, it.ID)
		}
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(main) {
		t.Error("主会话文件应已移走")
	}
	if !exists(filepath.Join(home, ".Trash", filepath.Base(main))) {
		t.Error("废纸篓里应有主会话文件")
	}
	for _, p := range []string{notes, readme, link, review, stray} {
		if !exists(p) {
			t.Errorf("干扰文件应还在：%s", p)
		}
	}
}

func TestOmpHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	projectDir := filepath.Join(home, ".omp", "agent", "sessions", "-Project-a")

	const (
		name1 = "2026-12-01T16-40-53-487Z_01a2327b-07ef-771f-b3aa-c618b4eed8b8.jsonl"
		name2 = "2026-12-02T10-00-00-000Z_01a2327b-0000-7000-8000-000000000002.jsonl"
		name3 = "2026-12-03T10-00-00-000Z_01a2327b-0000-7000-8000-000000000003.jsonl"
		name4 = "2026-12-04T10-00-00-000Z_01a2327b-0000-7000-8000-000000000004.jsonl"
	)
	main1 := writeAgentFile(t, filepath.Join(projectDir, name1),
		`{"type":"title","v":1,"title":"重构清理规则","updatedAt":"2026-12-01T16:40:53.487Z","pad":""}`+"\n"+
			`{"type":"session","version":3,"id":"01a2327b-07ef-771f-b3aa-c618b4eed8b8","timestamp":"2026-12-01T16:40:53.487Z","cwd":"/Users/x/Project/a"}`+"\n"+
			strings.Repeat("o", 1024))
	mtime1 := time.Date(2026, 12, 1, 16, 40, 0, 0, time.Local)
	if err := os.Chtimes(main1, mtime1, mtime1); err != nil {
		t.Fatal(err)
	}
	// 同名配套目录：内容随主文件一起移走。
	companion := filepath.Join(projectDir, strings.TrimSuffix(name1, ".jsonl"))
	writeAgentFile(t, filepath.Join(companion, "local", "log.txt"), strings.Repeat("l", 512))
	writeAgentFile(t, filepath.Join(companion, "changes.jsonl"), strings.Repeat("c", 128))

	// 标题为空：回退到时间 · cwd。
	main2 := writeAgentFile(t, filepath.Join(projectDir, name2),
		`{"type":"title","v":1,"title":"","updatedAt":"2026-12-02T10:00:00.000Z"}`+"\n"+
			`{"type":"session","version":3,"id":"01a2327b-0000-7000-8000-000000000002","timestamp":"2026-12-02T10:00:00.000Z","cwd":"/Users/x/Project/b"}`+"\n"+
			strings.Repeat("o", 256))
	mtime2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	if err := os.Chtimes(main2, mtime2, mtime2); err != nil {
		t.Fatal(err)
	}
	// 指向真实目录的 symlink 配套目录不能进 Extra。
	linkCompanion := filepath.Join(projectDir, strings.TrimSuffix(name2, ".jsonl"))
	if err := os.Symlink(companion, linkCompanion); err != nil {
		t.Fatal(err)
	}

	// 没有 cwd：标题只用时间。
	main3 := writeAgentFile(t, filepath.Join(projectDir, name3),
		`{"type":"title","v":1,"title":"","updatedAt":"2026-12-03T10:00:00.000Z"}`+"\n"+strings.Repeat("o", 128))
	mtime3 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.Local)
	if err := os.Chtimes(main3, mtime3, mtime3); err != nil {
		t.Fatal(err)
	}

	// 锁被持有的会话应跳过。
	main4 := writeAgentFile(t, filepath.Join(projectDir, name4),
		`{"type":"title","v":1,"title":"","updatedAt":"2026-12-04T10:00:00.000Z"}`+"\n"+strings.Repeat("o", 64))
	release := holdFileLock(t, filepath.Join(projectDir, "."+name4+".lock.os"))

	notes := writeAgentFile(t, filepath.Join(projectDir, "notes.jsonl"), "notes")
	link := filepath.Join(projectDir, "2026-12-05T10-00-00-000Z_aaaaaaaa-2222-3333-4444-555555555555.jsonl")
	if err := os.Symlink(main1, link); err != nil {
		t.Fatal(err)
	}

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.omp")
	if len(items) != 3 {
		t.Fatalf("ai.history.omp 应列 3 项（锁住的跳过），实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	it, ok := byPath[main1]
	if !ok {
		t.Fatalf("缺少主文件项 %s；实际 %+v", main1, items)
	}
	if it.Group != "OMP" {
		t.Errorf("Group = %q，want OMP", it.Group)
	}
	if it.Title != "重构清理规则" {
		t.Errorf("Title = %q，want 重构清理规则", it.Title)
	}
	if it.Disposal != ToTrash || it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}
	if !it.ModTime.Equal(mtime1) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, mtime1)
	}
	if len(it.Extra) != 1 || it.Extra[0].Path != companion {
		t.Fatalf("Extra = %+v，want [%s]", it.Extra, companion)
	}
	wantSize, err := diskUsage(context.Background(), main1)
	if err != nil {
		t.Fatal(err)
	}
	n, err := diskUsage(context.Background(), companion)
	if err != nil {
		t.Fatal(err)
	}
	wantSize += n
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}

	it2, ok := byPath[main2]
	if !ok {
		t.Fatalf("缺少第二项 %s；实际 %+v", main2, items)
	}
	if want := mtime2.Format("1月2日 15:04") + " · /Users/x/Project/b"; it2.Title != want {
		t.Errorf("第二项 Title = %q，want %q", it2.Title, want)
	}
	if len(it2.Extra) != 0 {
		t.Errorf("symlink 配套目录不应进 Extra：%+v", it2.Extra)
	}

	it3, ok := byPath[main3]
	if !ok {
		t.Fatalf("缺少第三项 %s；实际 %+v", main3, items)
	}
	if want := mtime3.Format("1月2日 15:04"); it3.Title != want {
		t.Errorf("第三项 Title = %q，want %q", it3.Title, want)
	}

	excluded := map[string]bool{
		notes: true, link: true, linkCompanion: true,
		filepath.Join(companion, "changes.jsonl"): true,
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

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(main1) || exists(companion) {
		t.Error("主文件与配套目录应已移走")
	}
	trash := filepath.Join(home, ".Trash")
	for _, name := range []string{name1, strings.TrimSuffix(name1, ".jsonl")} {
		if !exists(filepath.Join(trash, name)) {
			t.Errorf("废纸篓里应有 %s", name)
		}
	}
	for _, p := range []string{notes, link, linkCompanion, main2, main3, main4} {
		if !exists(p) {
			t.Errorf("干扰文件应还在：%s", p)
		}
	}

	release()
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.omp")
	if len(items) != 3 {
		t.Fatalf("释放锁后应列 3 项（主项已移走），实际 %d：%+v", len(items), items)
	}
	found4 := false
	for _, it := range items {
		if it.Path == main4 {
			found4 = true
		}
	}
	if !found4 {
		t.Fatalf("释放锁后应列出 %s：%+v", main4, items)
	}
}

func TestDshHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	projectDir := filepath.Join(home, ".dsh", "sessions", "--Users-x-Project-a--")

	dir1 := filepath.Join(projectDir, "session-11111111-2222-3333-4444-555555555555")
	v4 := writeAgentFile(t, filepath.Join(dir1, "session.v4.jsonl.zstd"), strings.Repeat("z", 1024))
	writeAgentFile(t, filepath.Join(dir1, "notes.txt"), strings.Repeat("n", 128))
	writeAgentFile(t, filepath.Join(dir1, "session.lock"), "")
	mtime1 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(v4, mtime1, mtime1); err != nil {
		t.Fatal(err)
	}
	dirTime := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	if err := os.Chtimes(dir1, dirTime, dirTime); err != nil {
		t.Fatal(err)
	}

	// 旧格式 session.jsonl.zstd，没有 session.lock 也算空闲会话。
	dir2 := filepath.Join(projectDir, "22222222-2222-3333-4444-555555555555")
	legacy := writeAgentFile(t, filepath.Join(dir2, "session.jsonl.zstd"), strings.Repeat("z", 512))
	mtime2 := time.Date(2026, 10, 10, 8, 0, 0, 0, time.Local)
	if err := os.Chtimes(legacy, mtime2, mtime2); err != nil {
		t.Fatal(err)
	}

	// 迁移中两个转录文件都在：取最新的 mtime。
	dir3 := filepath.Join(projectDir, "33333333-2222-3333-4444-555555555555")
	oldV := writeAgentFile(t, filepath.Join(dir3, "session.jsonl.zstd"), strings.Repeat("z", 128))
	oldTime := time.Date(2026, 9, 1, 9, 0, 0, 0, time.Local)
	if err := os.Chtimes(oldV, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	newV := writeAgentFile(t, filepath.Join(dir3, "session.v4.jsonl.zstd"), strings.Repeat("z", 256))
	mtime3 := time.Date(2026, 9, 15, 14, 30, 0, 0, time.Local)
	if err := os.Chtimes(newV, mtime3, mtime3); err != nil {
		t.Fatal(err)
	}

	// 锁被持有的会话应跳过。
	dir4 := filepath.Join(projectDir, "44444444-2222-3333-4444-555555555555")
	writeAgentFile(t, filepath.Join(dir4, "session.v4.jsonl.zstd"), strings.Repeat("z", 64))
	release := holdFileLock(t, filepath.Join(dir4, "session.lock"))

	// 干扰项：没有转录文件、转录是 symlink、普通文件、symlink 目录。
	lockOnly := filepath.Join(projectDir, "55555555-2222-3333-4444-555555555555")
	writeAgentFile(t, filepath.Join(lockOnly, "session.lock"), "")
	symlinkTranscript := filepath.Join(projectDir, "66666666-2222-3333-4444-555555555555")
	if err := os.MkdirAll(symlinkTranscript, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(v4, filepath.Join(symlinkTranscript, "session.v4.jsonl.zstd")); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(projectDir, "77777777-2222-3333-4444-555555555555")
	if err := os.Symlink(dir1, linkDir); err != nil {
		t.Fatal(err)
	}
	stray := writeAgentFile(t, filepath.Join(projectDir, "stray.jsonl"), "stray")

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.dsh")
	if len(items) != 3 {
		t.Fatalf("ai.history.dsh 应列 3 项（锁住的跳过），实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}

	it, ok := byPath[dir1]
	if !ok {
		t.Fatalf("缺少会话目录 %s；实际 %+v", dir1, items)
	}
	if it.Group != "DeepSeek Harness" {
		t.Errorf("Group = %q，want DeepSeek Harness", it.Group)
	}
	if want := mtime1.Format("1月2日 15:04"); it.Title != want {
		t.Errorf("Title = %q，want %q", it.Title, want)
	}
	if !it.ModTime.Equal(mtime1) {
		t.Errorf("ModTime = %v，want transcript mtime %v", it.ModTime, mtime1)
	}
	if it.Disposal != ToTrash || it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}
	if len(it.Extra) != 0 {
		t.Errorf("DSH 项不应有 Extra：%+v", it.Extra)
	}
	wantSize, err := diskUsage(context.Background(), dir1)
	if err != nil {
		t.Fatal(err)
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}

	it2, ok := byPath[dir2]
	if !ok {
		t.Fatalf("缺少旧格式会话目录 %s；实际 %+v", dir2, items)
	}
	if want := mtime2.Format("1月2日 15:04"); it2.Title != want {
		t.Errorf("dir2 Title = %q，want %q", it2.Title, want)
	}
	if !it2.ModTime.Equal(mtime2) {
		t.Errorf("dir2 ModTime = %v，want %v", it2.ModTime, mtime2)
	}

	it3, ok := byPath[dir3]
	if !ok {
		t.Fatalf("缺少迁移中会话目录 %s；实际 %+v", dir3, items)
	}
	if want := mtime3.Format("1月2日 15:04"); it3.Title != want {
		t.Errorf("dir3 Title = %q，want %q", it3.Title, want)
	}
	if !it3.ModTime.Equal(mtime3) {
		t.Errorf("dir3 ModTime = %v，want %v", it3.ModTime, mtime3)
	}

	excluded := map[string]bool{
		lockOnly: true, symlinkTranscript: true, linkDir: true, stray: true, dir4: true,
	}
	for _, it := range res.Items() {
		if excluded[it.Path] {
			t.Errorf("干扰目录不应出现在结果里：%s（项 %s）", it.Path, it.ID)
		}
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(dir1) {
		t.Error("会话目录应已移走")
	}
	if !exists(filepath.Join(home, ".Trash", filepath.Base(dir1))) {
		t.Error("废纸篓里应有会话目录")
	}
	for _, p := range []string{dir2, dir3, dir4, lockOnly, symlinkTranscript, linkDir, stray} {
		if !exists(p) {
			t.Errorf("干扰目录应还在：%s", p)
		}
	}

	release()
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.dsh")
	if len(items) != 3 {
		t.Fatalf("释放锁后应列 3 项（主项已移走），实际 %d：%+v", len(items), items)
	}
	found4 := false
	for _, it := range items {
		if it.Path == dir4 {
			found4 = true
		}
	}
	if !found4 {
		t.Fatalf("释放锁后应列出 %s：%+v", dir4, items)
	}
}
