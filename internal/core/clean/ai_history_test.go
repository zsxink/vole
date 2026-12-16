// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	aaaMsgLen       = 1000
	aaaPartLen      = 200
	aaaKeyLen       = 10
	aaaValueLen     = 50
	aaaInitLen      = 30
	aaaCurLen       = 40
	aaaInboxLen     = 60
	aaaJobOutLen    = 70
	aaaBlobNameLen  = 5
	aaaBlobMetaLen  = 20
	aaaBlobBytes    = 80
	aaaEventDataLen = 90
)

const openCodeSchemaSQL = `
PRAGMA journal_mode=WAL;
CREATE TABLE project (id TEXT PRIMARY KEY);
CREATE TABLE session_v2 (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, parent_id TEXT, fork_session_id TEXT, fork_boundary TEXT,
  slug TEXT NOT NULL, directory TEXT NOT NULL, path TEXT, title TEXT, version TEXT NOT NULL, share_url TEXT,
  summary_diffs TEXT, metadata TEXT, revert TEXT, permission TEXT, agent TEXT, model TEXT,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, idle_outcome TEXT, time_compacting INTEGER
);
CREATE TABLE session_message (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, type TEXT NOT NULL, seq INTEGER NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, data TEXT NOT NULL,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE session_part (
  message_id TEXT NOT NULL, session_id TEXT NOT NULL, ordinal INTEGER NOT NULL, type TEXT NOT NULL,
  call_id TEXT, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, data TEXT NOT NULL,
  PRIMARY KEY (message_id, ordinal),
  FOREIGN KEY (message_id) REFERENCES session_message(id) ON DELETE CASCADE,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE session_inbox (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, type TEXT NOT NULL, payload TEXT NOT NULL,
  delivery TEXT NOT NULL, enqueued_seq INTEGER NOT NULL, time_created INTEGER NOT NULL,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE instruction_entry (
  session_id TEXT NOT NULL, key TEXT NOT NULL, value TEXT, removed INTEGER DEFAULT false NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, PRIMARY KEY (session_id, key),
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE instruction_state (
  session_id TEXT PRIMARY KEY, epoch_start INTEGER NOT NULL, through_seq INTEGER NOT NULL,
  initial_values TEXT NOT NULL, current_values TEXT NOT NULL,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE job (
  notification_id TEXT PRIMARY KEY, id TEXT NOT NULL, session_id TEXT NOT NULL, child_session_id TEXT,
  kind TEXT NOT NULL, title TEXT, status TEXT NOT NULL, output TEXT, error TEXT, recovery TEXT NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL
);
CREATE TABLE automation (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, session_id TEXT, directory TEXT NOT NULL, name TEXT NOT NULL,
  trigger TEXT NOT NULL, tz TEXT NOT NULL, action TEXT NOT NULL, status TEXT DEFAULT 'active' NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL
);
CREATE TABLE artifact (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, session_id TEXT, directory TEXT NOT NULL, provider TEXT NOT NULL,
  title TEXT NOT NULL, entry TEXT NOT NULL, url TEXT NOT NULL, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL,
  manifest TEXT DEFAULT '{}' NOT NULL, receipt TEXT
);
CREATE TABLE blob_v2 (
  id TEXT PRIMARY KEY, session_id TEXT, hash TEXT NOT NULL, mime TEXT NOT NULL, bytes INTEGER NOT NULL,
  name TEXT, metadata TEXT, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL
);
CREATE TABLE event_sequence (aggregate_id TEXT PRIMARY KEY, seq INTEGER NOT NULL, owner_id TEXT);
CREATE TABLE event (
  id TEXT PRIMARY KEY, aggregate_id TEXT NOT NULL, seq INTEGER NOT NULL, created INTEGER DEFAULT 0 NOT NULL,
  type TEXT NOT NULL, data TEXT NOT NULL,
  FOREIGN KEY (aggregate_id) REFERENCES event_sequence(aggregate_id) ON DELETE CASCADE
);
`

func requireSQLite(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("需要 sqlite3")
	}
	return p
}

type exitCodeErr int

func (e exitCodeErr) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitCodeErr) ExitCode() int { return int(e) }

type lsofResult struct {
	out []byte
	err error
}

// newSQLiteEnv 造一个能用真实 sqlite3 的假环境；lsof 的返回由 lsofResult 控制，默认 exit 1（没有进程占用）。
func newSQLiteEnv(t *testing.T) (*fakeEnv, *lsofResult) {
	t.Helper()
	sqlite := requireSQLite(t)
	f := newFakeEnv(t)
	f.tools["sqlite3"] = sqlite
	lsof := &lsofResult{err: exitCodeErr(1)}
	f.runFn = func(name string, args []string) ([]byte, error) {
		if filepath.Base(name) == "lsof" {
			return lsof.out, lsof.err
		}
		return runCommand(context.Background(), name, args...)
	}
	return f, lsof
}

func openCodeDBPath(f *fakeEnv) string {
	return filepath.Join(f.Home, ".local/share/opencode/opencode.db")
}

func runSQLite(t *testing.T, f *fakeEnv, sql string) {
	t.Helper()
	sqlite := requireSQLite(t)
	if out, err := runCommand(context.Background(), sqlite, openCodeDBPath(f), sql); err != nil {
		t.Fatalf("sqlite3 失败：%v\n%s", err, out)
	}
}

// createOpenCodeDB 建 OpenCode 的 SQLite 库和标准测试数据，返回用来算时间戳的基准 now。
func createOpenCodeDB(t *testing.T, f *fakeEnv) time.Time {
	t.Helper()
	db := openCodeDBPath(f)
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	runSQLite(t, f, openCodeSchemaSQL)

	now := time.Now()
	nowMs := now.UnixMilli()
	msAgo := func(days int) int64 { return now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli() }

	inserts := []string{
		`INSERT INTO project (id) VALUES ('proj1');`,
		fmt.Sprintf(`INSERT INTO session_v2 (id, project_id, slug, directory, title, version, time_created, time_updated) VALUES ('ses_aaa111', 'proj1', '', '', '修复构建脚本', '2.5.1', %d, %d);`, nowMs, msAgo(40)),
		fmt.Sprintf(`INSERT INTO session_v2 (id, project_id, slug, directory, title, version, time_created, time_updated) VALUES ('ses_bbb222', 'proj1', '', '', '', '', %d, %d);`, nowMs, msAgo(20)),
		fmt.Sprintf(`INSERT INTO session_v2 (id, project_id, slug, directory, title, version, time_created, time_updated, time_compacting) VALUES ('ses_ccc333', 'proj1', 'ccc', '/tmp/c', 'ccc', '2.5.1', %d, %d, 1);`, nowMs, msAgo(50)),
		fmt.Sprintf(`INSERT INTO session_v2 (id, project_id, parent_id, slug, directory, title, version, time_created, time_updated) VALUES ('ses_ddd444', 'proj1', 'ses_aaa111', '', '', '', '', %d, %d);`, nowMs, msAgo(10)),
		fmt.Sprintf(`INSERT INTO session_v2 (id, project_id, slug, directory, title, version, time_created, time_updated) VALUES ('bad-id', 'proj1', '', '', '', '', %d, %d);`, nowMs, msAgo(60)),
		fmt.Sprintf(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES ('msg_aaa1', 'ses_aaa111', 'user', 1, %d, %d, '%s');`, nowMs, msAgo(40), strings.Repeat("a", aaaMsgLen)),
		fmt.Sprintf(`INSERT INTO session_part (message_id, session_id, ordinal, type, call_id, time_created, time_updated, data) VALUES ('msg_aaa1', 'ses_aaa111', 0, 'text', NULL, %d, %d, '%s');`, nowMs, msAgo(40), strings.Repeat("a", aaaPartLen)),
		fmt.Sprintf(`INSERT INTO instruction_entry (session_id, key, value, removed, time_created, time_updated) VALUES ('ses_aaa111', '%s', '%s', 0, %d, %d);`, strings.Repeat("k", aaaKeyLen), strings.Repeat("v", aaaValueLen), nowMs, msAgo(40)),
		fmt.Sprintf(`INSERT INTO instruction_state (session_id, epoch_start, through_seq, initial_values, current_values) VALUES ('ses_aaa111', 0, 1, '%s', '%s');`, strings.Repeat("i", aaaInitLen), strings.Repeat("c", aaaCurLen)),
		fmt.Sprintf(`INSERT INTO session_inbox (id, session_id, type, payload, delivery, enqueued_seq, time_created) VALUES ('inbox_aaa1', 'ses_aaa111', 'x', '%s', 'next', 1, %d);`, strings.Repeat("p", aaaInboxLen), nowMs),
		fmt.Sprintf(`INSERT INTO job (notification_id, id, session_id, child_session_id, kind, title, status, output, error, recovery, time_created, time_updated) VALUES ('notif_aaa1', 'job_aaa1', 'ses_aaa111', NULL, 'x', 'jobtitle', 'done', '%s', NULL, '', %d, %d);`, strings.Repeat("o", aaaJobOutLen), nowMs, msAgo(40)),
		fmt.Sprintf(`INSERT INTO automation (id, project_id, session_id, directory, name, trigger, tz, action, status, time_created, time_updated) VALUES ('auto_aaa1', 'proj1', 'ses_aaa111', '/tmp/a', 'auto', '{}', 'UTC', '{}', 'active', %d, %d);`, nowMs, msAgo(40)),
		fmt.Sprintf(`INSERT INTO artifact (id, project_id, session_id, directory, provider, title, entry, url, time_created, time_updated, manifest, receipt) VALUES ('art_aaa1', 'proj1', 'ses_aaa111', '/tmp/a', 'p', 'art title', 'entry', 'url', %d, %d, '{}', 'receipt');`, nowMs, msAgo(40)),
		fmt.Sprintf(`INSERT INTO blob_v2 (id, session_id, hash, mime, bytes, name, metadata, time_created, time_updated) VALUES ('blob_aaa1', 'ses_aaa111', 'h', 'text/plain', %d, '%s', '%s', %d, %d);`, aaaBlobBytes, strings.Repeat("n", aaaBlobNameLen), strings.Repeat("m", aaaBlobMetaLen), nowMs, msAgo(40)),
		`INSERT INTO event_sequence (aggregate_id, seq, owner_id) VALUES ('ses_aaa111', 1, NULL);`,
		fmt.Sprintf(`INSERT INTO event (id, aggregate_id, seq, created, type, data) VALUES ('evt_aaa1', 'ses_aaa111', 1, 0, 'x', '%s');`, strings.Repeat("d", aaaEventDataLen)),
		fmt.Sprintf(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES ('msg_bbb1', 'ses_bbb222', 'user', 1, %d, %d, '%s');`, nowMs, msAgo(20), strings.Repeat("a", 500)),
		fmt.Sprintf(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES ('msg_ccc1', 'ses_ccc333', 'user', 1, %d, %d, '%s');`, nowMs, msAgo(50), strings.Repeat("a", 100)),
		fmt.Sprintf(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES ('msg_ddd1', 'ses_ddd444', 'user', 1, %d, %d, '%s');`, nowMs, msAgo(10), strings.Repeat("a", 100)),
		fmt.Sprintf(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES ('msg_bad1', 'bad-id', 'user', 1, %d, %d, '%s');`, nowMs, msAgo(60), strings.Repeat("a", 100)),
	}
	runSQLite(t, f, strings.Join(inserts, "\n"))
	return now
}

// insertOpenCodeExtraSession 插入一个在所有关联表里都有行的会话（message 大小可控），用于测试删除与压缩。
func insertOpenCodeExtraSession(t *testing.T, f *fakeEnv, id string, msgLen int, updatedMs int64) {
	t.Helper()
	inserts := []string{
		fmt.Sprintf(`INSERT INTO session_v2 (id, project_id, slug, directory, title, version, time_created, time_updated) VALUES ('%s', 'proj1', '', '', '大会话', '2.5.1', %d, %d);`, id, updatedMs, updatedMs),
		fmt.Sprintf(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES ('msg_%s', '%s', 'user', 1, %d, %d, '%s');`, id, id, updatedMs, updatedMs, strings.Repeat("a", msgLen)),
		fmt.Sprintf(`INSERT INTO session_part (message_id, session_id, ordinal, type, call_id, time_created, time_updated, data) VALUES ('msg_%s', '%s', 0, 'text', NULL, %d, %d, '%s');`, id, id, updatedMs, updatedMs, strings.Repeat("b", 1000)),
		fmt.Sprintf(`INSERT INTO instruction_entry (session_id, key, value, removed, time_created, time_updated) VALUES ('%s', '%s', '%s', 0, %d, %d);`, id, strings.Repeat("k", 10), strings.Repeat("v", 50), updatedMs, updatedMs),
		fmt.Sprintf(`INSERT INTO instruction_state (session_id, epoch_start, through_seq, initial_values, current_values) VALUES ('%s', 0, 1, '%s', '%s');`, id, strings.Repeat("i", 30), strings.Repeat("c", 40)),
		fmt.Sprintf(`INSERT INTO session_inbox (id, session_id, type, payload, delivery, enqueued_seq, time_created) VALUES ('inbox_%s', '%s', 'x', '%s', 'next', 1, %d);`, id, id, strings.Repeat("p", 60), updatedMs),
		fmt.Sprintf(`INSERT INTO job (notification_id, id, session_id, child_session_id, kind, title, status, output, error, recovery, time_created, time_updated) VALUES ('notif_%s', 'job_%s', '%s', NULL, 'x', 'jobtitle', 'done', '%s', NULL, '', %d, %d);`, id, id, id, strings.Repeat("o", 70), updatedMs, updatedMs),
		fmt.Sprintf(`INSERT INTO automation (id, project_id, session_id, directory, name, trigger, tz, action, status, time_created, time_updated) VALUES ('auto_%s', 'proj1', '%s', '/tmp/a', 'auto', '{}', 'UTC', '{}', 'active', %d, %d);`, id, id, updatedMs, updatedMs),
		fmt.Sprintf(`INSERT INTO artifact (id, project_id, session_id, directory, provider, title, entry, url, time_created, time_updated, manifest, receipt) VALUES ('art_%s', 'proj1', '%s', '/tmp/a', 'p', 'art title', 'entry', 'url', %d, %d, '{}', 'receipt');`, id, id, updatedMs, updatedMs),
		fmt.Sprintf(`INSERT INTO blob_v2 (id, session_id, hash, mime, bytes, name, metadata, time_created, time_updated) VALUES ('blob_%s', '%s', 'h', 'text/plain', 80, '%s', '%s', %d, %d);`, id, id, strings.Repeat("n", 5), strings.Repeat("m", 20), updatedMs, updatedMs),
		fmt.Sprintf(`INSERT INTO event_sequence (aggregate_id, seq, owner_id) VALUES ('%s', 1, NULL);`, id),
		fmt.Sprintf(`INSERT INTO event (id, aggregate_id, seq, created, type, data) VALUES ('evt_%s', '%s', 1, 0, 'x', '%s');`, id, id, strings.Repeat("d", 90)),
	}
	runSQLite(t, f, strings.Join(inserts, "\n"))
}

func testFileSize(p string) int64 {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return info.Size()
}

func countRows(t *testing.T, f *fakeEnv, query string) int {
	t.Helper()
	sqlite := requireSQLite(t)
	out, err := runCommand(context.Background(), sqlite, openCodeDBPath(f), query)
	if err != nil {
		t.Fatalf("查询失败 %q：%v\n%s", query, err, out)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("查询结果不是数字 %q：%v", strings.TrimSpace(string(out)), err)
	}
	return n
}

func findOpenCodeItem(t *testing.T, res *ScanResult, sessionID string) Item {
	t.Helper()
	want := "ai.history.opencode:~/.local/share/opencode/opencode.db#" + sessionID
	it, ok := find(res, want)
	if !ok {
		var ids []string
		for _, it := range itemsByRule(res, "ai.history.opencode") {
			ids = append(ids, it.ID)
		}
		t.Fatalf("应有 %s；实际：%v", want, ids)
	}
	return it
}

func TestOpenCodeHistoryScan(t *testing.T) {
	f, _ := newSQLiteEnv(t)
	now := createOpenCodeDB(t, f)
	res := scanAITools(t, f)
	items := itemsByRule(res, "ai.history.opencode")
	if len(items) != 3 {
		t.Fatalf("ai.history.opencode 应列 3 项，实际 %d：%+v", len(items), items)
	}
	bySession := map[string]Item{}
	for _, it := range items {
		_, id, ok := strings.Cut(it.Key, "#")
		if !ok {
			t.Fatalf("Key 应包含 #：%q", it.Key)
		}
		bySession[id] = it
	}
	for _, excluded := range []string{"ses_ccc333", "bad-id"} {
		if _, ok := bySession[excluded]; ok {
			t.Errorf("%s 不应出现在结果里", excluded)
		}
	}
	for _, want := range []string{"ses_aaa111", "ses_bbb222", "ses_ddd444"} {
		if _, ok := bySession[want]; !ok {
			t.Errorf("缺少 %s；实际 %+v", want, items)
		}
	}

	dbPath := openCodeDBPath(f)
	msAgo := func(days int) int64 { return now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli() }

	b := bySession["ses_bbb222"]
	if b.ID != "ai.history.opencode:~/.local/share/opencode/opencode.db#ses_bbb222" {
		t.Errorf("ID = %q", b.ID)
	}
	if b.Key != "~/.local/share/opencode/opencode.db#ses_bbb222" {
		t.Errorf("Key = %q", b.Key)
	}
	if b.Path != dbPath {
		t.Errorf("Path = %q，want %q", b.Path, dbPath)
	}
	bMod := time.UnixMilli(msAgo(20))
	if want := bMod.Local().Format("1月2日 15:04"); b.Title != want {
		t.Errorf("ses_bbb222 Title = %q，want %q", b.Title, want)
	}
	if b.Group != "OpenCode" {
		t.Errorf("Group = %q，want OpenCode", b.Group)
	}
	if b.Disposal != Permanent {
		t.Errorf("Disposal = %v，want Permanent", b.Disposal)
	}
	if b.Default {
		t.Error("Default 应为 false")
	}
	if b.Target != Whole {
		t.Errorf("Target = %v，want Whole", b.Target)
	}
	if b.Size != 500 {
		t.Errorf("Size = %d，want 500", b.Size)
	}
	if !b.ModTime.Equal(bMod) {
		t.Errorf("ModTime = %v，want %v", b.ModTime, bMod)
	}
	if b.Note != "从数据库删除并压缩数据库，删除后无法恢复" {
		t.Errorf("Note = %q", b.Note)
	}
	if b.Blocked != "" || b.Block != BlockNone {
		t.Errorf("Blocked/Block = %q/%v，want 空/BlockNone", b.Blocked, b.Block)
	}

	a := bySession["ses_aaa111"]
	if a.Title != "修复构建脚本" {
		t.Errorf("ses_aaa111 Title = %q，want 修复构建脚本", a.Title)
	}
	if a.Blocked != "还有子会话" || a.Block != BlockOther {
		t.Errorf("ses_aaa111 Blocked/Block = %q/%v，want 还有子会话/BlockOther", a.Blocked, a.Block)
	}
	sumData := int64(aaaMsgLen + aaaPartLen + aaaKeyLen + aaaValueLen + aaaInitLen + aaaCurLen + aaaInboxLen + aaaJobOutLen + aaaBlobNameLen + aaaBlobMetaLen + aaaBlobBytes + aaaEventDataLen)
	if a.Size <= sumData || a.Size <= 0 {
		t.Errorf("ses_aaa111 Size = %d，应大于插入的数据长度之和 %d", a.Size, sumData)
	}

	d := bySession["ses_ddd444"]
	dMod := time.UnixMilli(msAgo(10))
	if want := dMod.Local().Format("1月2日 15:04"); d.Title != want {
		t.Errorf("ses_ddd444 Title = %q，want %q", d.Title, want)
	}
	if d.Blocked != "" {
		t.Errorf("ses_ddd444 Blocked = %q，want 空", d.Blocked)
	}

	f.procs.Names["opencode"] = true
	res = scanAITools(t, f)
	items = itemsByRule(res, "ai.history.opencode")
	if len(items) != 3 {
		t.Fatalf("opencode 运行时 ai.history.opencode 应仍列 3 项，实际 %d：%+v", len(items), items)
	}
	for _, it := range items {
		if it.Block != BlockRunning || it.Blocked != "opencode 正在运行" {
			t.Errorf("%s 应被 opencode 挡住：Block=%v Blocked=%q", it.ID, it.Block, it.Blocked)
		}
	}
}

func TestOpenCodeHistoryDelete(t *testing.T) {
	t.Run("deletes session rows and compacts database", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		now := createOpenCodeDB(t, f)
		insertOpenCodeExtraSession(t, f, "ses_eee555", 200_000, now.Add(-5*24*time.Hour).UnixMilli())
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_eee555")

		db := openCodeDBPath(f)
		before := testFileSize(db) + testFileSize(db+"-wal")
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 {
			t.Fatalf("Run 结果数 = %d，want 1", len(rep.Outcomes))
		}
		o := rep.Outcomes[0]
		if o.Status != StatusDone {
			t.Fatalf("Status = %s（%s），want %s", o.Status, o.Reason, StatusDone)
		}
		after := testFileSize(db) + testFileSize(db+"-wal")
		if o.Freed != before-after {
			t.Errorf("Freed = %d，want %d（before %d, after %d）", o.Freed, before-after, before, after)
		}
		if after >= before {
			t.Errorf("数据库应变小：before %d, after %d", before, after)
		}
		if o.Freed <= 0 {
			t.Errorf("Freed 应大于 0：%d", o.Freed)
		}
		for _, q := range []string{
			"SELECT COUNT(*) FROM session_v2 WHERE id='ses_eee555';",
			"SELECT COUNT(*) FROM session_message WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM session_part WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM instruction_entry WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM instruction_state WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM session_inbox WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM job WHERE session_id='ses_eee555' OR child_session_id='ses_eee555';",
			"SELECT COUNT(*) FROM automation WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM artifact WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM blob_v2 WHERE session_id='ses_eee555';",
			"SELECT COUNT(*) FROM event_sequence WHERE aggregate_id='ses_eee555';",
			"SELECT COUNT(*) FROM event WHERE aggregate_id='ses_eee555';",
		} {
			if n := countRows(t, f, q); n != 0 {
				t.Errorf("%s 结果 = %d，want 0", q, n)
			}
		}
		for _, q := range []string{
			"SELECT COUNT(*) FROM session_v2 WHERE id='ses_aaa111';",
			"SELECT COUNT(*) FROM session_message WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM session_part WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM instruction_entry WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM instruction_state WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM session_inbox WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM job WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM automation WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM artifact WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM blob_v2 WHERE session_id='ses_aaa111';",
			"SELECT COUNT(*) FROM event_sequence WHERE aggregate_id='ses_aaa111';",
			"SELECT COUNT(*) FROM event WHERE aggregate_id='ses_aaa111';",
		} {
			if n := countRows(t, f, q); n != 1 {
				t.Errorf("%s 结果 = %d，want 1", q, n)
			}
		}
	})

	t.Run("parent session is skipped", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_aaa111")
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Reason != "还有子会话" {
			t.Fatalf("Run 结果 = %+v，want StatusSkipped/还有子会话", rep.Outcomes)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_aaa111';"); n != 1 {
			t.Errorf("ses_aaa111 应还在：%d", n)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_message WHERE session_id='ses_aaa111';"); n != 1 {
			t.Errorf("ses_aaa111 的消息应还在：%d", n)
		}
	})

	t.Run("deletes two sessions in one run", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		b := findOpenCodeItem(t, res, "ses_bbb222")
		d := findOpenCodeItem(t, res, "ses_ddd444")
		rep := Run(context.Background(), f.Env, []Item{b, d}, RunOptions{})
		if len(rep.Outcomes) != 2 {
			t.Fatalf("Run 结果数 = %d，want 2", len(rep.Outcomes))
		}
		for i, o := range rep.Outcomes {
			if o.Status != StatusDone {
				t.Errorf("第 %d 项 Status = %s（%s），want %s", i, o.Status, o.Reason, StatusDone)
			}
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id IN ('ses_bbb222','ses_ddd444');"); n != 0 {
			t.Errorf("两个会话应已删除：%d", n)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_aaa111';"); n != 1 {
			t.Errorf("ses_aaa111 应还在：%d", n)
		}
	})

	t.Run("skips session updated after scan", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_bbb222")
		runSQLite(t, f, "UPDATE session_v2 SET time_updated = time_updated + 1000 WHERE id='ses_bbb222';")
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Reason != "扫描后会话有更新" {
			t.Fatalf("Run 结果 = %+v，want StatusSkipped/扫描后会话有更新", rep.Outcomes)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 1 {
			t.Errorf("ses_bbb222 应还在：%d", n)
		}
	})

	t.Run("lsof checks", func(t *testing.T) {
		f, lsof := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_bbb222")

		lsof.out, lsof.err = []byte("123\n"), nil
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Reason != "有程序正在使用这些文件" {
			t.Fatalf("lsof 有输出：Run 结果 = %+v，want StatusSkipped/有程序正在使用这些文件", rep.Outcomes)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 1 {
			t.Errorf("ses_bbb222 应还在：%d", n)
		}

		lsof.out, lsof.err = nil, exitCodeErr(2)
		rep = Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Reason != "无法确认是否有程序正在使用这些文件" {
			t.Fatalf("lsof 出错：Run 结果 = %+v，want StatusSkipped/无法确认是否有程序正在使用这些文件", rep.Outcomes)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 1 {
			t.Errorf("ses_bbb222 应还在：%d", n)
		}

		lsof.out, lsof.err = nil, exitCodeErr(1)
		rep = Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
			t.Fatalf("lsof 正常：Run 结果 = %+v，want StatusDone", rep.Outcomes)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 0 {
			t.Errorf("ses_bbb222 应已删除：%d", n)
		}
	})

	t.Run("guard process skips", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_bbb222")
		f.procs.Names["opencode"] = true
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Reason != "opencode 正在运行" {
			t.Fatalf("Run 结果 = %+v，want StatusSkipped/opencode 正在运行", rep.Outcomes)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 1 {
			t.Errorf("ses_bbb222 应还在：%d", n)
		}
	})

	t.Run("delete failure rolls back", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_bbb222")
		runSQLite(t, f, "CREATE TRIGGER block_del BEFORE DELETE ON session_v2 BEGIN SELECT RAISE(ABORT, 'blocked'); END;")
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusFailed {
			t.Fatalf("Run 结果 = %+v，want StatusFailed", rep.Outcomes)
		}
		if reason := rep.Outcomes[0].Reason; !strings.HasPrefix(reason, "命令失败：") {
			t.Errorf("Reason = %q，应以「命令失败：」开头", reason)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 1 {
			t.Errorf("回滚后 ses_bbb222 应还在：%d", n)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_message WHERE session_id='ses_bbb222';"); n != 1 {
			t.Errorf("回滚后 ses_bbb222 的消息应还在：%d", n)
		}
	})

	t.Run("compaction failure still reports done", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		createOpenCodeDB(t, f)
		res := scanAITools(t, f)
		it := findOpenCodeItem(t, res, "ses_bbb222")
		orig := f.runFn
		f.runFn = func(name string, args []string) ([]byte, error) {
			if filepath.Base(name) == "sqlite3" && len(args) > 0 && strings.Contains(args[len(args)-1], "VACUUM") {
				return nil, errors.New("vacuum failed")
			}
			return orig(name, args)
		}
		rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
		if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
			t.Fatalf("Run 结果 = %+v，want StatusDone", rep.Outcomes)
		}
		o := rep.Outcomes[0]
		if reason := o.Reason; !strings.HasPrefix(reason, "已删除，但压缩数据库失败：") {
			t.Errorf("Reason = %q，应以「已删除，但压缩数据库失败：」开头", reason)
		}
		if o.Freed < 0 {
			t.Errorf("Freed = %d，应不小于 0", o.Freed)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_bbb222';"); n != 0 {
			t.Errorf("ses_bbb222 应已删除：%d", n)
		}
		if n := countRows(t, f, "SELECT COUNT(*) FROM session_v2 WHERE id='ses_aaa111';"); n != 1 {
			t.Errorf("ses_aaa111 应还在：%d", n)
		}
	})

	t.Run("sqlite3 missing", func(t *testing.T) {
		f := newFakeEnv(t)
		f.file(t, ".local/share/opencode/opencode.db", 64)
		res := scanAITools(t, f)
		if items := itemsByRule(res, "ai.history.opencode"); len(items) != 0 {
			t.Errorf("没有 sqlite3 时不应列出项：%+v", items)
		}
		if len(res.Categories) != 1 {
			t.Fatalf("应返回 1 个类别：%+v", res.Categories)
		}
		if note := res.Categories[0].Note; !strings.Contains(note, "OpenCode 对话历史：没有找到 sqlite3") {
			t.Errorf("类别 Note = %q，应包含「OpenCode 对话历史：没有找到 sqlite3」", note)
		}
	})

	t.Run("invalid database schema", func(t *testing.T) {
		f, _ := newSQLiteEnv(t)
		f.file(t, ".local/share/opencode/opencode.db", 0)
		res := scanAITools(t, f)
		if items := itemsByRule(res, "ai.history.opencode"); len(items) != 0 {
			t.Errorf("表结构不对时不应列出项：%+v", items)
		}
		if len(res.Categories) != 1 {
			t.Fatalf("应返回 1 个类别：%+v", res.Categories)
		}
		if note := res.Categories[0].Note; !strings.Contains(note, "OpenCode 对话历史：无法读取对话数据库：") {
			t.Errorf("类别 Note = %q，应包含「OpenCode 对话历史：无法读取对话数据库：」", note)
		}
	})
}
