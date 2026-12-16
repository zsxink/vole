// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"vole/internal/i18n"
)

// opencodeSessionIDRe 匹配 OpenCode 的会话编号。
var opencodeSessionIDRe = regexp.MustCompile(`^ses_[A-Za-z0-9]+$`)

const opencodeListSQL = `
SELECT
  s.id AS id,
  COALESCE(s.title, '') AS title,
  s.time_updated AS time_updated,
  (SELECT COUNT(*) FROM session_v2 c WHERE c.parent_id = s.id OR c.fork_session_id = s.id) AS children,
  (
    COALESCE((SELECT SUM(length(CAST(m.data AS BLOB))) FROM session_message m WHERE m.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(p.data AS BLOB))) FROM session_part p WHERE p.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(ie.key AS BLOB)) + COALESCE(length(CAST(ie.value AS BLOB)), 0)) FROM instruction_entry ie WHERE ie.session_id = s.id), 0) +
    COALESCE((SELECT length(CAST(st.initial_values AS BLOB)) + length(CAST(st.current_values AS BLOB)) FROM instruction_state st WHERE st.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(i.payload AS BLOB))) FROM session_inbox i WHERE i.session_id = s.id), 0) +
    COALESCE((SELECT SUM(COALESCE(length(CAST(j.output AS BLOB)), 0) + COALESCE(length(CAST(j.error AS BLOB)), 0) + COALESCE(length(CAST(j.recovery AS BLOB)), 0) + COALESCE(length(CAST(j.title AS BLOB)), 0)) FROM job j WHERE j.session_id = s.id OR j.child_session_id = s.id), 0) +
    COALESCE((SELECT SUM(COALESCE(length(CAST(a.title AS BLOB)), 0) + COALESCE(length(CAST(a.entry AS BLOB)), 0) + COALESCE(length(CAST(a.url AS BLOB)), 0) + COALESCE(length(CAST(a.manifest AS BLOB)), 0) + COALESCE(length(CAST(a.receipt AS BLOB)), 0)) FROM artifact a WHERE a.session_id = s.id), 0) +
    COALESCE((SELECT SUM(COALESCE(length(CAST(b.metadata AS BLOB)), 0) + COALESCE(length(CAST(b.name AS BLOB)), 0) + b.bytes) FROM blob_v2 b WHERE b.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(e.data AS BLOB))) FROM event e WHERE e.aggregate_id = s.id), 0) +
    COALESCE(length(CAST(s.title AS BLOB)), 0) + COALESCE(length(CAST(s.metadata AS BLOB)), 0) + COALESCE(length(CAST(s.summary_diffs AS BLOB)), 0) +
    COALESCE(length(CAST(s.revert AS BLOB)), 0) + COALESCE(length(CAST(s.permission AS BLOB)), 0) + COALESCE(length(CAST(s.agent AS BLOB)), 0) +
    COALESCE(length(CAST(s.model AS BLOB)), 0) + COALESCE(length(CAST(s.directory AS BLOB)), 0) + COALESCE(length(CAST(s.path AS BLOB)), 0) +
    COALESCE(length(CAST(s.share_url AS BLOB)), 0) + COALESCE(length(CAST(s.fork_boundary AS BLOB)), 0) + COALESCE(length(CAST(s.idle_outcome AS BLOB)), 0) +
    COALESCE(length(CAST(s.slug AS BLOB)), 0) + COALESCE(length(CAST(s.version AS BLOB)), 0)
  ) AS size
FROM session_v2 s
WHERE s.time_compacting IS NULL
ORDER BY s.time_updated DESC
`

// opencodeHistory 列出 OpenCode 数据库里未在压缩中的会话；有子会话的列出来但挡住。
func opencodeHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	dbPath := filepath.Clean(env.expand("~/.local/share/opencode/opencode.db"))
	info, err := os.Lstat(dbPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, nil
	}
	if validatePath(dbPath, env, true) != nil {
		return nil, nil
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return nil, errors.New(i18n.T("没有找到 sqlite3"))
	}
	out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, opencodeListSQL)
	if err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		TimeUpdated int64  `json:"time_updated"`
		Children    int    `json:"children"`
		Size        int64  `json:"size"`
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	var outCands []Candidate
	for _, row := range rows {
		if row.Size <= 0 || !opencodeSessionIDRe.MatchString(row.ID) {
			continue
		}
		title := row.Title
		if title == "" {
			title = time.UnixMilli(row.TimeUpdated).Local().Format(i18n.T("1月2日 15:04"))
		}
		c := Candidate{
			Path: dbPath, Key: env.pretty(dbPath) + "#" + row.ID, Target: Whole, Confirm: true,
			Title: title, Group: "OpenCode",
			ModTime: time.UnixMilli(row.TimeUpdated), Size: row.Size,
		}
		if row.Children > 0 {
			c.Blocked, c.Block = i18n.T("还有子会话"), BlockOther
		}
		outCands = append(outCands, c)
	}
	return outCands, nil
}

// opencodeDelete 删除会话记录并压缩数据库。
func opencodeDelete(ctx context.Context, env *Env, it Item) Outcome {
	id, ok := keySessionID(it.Key, opencodeSessionIDRe)
	if !ok {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}
	}
	freed, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, it.Path, opencodeDeleteTxSQL(id))
	if delErr != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
	}
	if compactErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但压缩数据库失败：") + compactErr.Error(), Freed: freed}
	}
	return Outcome{Status: StatusDone, Freed: freed}
}

// sqliteCompactSQL 在删除记录后截断 WAL 并压缩数据库。
const sqliteCompactSQL = "PRAGMA wal_checkpoint(TRUNCATE);\nVACUUM;\nPRAGMA wal_checkpoint(TRUNCATE);\n"

// keySessionID 取 Key 中 "#" 后的会话编号并校验；格式不对返回 false。
func keySessionID(key string, re *regexp.Regexp) (string, bool) {
	i := strings.LastIndex(key, "#")
	if i < 0 {
		return "", false
	}
	id := key[i+1:]
	if !re.MatchString(id) {
		return "", false
	}
	return id, true
}

// sqliteDeleteCompact 先在一个事务里执行 txSQL 删除记录，再压缩数据库；
// 返回文件大小差值和删除 / 压缩两步各自的错误。
func sqliteDeleteCompact(ctx context.Context, env *Env, sqlite, dbPath, txSQL string) (int64, error, error) {
	before := regularFileSize(dbPath) + regularFileSize(dbPath+"-wal")
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := env.Run(ctx, sqlite, "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, txSQL); err != nil {
		after := regularFileSize(dbPath) + regularFileSize(dbPath+"-wal")
		return max(before-after, 0), err, nil
	}
	_, err := env.Run(ctx, sqlite, "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, sqliteCompactSQL)
	after := regularFileSize(dbPath) + regularFileSize(dbPath+"-wal")
	return max(before-after, 0), nil, err
}

// opencodeDeleteTxSQL 生成删除会话及其非级联关联行的 SQL（只含事务，压缩数据库另起一次调用）。
func opencodeDeleteTxSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
DELETE FROM job WHERE session_id='%[1]s' OR child_session_id='%[1]s';
DELETE FROM automation WHERE session_id='%[1]s';
DELETE FROM artifact WHERE session_id='%[1]s';
DELETE FROM blob_v2 WHERE session_id='%[1]s';
DELETE FROM event_sequence WHERE aggregate_id='%[1]s';
DELETE FROM session_v2 WHERE id='%[1]s';
COMMIT;
`, escaped)
}

// regularFileSize 返回普通文件的大小；不存在、symlink 或非普通文件返回 0。
func regularFileSize(p string) int64 {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return info.Size()
}
