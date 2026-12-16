// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKiroHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	hash := "0fb62086dd05eed3"
	workspace := filepath.Join(home, ".kiro", "sessions", hash)
	id := "sess_8fc1bd7e-a946-4157-8bee-a870b5df2dfb"
	dir := filepath.Join(workspace, id)
	meta := writeAgentFile(t, filepath.Join(dir, "session.json"),
		`{"schemaVersion":"1.0.0","id":"`+id+`","title":"项目路径：/Users/x/Project/a","createdAt":"2026-12-06T06:51:58.671Z","lastModifiedAt":"2026-12-06T07:46:43.533Z"}`)
	writeAgentFile(t, filepath.Join(dir, "messages.jsonl"), strings.Repeat("m", 1024)+"\n")
	writeAgentFile(t, filepath.Join(dir, "snapshots", "s1.bin"), strings.Repeat("s", 256))
	mtime := time.Date(2026, 12, 6, 7, 46, 43, 0, time.Local)
	if err := os.Chtimes(meta, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	otherID := "sess_11111111-2222-3333-4444-555555555555"
	otherDir := filepath.Join(workspace, otherID)
	writeAgentFile(t, filepath.Join(otherDir, "session.json"),
		`{"id":"`+otherID+`","title":"另一个会话","createdAt":"2026-12-05T01:00:00.000Z","lastModifiedAt":"2026-12-05T02:00:00.000Z"}`)
	writeAgentFile(t, filepath.Join(otherDir, "messages.jsonl"), "x\n")

	// 编号对不上、缺 session.json、symlink 都不能列。
	badID := "sess_22222222-2222-3333-4444-555555555555"
	writeAgentFile(t, filepath.Join(workspace, badID, "session.json"), `{"id":"sess_other","title":"x"}`)
	noMeta := filepath.Join(workspace, "sess_33333333-2222-3333-4444-555555555555")
	writeAgentFile(t, filepath.Join(noMeta, "messages.jsonl"), "x\n")
	link := filepath.Join(workspace, "sess_44444444-2222-3333-4444-555555555555")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	// 锁被持有的 workspace 跳过。
	lockedHash := "aaaaaaaaaaaaaaaa"
	lockedDir := filepath.Join(home, ".kiro", "sessions", lockedHash, "sess_55555555-2222-3333-4444-555555555555")
	writeAgentFile(t, filepath.Join(lockedDir, "session.json"), `{"id":"sess_55555555-2222-3333-4444-555555555555","title":"锁住的"}`)
	release := holdFileLock(t, filepath.Join(home, ".kiro", "sessions", lockedHash, ".index", ".lock"))

	indexPath := filepath.Join(home, ".kiro", "session-index", hash+".jsonl")
	indexLines := []string{
		fmt.Sprintf(`{"op":"add","sessionPath":"%s/%s","at":1}`, hash, id),
		`not json`,
		fmt.Sprintf(`{"op":"add","sessionPath":"%s/%s","at":2}`, hash, otherID),
		fmt.Sprintf(`{"op":"add","sessionPath":"%s/%s","at":3}`, hash, id),
	}
	writeAgentFile(t, indexPath, strings.Join(indexLines, "\n")+"\n")

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.kiro")
	if len(items) != 2 {
		t.Fatalf("ai.history.kiro 应列 2 项（锁住的 workspace 跳过），实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}
	it, ok := byPath[dir]
	if !ok {
		t.Fatalf("缺少会话项 %s；实际 %+v", dir, items)
	}
	if it.Group != "Kiro" {
		t.Errorf("Group = %q，want Kiro", it.Group)
	}
	if it.Title != "项目路径：/Users/x/Project/a" {
		t.Errorf("Title = %q", it.Title)
	}
	if want := time.Date(2026, 12, 6, 7, 46, 43, 533_000_000, time.UTC); !it.ModTime.Equal(want) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, want)
	}
	if it.Disposal != ToTrash || it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}
	wantSize, err := diskUsage(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}

	for _, it := range res.Items() {
		for _, p := range []string{badID, noMeta, link, lockedDir} {
			if it.Path == filepath.Join(workspace, p) || it.Path == p {
				t.Errorf("干扰项不应出现在结果里：%s（项 %s）", p, it.ID)
			}
		}
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(dir) {
		t.Error("会话目录应已移走")
	}
	if !exists(filepath.Join(home, ".Trash", id)) {
		t.Error("废纸篓里应有会话目录")
	}
	if !exists(otherDir) {
		t.Error("其他会话应还在")
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	wantIndex := fmt.Sprintf("not json\n{\"op\":\"add\",\"sessionPath\":\"%s/%s\",\"at\":2}\n", hash, otherID)
	if string(got) != wantIndex {
		t.Errorf("index 内容 = %q，want %q", string(got), wantIndex)
	}

	release()
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.kiro")
	if len(items) != 2 { // dir 已移走，otherDir + 解锁后的 lockedDir
		t.Fatalf("释放锁后应列 2 项，实际 %d：%+v", len(items), items)
	}
}

const qoderTestSchemaSQL = `
PRAGMA journal_mode=WAL;
CREATE TABLE chat_sessions (
  session_id TEXT PRIMARY KEY,
  owner_session_id TEXT,
  session_kind TEXT NOT NULL DEFAULT 'standard',
  title TEXT NOT NULL,
  cwd TEXT NOT NULL,
  extra_json TEXT NOT NULL DEFAULT '{}',
  execution_target_json TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE TABLE chat_session_messages (
  session_id TEXT NOT NULL,
  message_id TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  PRIMARY KEY (session_id, message_id),
  FOREIGN KEY (session_id) REFERENCES chat_sessions(session_id) ON DELETE CASCADE
);
CREATE TABLE qoder_daemon_session_store_keys (
  project_key TEXT NOT NULL,
  session_id TEXT NOT NULL,
  subpath TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  extra_json TEXT,
  has_user_entry INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (project_key, session_id, subpath)
);
CREATE TABLE qoder_daemon_session_store_entries (
  project_key TEXT NOT NULL,
  session_id TEXT NOT NULL,
  subpath TEXT NOT NULL DEFAULT '',
  sequence INTEGER NOT NULL,
  entry_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (project_key, session_id, subpath, sequence),
  FOREIGN KEY (project_key, session_id, subpath)
    REFERENCES qoder_daemon_session_store_keys(project_key, session_id, subpath) ON DELETE CASCADE
);
CREATE TABLE managed_worktree_sessions (
  worktree_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  PRIMARY KEY (worktree_id, session_id),
  UNIQUE (session_id)
);
`

func runSQLiteAt(t *testing.T, db, sql string) {
	t.Helper()
	sqlite := requireSQLite(t)
	if out, err := runCommand(context.Background(), sqlite, db, sql); err != nil {
		t.Fatalf("sqlite3 失败：%v\n%s", err, out)
	}
}

func qoderDBPath(f *fakeEnv) string {
	return filepath.Join(f.Home, "Library", "Application Support", "com.qoder.app.stable", "main.sqlite")
}

func TestQoderHistoryScanAndRun(t *testing.T) {
	f, _ := newSQLiteEnv(t)
	db := qoderDBPath(f)
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	runSQLiteAt(t, db, qoderTestSchemaSQL)

	now := time.Now()
	msAgo := func(days int) int64 { return now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli() }
	const (
		s1 = "11111111-2222-3333-4444-555555555555"
		s2 = "22222222-2222-3333-4444-555555555555"
		s3 = "33333333-2222-3333-4444-555555555555"
		s4 = "44444444-2222-3333-4444-555555555555"
		s5 = "55555555-2222-3333-4444-555555555555"
	)
	payload1 := strings.Repeat("a", 200_000)
	payload2 := strings.Repeat("b", 500)
	payload3 := strings.Repeat("c", 300)
	payload4 := strings.Repeat("d", 100)
	inserts := []string{
		fmt.Sprintf(`INSERT INTO chat_sessions (session_id, session_kind, title, cwd, extra_json, execution_target_json, created_at, updated_at) VALUES ('%s', 'standard', '重构清理规则', '/Users/x/Project/a', '{}', '{}', %d, %d);`, s1, now.UnixMilli(), msAgo(40)),
		fmt.Sprintf(`INSERT INTO chat_sessions (session_id, session_kind, title, cwd, extra_json, execution_target_json, created_at, updated_at) VALUES ('%s', 'standard', '', '/Users/x/Project/b', '{}', '{}', %d, %d);`, s2, now.UnixMilli(), msAgo(20)),
		fmt.Sprintf(`INSERT INTO chat_sessions (session_id, session_kind, title, cwd, extra_json, execution_target_json, created_at, updated_at) VALUES ('%s', 'standard', '有子会话', '/Users/x/Project/c', '{}', '{}', %d, %d);`, s3, now.UnixMilli(), msAgo(30)),
		fmt.Sprintf(`INSERT INTO chat_sessions (session_id, owner_session_id, session_kind, title, cwd, extra_json, execution_target_json, created_at, updated_at) VALUES ('%s', '%s', 'sideChat', '子会话', '/Users/x/Project/c', '{}', '{}', %d, %d);`, s4, s3, now.UnixMilli(), msAgo(5)),
		fmt.Sprintf(`INSERT INTO chat_sessions (session_id, session_kind, title, cwd, extra_json, execution_target_json, created_at, updated_at, deleted_at) VALUES ('%s', 'standard', '已删除', '/tmp', '{}', '{}', %d, %d, %d);`, s5, now.UnixMilli(), msAgo(50), msAgo(50)),
		fmt.Sprintf(`INSERT INTO chat_session_messages (session_id, message_id, payload_json) VALUES ('%s', 'm1', '%s');`, s1, payload1),
		fmt.Sprintf(`INSERT INTO chat_session_messages (session_id, message_id, payload_json) VALUES ('%s', 'm2', '%s');`, s2, payload2),
		fmt.Sprintf(`INSERT INTO chat_session_messages (session_id, message_id, payload_json) VALUES ('%s', 'm3', '%s');`, s3, payload3),
		fmt.Sprintf(`INSERT INTO chat_session_messages (session_id, message_id, payload_json) VALUES ('%s', 'm4', '%s');`, s4, payload4),
		fmt.Sprintf(`INSERT INTO qoder_daemon_session_store_keys (project_key, session_id, updated_at) VALUES ('p1', '%s', %d);`, s1, msAgo(40)),
		fmt.Sprintf(`INSERT INTO qoder_daemon_session_store_entries (project_key, session_id, sequence, entry_json, created_at) VALUES ('p1', '%s', 1, '{}', %d);`, s1, msAgo(40)),
		fmt.Sprintf(`INSERT INTO managed_worktree_sessions (worktree_id, session_id) VALUES ('wt1', '%s');`, s1),
	}
	runSQLiteAt(t, db, strings.Join(inserts, "\n"))

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.qoder")
	if len(items) != 4 {
		t.Fatalf("ai.history.qoder 应列 4 项（deleted_at 的跳过），实际 %d：%+v", len(items), items)
	}
	byKey := map[string]Item{}
	for _, it := range items {
		byKey[it.Key] = it
	}
	key := func(id string) string { return f.Env.pretty(db) + "#" + id }
	it, ok := byKey[key(s1)]
	if !ok {
		t.Fatalf("缺少会话 %s；实际 %+v", s1, items)
	}
	if it.Group != "Qoder" || it.Title != "重构清理规则" {
		t.Errorf("Group/Title = %q/%q", it.Group, it.Title)
	}
	if !it.ModTime.Equal(time.UnixMilli(msAgo(40))) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, time.UnixMilli(msAgo(40)))
	}
	if it.Disposal != Permanent || it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Note != "从数据库删除并压缩数据库，删除后无法恢复" {
		t.Errorf("Note = %q", it.Note)
	}
	wantSize := int64(len(payload1) + len("重构清理规则") + len("/Users/x/Project/a") + len("{}") + len("{}"))
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}
	if it.Blocked != "" {
		t.Errorf("无子会话的项不应被挡住：%q", it.Blocked)
	}

	it2, ok := byKey[key(s2)]
	if !ok {
		t.Fatalf("缺少会话 %s", s2)
	}
	if want := time.UnixMilli(msAgo(20)).Local().Format("1月2日 15:04"); it2.Title != want {
		t.Errorf("空标题应回退到时间：%q，want %q", it2.Title, want)
	}
	it3, ok := byKey[key(s3)]
	if !ok {
		t.Fatalf("缺少会话 %s", s3)
	}
	if it3.Blocked != "还有子会话" {
		t.Errorf("有子会话应挡住：%q", it3.Blocked)
	}
	if _, ok := byKey[key(s5)]; ok {
		t.Error("deleted_at 非空的会话不应列出")
	}

	f.Env.Finder = false
	before := regularFileSize(db) + regularFileSize(db+"-wal")
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	after := regularFileSize(db) + regularFileSize(db+"-wal")
	if after >= before {
		t.Errorf("删除并压缩后数据库应变小：%d -> %d", before, after)
	}
	if rep.Outcomes[0].Freed != before-after {
		t.Errorf("Freed = %d，want %d", rep.Outcomes[0].Freed, before-after)
	}
	count := func(q string) int {
		t.Helper()
		sqlite := requireSQLite(t)
		out, err := runCommand(context.Background(), sqlite, db, q)
		if err != nil {
			t.Fatalf("查询失败 %q：%v\n%s", q, err, out)
		}
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &n); err != nil {
			t.Fatalf("查询结果不是数字 %q", strings.TrimSpace(string(out)))
		}
		return n
	}
	if n := count(fmt.Sprintf(`SELECT COUNT(*) FROM chat_sessions WHERE session_id='%s';`, s1)); n != 0 {
		t.Errorf("会话行应已删除，剩 %d", n)
	}
	if n := count(fmt.Sprintf(`SELECT COUNT(*) FROM chat_session_messages WHERE session_id='%s';`, s1)); n != 0 {
		t.Errorf("消息应级联删除，剩 %d", n)
	}
	if n := count(fmt.Sprintf(`SELECT COUNT(*) FROM qoder_daemon_session_store_keys WHERE session_id='%s';`, s1)); n != 0 {
		t.Errorf("daemon store key 应删除，剩 %d", n)
	}
	if n := count(fmt.Sprintf(`SELECT COUNT(*) FROM qoder_daemon_session_store_entries WHERE session_id='%s';`, s1)); n != 0 {
		t.Errorf("daemon store entry 应级联删除，剩 %d", n)
	}
	if n := count(fmt.Sprintf(`SELECT COUNT(*) FROM managed_worktree_sessions WHERE session_id='%s';`, s1)); n != 0 {
		t.Errorf("worktree 关联应删除，剩 %d", n)
	}
	if n := count(fmt.Sprintf(`SELECT COUNT(*) FROM chat_sessions WHERE session_id IN ('%s','%s','%s','%s');`, s2, s3, s4, s5)); n != 4 {
		t.Errorf("其他会话应保留 4 个，剩 %d", n)
	}
}

func TestKimiCodeHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	workspace := filepath.Join(home, ".kimi-code", "sessions", "ws-a")
	id := "11111111-2222-3333-4444-555555555555"
	dir := filepath.Join(workspace, id)
	updated := time.Date(2026, 12, 10, 3, 4, 5, 0, time.UTC)
	statePath := writeAgentFile(t, filepath.Join(dir, "state.json"),
		fmt.Sprintf(`{"title":"修复构建脚本","createdAt":"2026-12-09T01:02:03Z","updatedAt":%d}`, updated.UnixMilli()))
	writeAgentFile(t, filepath.Join(dir, "agents", "main", "wire.jsonl"), strings.Repeat("w", 1024)+"\n")
	mtime := time.Date(2026, 12, 10, 3, 4, 5, 0, time.Local)
	if err := os.Chtimes(statePath, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	otherID := "22222222-2222-3333-4444-555555555555"
	otherDir := filepath.Join(workspace, otherID)
	writeAgentFile(t, filepath.Join(otherDir, "state.json"), `{"title":"","createdAt":1765000000000}`)
	writeAgentFile(t, filepath.Join(otherDir, "agents", "main", "wire.jsonl"), "x\n")

	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	// 锁被当前进程持有：跳过。
	lockedID := "33333333-2222-3333-4444-555555555555"
	lockedDir := filepath.Join(workspace, lockedID)
	writeAgentFile(t, filepath.Join(lockedDir, "state.json"), `{"title":"正在运行的会话"}`)
	writeAgentFile(t, filepath.Join(lockedDir, "agents", "main", "wire.jsonl"), "x\n")
	writeAgentFile(t, filepath.Join(home, ".kimi-code", "locks", "sessions", lockedID),
		fmt.Sprintf(`{"pid":%d,"hostname":%q}`, os.Getpid(), host))

	// 失效锁（进程不存在）：可以列，删除后锁文件也清掉。
	staleLock := filepath.Join(home, ".kimi-code", "locks", "sessions", id)
	writeAgentFile(t, staleLock, fmt.Sprintf(`{"pid":999999,"hostname":%q}`, host))

	// 坏 state、symlink 不列。
	writeAgentFile(t, filepath.Join(workspace, "44444444-2222-3333-4444-555555555555", "state.json"), `not json`)
	link := filepath.Join(workspace, "55555555-2222-3333-4444-555555555555")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	indexPath := filepath.Join(home, ".kimi-code", "session_index.jsonl")
	originalIndex := `{"sessionId":"old","sessionDir":"/tmp/old"}` + "\n"
	writeAgentFile(t, indexPath, originalIndex)

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.kimi")
	if len(items) != 2 {
		t.Fatalf("ai.history.kimi 应列 2 项（锁住的会话跳过），实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}
	it, ok := byPath[dir]
	if !ok {
		t.Fatalf("缺少会话项 %s；实际 %+v", dir, items)
	}
	if it.Group != "Kimi Code" || it.Title != "修复构建脚本" {
		t.Errorf("Group/Title = %q/%q", it.Group, it.Title)
	}
	if !it.ModTime.Equal(updated) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, updated)
	}
	if it.Disposal != ToTrash || it.Default || it.Target != Whole {
		t.Errorf("Disposal/Default/Target = %v/%v/%v", it.Disposal, it.Default, it.Target)
	}
	if it.Note != "移到废纸篓后可以从废纸篓找回" {
		t.Errorf("Note = %q", it.Note)
	}
	wantSize, err := diskUsage(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}
	for _, p := range []string{lockedDir, link, filepath.Join(workspace, "44444444-2222-3333-4444-555555555555")} {
		if _, ok := byPath[p]; ok {
			t.Errorf("干扰项不应列出：%s", p)
		}
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(dir) {
		t.Error("会话目录应已移走")
	}
	if !exists(filepath.Join(home, ".Trash", id)) {
		t.Error("废纸篓里应有会话目录")
	}
	if !exists(otherDir) || !exists(lockedDir) {
		t.Error("其他会话应还在")
	}
	if exists(staleLock) {
		t.Error("删除后应清掉失效的锁文件")
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	wantIndex := originalIndex + fmt.Sprintf("{\"sessionId\":\"%s\",\"deleted\":true}\n", id)
	if string(got) != wantIndex {
		t.Errorf("index 内容 = %q，want %q", string(got), wantIndex)
	}

	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.kimi")
	if len(items) != 1 || items[0].Path != otherDir {
		t.Fatalf("删除后应只剩 1 项（锁住的仍跳过），实际 %+v", items)
	}

	// 索引文件不存在时删除也应成功。
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	rep = Run(context.Background(), f.Env, items, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("无索引 Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(otherDir) {
		t.Error("会话目录应已移走")
	}
}

const workbuddyTestSchemaSQL = `
PRAGMA journal_mode=WAL;
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  cwd TEXT NOT NULL DEFAULT '',
  title TEXT,
  custom_title TEXT,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0,
  deleted_at INTEGER,
  transport TEXT NOT NULL DEFAULT 'local'
);
CREATE TABLE session_usage (
  session_id TEXT PRIMARY KEY,
  used INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE session_turn_interruptions (
  session_id TEXT NOT NULL,
  request_id TEXT NOT NULL,
  PRIMARY KEY (session_id, request_id)
);
CREATE TABLE session_model_switch_events (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE
);
`

func TestWorkBuddyHistoryScanAndRun(t *testing.T) {
	f, _ := newSQLiteEnv(t)
	home := f.Home
	db := filepath.Join(home, ".workbuddy", "workbuddy.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	runSQLiteAt(t, db, workbuddyTestSchemaSQL)

	now := time.Now()
	updated1 := now.Add(-10 * 24 * time.Hour).UnixMilli()
	updated2 := now.Add(-1 * 24 * time.Hour).UnixMilli()
	const (
		s1 = "11111111-2222-3333-4444-555555555555"
		s2 = "22222222-2222-3333-4444-555555555555"
		s3 = "33333333-2222-3333-4444-555555555555"
		s4 = "44444444-2222-3333-4444-555555555555"
	)
	runSQLiteAt(t, db, fmt.Sprintf(`
INSERT INTO sessions (id, cwd, title, custom_title, updated_at) VALUES ('%[1]s', '/tmp/a', '旧标题', '自定义标题', %[3]d);
INSERT INTO sessions (id, cwd, title, updated_at) VALUES ('%[2]s', '/tmp/b', '保留会话', %[4]d);
INSERT INTO sessions (id, cwd, title, updated_at, deleted_at) VALUES ('%[5]s', '/tmp/c', '已软删', %[4]d, %[4]d);
INSERT INTO sessions (id, cwd, title, updated_at, transport) VALUES ('%[6]s', '/tmp/d', '云端缓存', %[4]d, 'cloud');
INSERT INTO session_usage (session_id, used, size, updated_at) VALUES ('%[1]s', 1, 2, %[3]d);
INSERT INTO session_turn_interruptions (session_id, request_id) VALUES ('%[1]s', 'req-1');
INSERT INTO session_model_switch_events (id, session_id) VALUES ('ev-1', '%[1]s');
`, s1, s2, updated1, updated2, s3, s4))

	root := filepath.Join(home, ".workbuddy")
	proj := filepath.Join(root, "projects", "Users-x-Project-a")
	payload := strings.Repeat("p", 4096)
	writeAgentFile(t, filepath.Join(proj, s1, "tool-results", "out.txt"), strings.Repeat("t", 512))
	writeAgentFile(t, filepath.Join(root, "file-history", s1, "a"), strings.Repeat("h", 200))
	writeAgentFile(t, filepath.Join(root, "tasks", s1, "t"), strings.Repeat("k", 50))
	writeAgentFile(t, filepath.Join(root, "changes-detail", s1, "c"), strings.Repeat("d", 70))
	paths := []string{
		writeAgentFile(t, filepath.Join(proj, s1+".jsonl"), payload+"\n"),
		writeAgentFile(t, filepath.Join(proj, s1+".meta.json"), `{"hostKind":"unopted"}`),
		writeAgentFile(t, filepath.Join(proj, s1+".acp-session.json"), `{}`),
		writeAgentFile(t, filepath.Join(proj, s1+".file-rollback.ndjson"), `{}`+"\n"),
		filepath.Join(proj, s1),
		writeAgentFile(t, filepath.Join(root, "user-display", s1+".json"), `{"display":1}`),
		writeAgentFile(t, filepath.Join(root, "assistant-display", s1+".json"), `{"display":2}`),
		filepath.Join(root, "file-history", s1),
		filepath.Join(root, "tasks", s1),
		filepath.Join(root, "changes-detail", s1),
		writeAgentFile(t, filepath.Join(root, "changes-index", s1+".json"), `{"i":1}`),
		writeAgentFile(t, filepath.Join(root, "artifact-index", s1+".json"), `{"a":1}`),
		writeAgentFile(t, filepath.Join(root, "file-tree-manifests", s1+".json"), `{"m":1}`),
	}
	keepPath := writeAgentFile(t, filepath.Join(proj, s2+".jsonl"), strings.Repeat("q", 128)+"\n")
	otherPath := writeAgentFile(t, filepath.Join(proj, "other.jsonl"), "other\n")
	outside := writeAgentFile(t, filepath.Join(home, "outside.txt"), strings.Repeat("o", 4096))
	if err := os.Symlink(outside, filepath.Join(root, "user-display", s2+".json")); err != nil {
		t.Fatal(err)
	}

	var wantSize int64
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() {
			n, err := diskUsage(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			wantSize += n
		} else {
			wantSize += info.Size()
		}
	}

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.workbuddy")
	if len(items) != 2 {
		t.Fatalf("ai.history.workbuddy 应列 2 项，实际 %d：%+v", len(items), items)
	}
	byTitle := map[string]Item{}
	for _, it := range items {
		byTitle[it.Title] = it
	}
	it, ok := byTitle["自定义标题"]
	if !ok {
		t.Fatalf("缺少自定义标题的会话：%+v", items)
	}
	if it.Group != "WorkBuddy" || it.Path != db || it.Target != Whole {
		t.Errorf("Group/Path/Target = %q/%q/%v", it.Group, it.Path, it.Target)
	}
	if it.Disposal != Permanent || it.Default {
		t.Errorf("Disposal/Default = %v/%v", it.Disposal, it.Default)
	}
	if it.Note != "从数据库删除并压缩数据库，删除后无法恢复" {
		t.Errorf("Note = %q", it.Note)
	}
	if !it.ModTime.Equal(time.UnixMilli(updated1)) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, time.UnixMilli(updated1))
	}
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d", it.Size, wantSize)
	}
	if it.Key == "" || !strings.Contains(it.Key, s1) {
		t.Errorf("Key = %q，应包含会话编号", it.Key)
	}
	keepIt, ok := byTitle["保留会话"]
	if !ok {
		t.Fatalf("缺少保留会话：%+v", items)
	}
	keepInfo, err := os.Lstat(keepPath)
	if err != nil {
		t.Fatal(err)
	}
	if keepIt.Size != keepInfo.Size() {
		t.Errorf("保留会话 Size = %d，symlink 不应计入（want %d）", keepIt.Size, keepInfo.Size())
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if rep.Outcomes[0].Freed < it.Size {
		t.Errorf("Freed = %d，应至少包含文件大小 %d", rep.Outcomes[0].Freed, it.Size)
	}
	for _, p := range paths {
		if exists(p) {
			t.Errorf("会话文件应已删除：%s", p)
		}
	}
	if !exists(keepPath) || !exists(otherPath) || !exists(outside) {
		t.Error("其他会话文件 / symlink 目标应还在")
	}

	sqlite := requireSQLite(t)
	out, err := runCommand(context.Background(), sqlite, db,
		fmt.Sprintf(`SELECT (SELECT COUNT(*) FROM sessions WHERE id='%[1]s'), (SELECT COUNT(*) FROM session_usage WHERE session_id='%[1]s'), (SELECT COUNT(*) FROM session_turn_interruptions WHERE session_id='%[1]s'), (SELECT COUNT(*) FROM session_model_switch_events WHERE session_id='%[1]s'), (SELECT COUNT(*) FROM sessions WHERE id='%[2]s');`, s1, s2))
	if err != nil {
		t.Fatalf("查询失败：%v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "0|0|0|0|1" {
		t.Errorf("删除后数据库计数 = %q，want 0|0|0|0|1", got)
	}

	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.workbuddy")
	if len(items) != 1 || items[0].Title != "保留会话" {
		t.Fatalf("删除后应只剩保留会话，实际 %+v", items)
	}
}

const zedThreadsSchemaSQL = `
PRAGMA journal_mode=WAL;
CREATE TABLE threads (
  id TEXT PRIMARY KEY,
  summary TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  data_type TEXT NOT NULL,
  data BLOB NOT NULL,
  parent_id TEXT,
  folder_paths TEXT,
  folder_paths_order TEXT,
  created_at TEXT
);
`

const zedSidebarSchemaSQL = `
PRAGMA foreign_keys=ON;
CREATE TABLE sidebar_threads (
  thread_id BLOB PRIMARY KEY,
  session_id TEXT,
  agent_id TEXT,
  title TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  created_at TEXT,
  folder_paths TEXT,
  folder_paths_order TEXT,
  archived INTEGER DEFAULT 0,
  main_worktree_paths TEXT,
  main_worktree_paths_order TEXT,
  remote_connection TEXT,
  interacted_at TEXT,
  title_override TEXT
);
CREATE TABLE scoped_kv_store (
  namespace TEXT NOT NULL,
  key TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY (namespace, key)
);
CREATE TABLE archived_git_worktrees (
  id INTEGER PRIMARY KEY,
  worktree_path TEXT NOT NULL,
  main_repo_path TEXT NOT NULL,
  branch_name TEXT,
  staged_commit_hash TEXT,
  unstaged_commit_hash TEXT,
  original_commit_hash TEXT
);
CREATE TABLE thread_archived_worktrees (
  thread_id BLOB NOT NULL,
  archived_worktree_id INTEGER NOT NULL REFERENCES archived_git_worktrees(id),
  PRIMARY KEY (thread_id, archived_worktree_id)
);
`

func zedDBPaths(f *fakeEnv) (string, string) {
	root := filepath.Join(f.Home, "Library", "Application Support", "Zed")
	return filepath.Join(root, "threads", "threads.db"), filepath.Join(root, "db", "0-stable", "db.sqlite")
}

func TestZedHistoryScanAndRun(t *testing.T) {
	f, _ := newSQLiteEnv(t)
	threadsDB, sidebarDB := zedDBPaths(f)
	for _, p := range []string{threadsDB, sidebarDB} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runSQLiteAt(t, threadsDB, zedThreadsSchemaSQL)
	runSQLiteAt(t, sidebarDB, zedSidebarSchemaSQL)

	const (
		t1 = "11111111-2222-3333-4444-555555555555"
		t2 = "22222222-2222-3333-4444-555555555555"
		t3 = "33333333-2222-3333-4444-555555555555"
	)
	runSQLiteAt(t, threadsDB, fmt.Sprintf(`
INSERT INTO threads (id, summary, updated_at, data_type, data, parent_id) VALUES
  ('%[1]s', 'Zed 会话', '2026-12-10T03:04:05Z', 'zstd', zeroblob(200000), NULL),
  ('%[2]s', '子线程', '2026-12-10T03:05:00Z', 'zstd', zeroblob(1000), '%[1]s'),
  ('%[3]s', '保留会话', '2026-12-09T01:02:03+08:00', 'json', zeroblob(500), NULL),
  ('bad id!', '坏编号', '2026-12-09T01:02:03Z', 'json', zeroblob(10), NULL);
`, t1, t2, t3))
	runSQLiteAt(t, sidebarDB, fmt.Sprintf(`
INSERT INTO archived_git_worktrees (id, worktree_path, main_repo_path) VALUES (1, '/tmp/wt', '/tmp/repo');
INSERT INTO sidebar_threads (thread_id, session_id, title, updated_at) VALUES
  (X'0102030405060708090A0B0C0D0E0F10', '%[1]s', 'sidebar 1', '2026-12-10T03:04:05Z'),
  (X'1112131415161718191A1B1C1D1E1F20', '%[2]s', 'sidebar 2', '2026-12-09T01:02:03Z');
INSERT INTO thread_archived_worktrees (thread_id, archived_worktree_id) VALUES
  (X'0102030405060708090A0B0C0D0E0F10', 1),
  (X'1112131415161718191A1B1C1D1E1F20', 1);
INSERT INTO scoped_kv_store (namespace, key, value) VALUES
  ('agent_draft_prompts', '%[1]s', 'draft1'),
  ('agent_draft_prompts', '%[2]s', 'draft2'),
  ('other_namespace', '%[1]s', 'keep');
`, t1, t3))

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.zed")
	if len(items) != 2 {
		t.Fatalf("ai.history.zed 应列 2 个根线程，实际 %d：%+v", len(items), items)
	}
	byTitle := map[string]Item{}
	for _, it := range items {
		byTitle[it.Title] = it
	}
	it, ok := byTitle["Zed 会话"]
	if !ok {
		t.Fatalf("缺少 Zed 会话：%+v", items)
	}
	if it.Group != "Zed" || it.Path != threadsDB || it.Target != Whole {
		t.Errorf("Group/Path/Target = %q/%q/%v", it.Group, it.Path, it.Target)
	}
	if it.Disposal != Permanent || it.Default {
		t.Errorf("Disposal/Default = %v/%v", it.Disposal, it.Default)
	}
	if it.Note != "从数据库删除并压缩数据库，删除后无法恢复" {
		t.Errorf("Note = %q", it.Note)
	}
	wantMT := time.Date(2026, 12, 10, 3, 4, 5, 0, time.UTC)
	if !it.ModTime.Equal(wantMT) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, wantMT)
	}
	wantSize := int64(200000 + 1000 + len("Zed 会话") + len("子线程"))
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d（应包含子线程）", it.Size, wantSize)
	}
	if !strings.Contains(it.Key, t1) {
		t.Errorf("Key = %q，应包含线程编号", it.Key)
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if rep.Outcomes[0].Freed <= 0 {
		t.Errorf("Freed = %d，应大于 0", rep.Outcomes[0].Freed)
	}

	sqlite := requireSQLite(t)
	query := func(db, sql string) string {
		t.Helper()
		out, err := runCommand(context.Background(), sqlite, db, sql)
		if err != nil {
			t.Fatalf("查询失败：%v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := query(threadsDB, fmt.Sprintf("SELECT COUNT(*) FROM threads WHERE id IN ('%s','%s');", t1, t2)); got != "0" {
		t.Errorf("目标线程和子线程应已删除，剩 %s", got)
	}
	if got := query(threadsDB, fmt.Sprintf("SELECT COUNT(*) FROM threads WHERE id='%s';", t3)); got != "1" {
		t.Errorf("其他线程应还在，剩 %s", got)
	}
	if got := query(sidebarDB, fmt.Sprintf("SELECT COUNT(*) FROM sidebar_threads WHERE session_id='%s';", t1)); got != "0" {
		t.Errorf("目标侧边栏记录应已删除，剩 %s", got)
	}
	if got := query(sidebarDB, fmt.Sprintf("SELECT COUNT(*) FROM sidebar_threads WHERE session_id='%s';", t3)); got != "1" {
		t.Errorf("其他侧边栏记录应还在，剩 %s", got)
	}
	if got := query(sidebarDB, fmt.Sprintf("SELECT COUNT(*) FROM scoped_kv_store WHERE namespace='agent_draft_prompts' AND key='%s';", t1)); got != "0" {
		t.Errorf("目标草稿应已删除，剩 %s", got)
	}
	if got := query(sidebarDB, fmt.Sprintf("SELECT COUNT(*) FROM scoped_kv_store WHERE namespace='agent_draft_prompts' AND key='%s';", t3)); got != "1" {
		t.Errorf("其他草稿应还在，剩 %s", got)
	}
	if got := query(sidebarDB, "SELECT COUNT(*) FROM thread_archived_worktrees;"); got != "1" {
		t.Errorf("目标归档 worktree 关联应已删除，剩 %s", got)
	}

	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.zed")
	if len(items) != 1 || items[0].Title != "保留会话" {
		t.Fatalf("删除后应只剩保留会话，实际 %+v", items)
	}
}

const gooseTestSchemaSQL = `
PRAGMA journal_mode=WAL;
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  name TEXT,
  description TEXT,
  created_at TEXT,
  updated_at TEXT,
  extension_data TEXT
);
CREATE TABLE messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  content_json TEXT,
  metadata_json TEXT,
  created_timestamp INTEGER
);
CREATE TABLE usage_ledger (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  tokens INTEGER
);
CREATE TABLE session_tags (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  key TEXT,
  value TEXT
);
`

func gooseDBPath(f *fakeEnv) string {
	return filepath.Join(f.Home, ".local", "share", "goose", "sessions", "sessions.db")
}

func TestGooseHistoryScanAndRun(t *testing.T) {
	f, _ := newSQLiteEnv(t)
	db := gooseDBPath(f)
	legacyDB := filepath.Join(f.Home, "Library", "Application Support", "Block", "goose", "data", "sessions", "sessions.db")
	for _, p := range []string{db, legacyDB} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		runSQLiteAt(t, p, gooseTestSchemaSQL)
	}
	updated := time.Date(2026, 12, 10, 3, 4, 5, 0, time.UTC)
	ts := updated.Format("2006-01-02 15:04:05")
	sec := updated.Unix()
	const (
		g1 = "11111111-2222-3333-4444-555555555555"
		g2 = "22222222-2222-3333-4444-555555555555"
		g3 = "33333333-2222-3333-4444-555555555555"
	)
	runSQLiteAt(t, db, fmt.Sprintf(`
INSERT INTO sessions (id, name, description, created_at, updated_at, extension_data) VALUES
  ('%[1]s', '修复构建', NULL, '%[4]s', '%[4]s', '{}'),
  ('%[2]s', NULL, '描述标题', '2026-12-08 01:00:00', '2026-12-08 02:00:00', '{}');
INSERT INTO messages (session_id, content_json, metadata_json, created_timestamp) VALUES
  ('%[1]s', '%[5]s', NULL, %[6]d),
  ('%[2]s', 'small', NULL, %[6]d);
INSERT INTO usage_ledger (session_id, tokens) VALUES ('%[1]s', 10);
INSERT INTO session_tags (session_id, key, value) VALUES ('%[1]s', 'k', 'v');
`, g1, g2, g3, ts, strings.Repeat("m", 200000), sec))
	runSQLiteAt(t, legacyDB, fmt.Sprintf(`
INSERT INTO sessions (id, name, description, created_at, updated_at, extension_data) VALUES
  ('%[1]s', '旧路径会话', NULL, '2026-12-07 01:00:00', '2026-12-07 01:00:00', '{}');
INSERT INTO messages (session_id, content_json, metadata_json, created_timestamp) VALUES
  ('%[1]s', 'legacy', NULL, 0);
`, g3))

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.goose")
	if len(items) != 3 {
		t.Fatalf("ai.history.goose 应列 3 项，实际 %d：%+v", len(items), items)
	}
	byTitle := map[string]Item{}
	for _, it := range items {
		byTitle[it.Title] = it
	}
	it, ok := byTitle["修复构建"]
	if !ok {
		t.Fatalf("缺少修复构建会话：%+v", items)
	}
	if it.Group != "Goose" || it.Path != db || it.Target != Whole {
		t.Errorf("Group/Path/Target = %q/%q/%v", it.Group, it.Path, it.Target)
	}
	if it.Disposal != Permanent || it.Default {
		t.Errorf("Disposal/Default = %v/%v", it.Disposal, it.Default)
	}
	if it.Note != "从数据库删除并压缩数据库，删除后无法恢复" {
		t.Errorf("Note = %q", it.Note)
	}
	if !it.ModTime.Equal(updated) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, updated)
	}
	if it.Size <= 200000 {
		t.Errorf("Size = %d，应包含消息内容", it.Size)
	}
	if !strings.Contains(it.Key, g1) {
		t.Errorf("Key = %q，应包含会话编号", it.Key)
	}
	if _, ok := byTitle["描述标题"]; !ok {
		t.Errorf("description 应作为标题回退：%+v", items)
	}
	if _, ok := byTitle["旧路径会话"]; !ok {
		t.Errorf("旧路径数据库里的会话也应列出：%+v", items)
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if rep.Outcomes[0].Freed <= 0 {
		t.Errorf("Freed = %d，应大于 0", rep.Outcomes[0].Freed)
	}
	sqlite := requireSQLite(t)
	out, err := runCommand(context.Background(), sqlite, db,
		fmt.Sprintf(`SELECT (SELECT COUNT(*) FROM sessions WHERE id='%[1]s'), (SELECT COUNT(*) FROM messages WHERE session_id='%[1]s'), (SELECT COUNT(*) FROM usage_ledger WHERE session_id='%[1]s'), (SELECT COUNT(*) FROM session_tags WHERE session_id='%[1]s'), (SELECT COUNT(*) FROM sessions WHERE id='%[2]s');`, g1, g2))
	if err != nil {
		t.Fatalf("查询失败：%v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "0|0|0|0|1" {
		t.Errorf("删除后数据库计数 = %q，want 0|0|0|0|1", got)
	}
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.goose")
	if len(items) != 2 {
		t.Fatalf("删除后应剩 2 项，实际 %+v", items)
	}
}

func TestContinueHistoryScanAndRun(t *testing.T) {
	f := newFakeEnv(t)
	home := f.Home
	root := filepath.Join(home, ".continue", "sessions")
	const (
		s1 = "11111111-2222-3333-4444-555555555555"
		s2 = "22222222-2222-3333-4444-555555555555"
		s3 = "33333333-2222-3333-4444-555555555555"
	)
	p1 := writeAgentFile(t, filepath.Join(root, s1+".json"),
		`{"sessionId":"`+s1+`","title":"文件标题","history":[{"role":"user","content":"hi"}]}`)
	p2 := writeAgentFile(t, filepath.Join(root, s2+".json"), `{"sessionId":"`+s2+`","title":"保留","history":[]}`)
	p3 := writeAgentFile(t, filepath.Join(root, s3+".json"), `{"sessionId":"`+s3+`","title":"文件标题3","history":[]}`)
	mt := time.Date(2026, 12, 10, 3, 4, 5, 0, time.Local)
	for _, p := range []string{p1, p2, p3} {
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "44444444-2222-3333-4444-555555555555.json")
	if err := os.Symlink(p1, link); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, "sessions.json")
	writeAgentFile(t, indexPath, fmt.Sprintf(`[
  {"sessionId":"%s","title":"索引标题","dateCreated":"1765000000000"},
  {"sessionId":"%s","title":"保留","dateCreated":"2026-12-15T00:00:00Z"},
  {"sessionId":"other","title":"其他"}
]`, s1, s2))

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.continue")
	if len(items) != 3 {
		t.Fatalf("ai.history.continue 应列 3 项（symlink 跳过），实际 %d：%+v", len(items), items)
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}
	it, ok := byPath[p1]
	if !ok {
		t.Fatalf("缺少会话项 %s；实际 %+v", p1, items)
	}
	if it.Group != "Continue" || it.Title != "索引标题" {
		t.Errorf("Group/Title = %q/%q", it.Group, it.Title)
	}
	if !it.ModTime.Equal(mt) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, mt)
	}
	wantSize, err := diskUsage(context.Background(), p1)
	if err != nil {
		t.Fatal(err)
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
	it3, ok := byPath[p3]
	if !ok || it3.Title != "文件标题3" {
		t.Errorf("s3 应从会话文件读到标题：%+v", it3)
	}
	if _, ok := byPath[link]; ok {
		t.Error("symlink 不应列出")
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(p1) {
		t.Error("会话文件应已移走")
	}
	if !exists(filepath.Join(home, ".Trash", s1+".json")) {
		t.Error("废纸篓里应有会话文件")
	}
	if !exists(p2) || !exists(p3) {
		t.Error("其他会话文件应还在")
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
	}
	if err := json.Unmarshal(got, &entries); err != nil {
		t.Fatalf("sessions.json 解析失败：%v\n%s", err, got)
	}
	if len(entries) != 2 {
		t.Fatalf("sessions.json 应剩 2 条，实际 %+v", entries)
	}
	for _, e := range entries {
		if e.SessionID == s1 {
			t.Errorf("sessions.json 里不应再有已删除会话：%+v", entries)
		}
	}
	if entries[0].SessionID != s2 || entries[1].SessionID != "other" {
		t.Errorf("sessions.json 顺序/内容不对：%+v", entries)
	}

	// 索引文件不存在时删除也应成功。
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	rep = Run(context.Background(), f.Env, []Item{byPath[p2]}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("无索引 Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if exists(p2) {
		t.Error("会话文件应已移走")
	}
	if !exists(p3) {
		t.Error("s3 应还在")
	}
}

const clineTestSchemaSQL = `
PRAGMA journal_mode=WAL;
CREATE TABLE sessions (
  session_id TEXT PRIMARY KEY,
  source TEXT NOT NULL,
  pid INTEGER NOT NULL,
  started_at TEXT NOT NULL,
  ended_at TEXT,
  exit_code INTEGER,
  status TEXT NOT NULL,
  status_lock INTEGER NOT NULL DEFAULT 0,
  interactive INTEGER NOT NULL,
  provider TEXT NOT NULL,
  model TEXT NOT NULL,
  cwd TEXT NOT NULL,
  workspace_root TEXT NOT NULL,
  team_name TEXT,
  enable_tools INTEGER NOT NULL,
  enable_spawn INTEGER NOT NULL,
  enable_teams INTEGER NOT NULL,
  parent_session_id TEXT,
  parent_agent_id TEXT,
  agent_id TEXT,
  conversation_id TEXT,
  is_subagent INTEGER NOT NULL DEFAULT 0,
  prompt TEXT,
  metadata_json TEXT,
  transcript_path TEXT NOT NULL DEFAULT '',
  hook_path TEXT NOT NULL,
  messages_path TEXT,
  updated_at TEXT NOT NULL
);
CREATE TABLE subagent_spawn_queue (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  root_session_id TEXT NOT NULL,
  parent_agent_id TEXT NOT NULL,
  task TEXT,
  system_prompt TEXT,
  created_at TEXT NOT NULL,
  consumed_at TEXT
);
CREATE TABLE schedules (
  schedule_id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  cron_pattern TEXT NOT NULL,
  prompt TEXT NOT NULL,
  provider TEXT NOT NULL,
  model TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE schedule_executions (
  execution_id TEXT PRIMARY KEY,
  schedule_id TEXT NOT NULL,
  session_id TEXT,
  triggered_at TEXT NOT NULL,
  status TEXT NOT NULL,
  FOREIGN KEY (schedule_id) REFERENCES schedules(schedule_id) ON DELETE CASCADE,
  FOREIGN KEY (session_id) REFERENCES sessions(session_id) ON DELETE SET NULL
);
`

func clineDBPath(f *fakeEnv) string {
	return filepath.Join(f.Home, ".cline", "data", "db", "sessions.db")
}

func TestClineHistoryScanAndRun(t *testing.T) {
	f, _ := newSQLiteEnv(t)
	db := clineDBPath(f)
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	runSQLiteAt(t, db, clineTestSchemaSQL)
	const (
		c1 = "11111111-2222-3333-4444-555555555555"
		c2 = "22222222-2222-3333-4444-555555555555"
		c3 = "33333333-2222-3333-4444-555555555555"
	)
	meta1 := `{"metadata":{"title":"Cline 标题"}}`
	runSQLiteAt(t, db, fmt.Sprintf(`
INSERT INTO sessions (session_id, source, pid, started_at, status, interactive, provider, model, cwd, workspace_root, enable_tools, enable_spawn, enable_teams, parent_session_id, is_subagent, prompt, metadata_json, hook_path, updated_at) VALUES
  ('%[1]s', 'cli', 1, '2026-12-09T01:00:00Z', 'completed', 0, 'p', 'm', '/tmp', '/tmp', 0, 0, 0, NULL, 0, '第一行' || char(10) || '第二行', '%[4]s', '', '2026-12-10T03:04:05Z'),
  ('%[2]s', 'cli', 2, '2026-12-09T01:01:00Z', 'completed', 0, 'p', 'm', '/tmp', '/tmp', 0, 0, 0, '%[1]s', 1, '子会话', NULL, '', '2026-12-10T03:05:00Z'),
  ('%[3]s', 'cli', 3, '2026-12-09T01:02:00Z', 'completed', 0, 'p', 'm', '/tmp', '/tmp', 0, 0, 0, NULL, 0, '保留会话' || char(10) || '更多', NULL, '', '2026-12-09T01:02:03Z');
INSERT INTO schedules (schedule_id, name, cron_pattern, prompt, provider, model, created_at, updated_at) VALUES ('sched1', 'n', '* * * * *', 'p', 'p', 'm', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z');
INSERT INTO schedule_executions (execution_id, schedule_id, session_id, triggered_at, status) VALUES ('exec1', 'sched1', '%[1]s', '2026-12-01T00:00:00Z', 'ok');
INSERT INTO subagent_spawn_queue (root_session_id, parent_agent_id, created_at) VALUES ('%[1]s', 'agent1', '2026-12-01T00:00:00Z');
`, c1, c2, c3, meta1))
	sessionsRoot := filepath.Join(f.Home, ".cline", "data", "sessions")
	writeAgentFile(t, filepath.Join(sessionsRoot, c1, c1+".json"), `{"version":1,"session_id":"`+c1+`","metadata":{"title":"manifest 标题"}}`)
	writeAgentFile(t, filepath.Join(sessionsRoot, c1, c1+".messages.json"), strings.Repeat("m", 100000))
	writeAgentFile(t, filepath.Join(sessionsRoot, c2, c2+".json"), `{"version":1,"session_id":"`+c2+`"}`)
	writeAgentFile(t, filepath.Join(sessionsRoot, c2, c2+".messages.json"), strings.Repeat("s", 500))
	writeAgentFile(t, filepath.Join(sessionsRoot, c3, c3+".json"), `{"version":1,"session_id":"`+c3+`"}`)
	writeAgentFile(t, filepath.Join(sessionsRoot, c3, c3+".messages.json"), "keep")

	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.cline")
	if len(items) != 2 {
		t.Fatalf("ai.history.cline 应列 2 个根会话，实际 %d：%+v", len(items), items)
	}
	byTitle := map[string]Item{}
	for _, it := range items {
		byTitle[it.Title] = it
	}
	it, ok := byTitle["Cline 标题"]
	if !ok {
		t.Fatalf("缺少 Cline 会话：%+v", items)
	}
	if it.Group != "Cline" || it.Path != db || it.Target != Whole {
		t.Errorf("Group/Path/Target = %q/%q/%v", it.Group, it.Path, it.Target)
	}
	if it.Disposal != Permanent || it.Default {
		t.Errorf("Disposal/Default = %v/%v", it.Disposal, it.Default)
	}
	if it.Note != "从数据库删除并压缩数据库，删除后无法恢复" {
		t.Errorf("Note = %q", it.Note)
	}
	wantMT := time.Date(2026, 12, 10, 3, 4, 5, 0, time.UTC)
	if !it.ModTime.Equal(wantMT) {
		t.Errorf("ModTime = %v，want %v", it.ModTime, wantMT)
	}
	dir1, _ := diskUsage(context.Background(), filepath.Join(sessionsRoot, c1))
	dir2, _ := diskUsage(context.Background(), filepath.Join(sessionsRoot, c2))
	wantSize := int64(len("第一行\n第二行")+len(meta1)+len("子会话")) + dir1 + dir2
	if it.Size != wantSize {
		t.Errorf("Size = %d，want %d（应包含子会话和会话目录）", it.Size, wantSize)
	}
	if !strings.Contains(it.Key, c1) {
		t.Errorf("Key = %q，应包含会话编号", it.Key)
	}
	if _, ok := byTitle["保留会话"]; !ok {
		t.Errorf("prompt 首行应作为标题回退：%+v", items)
	}

	f.Env.Finder = false
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
	}
	if rep.Outcomes[0].Freed <= 0 {
		t.Errorf("Freed = %d，应大于 0", rep.Outcomes[0].Freed)
	}
	sqlite := requireSQLite(t)
	query := func(sql string) string {
		t.Helper()
		out, err := runCommand(context.Background(), sqlite, db, sql)
		if err != nil {
			t.Fatalf("查询失败：%v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := query(fmt.Sprintf("SELECT COUNT(*) FROM sessions WHERE session_id IN ('%s','%s');", c1, c2)); got != "0" {
		t.Errorf("目标会话和子会话应已删除，剩 %s", got)
	}
	if got := query(fmt.Sprintf("SELECT COUNT(*) FROM sessions WHERE session_id='%s';", c3)); got != "1" {
		t.Errorf("其他会话应还在，剩 %s", got)
	}
	if got := query("SELECT COUNT(*) FROM schedule_executions WHERE session_id IS NULL;"); got != "1" {
		t.Errorf("schedule_executions.session_id 应置空，剩 %s", got)
	}
	if got := query("SELECT COUNT(*) FROM subagent_spawn_queue;"); got != "0" {
		t.Errorf("subagent_spawn_queue 应已清理，剩 %s", got)
	}
	if exists(filepath.Join(sessionsRoot, c1)) || exists(filepath.Join(sessionsRoot, c2)) {
		t.Error("目标会话目录应已删除")
	}
	if !exists(filepath.Join(sessionsRoot, c3)) {
		t.Error("其他会话目录应还在")
	}
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.cline")
	if len(items) != 1 || items[0].Title != "保留会话" {
		t.Fatalf("删除后应只剩保留会话，实际 %+v", items)
	}
}
