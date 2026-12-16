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
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"vole/internal/i18n"
)

// kiroSessionIDRe 匹配 Kiro 会话目录名（sess_ + 编号）。
var kiroSessionIDRe = regexp.MustCompile(`^sess_[A-Za-z0-9_-]{1,128}$`)

// kiroSessionMeta 是 ~/.kiro/sessions/<workspace>/<session>/session.json 里用到的字段。
type kiroSessionMeta struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	CreatedAt      string `json:"createdAt"`
	LastModifiedAt string `json:"lastModifiedAt"`
}

// kiroTime 解析 RFC3339 时间；解析不了返回零值。
func kiroTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// kiroHistory 列出 ~/.kiro/sessions/<workspace>/sess_*/ 下含合法 session.json 的会话目录。
func kiroHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.kiro/sessions"))
	workspaces, err := agentProjectDirs(root)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, workspaceDir := range workspaces {
		if flockHeld(filepath.Join(workspaceDir, ".index", ".lock")) {
			continue // 正在写入索引的 workspace 跳过
		}
		entries, err := os.ReadDir(workspaceDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !kiroSessionIDRe.MatchString(name) {
				continue
			}
			dir := filepath.Join(workspaceDir, name)
			di, err := os.Lstat(dir)
			if err != nil || !di.IsDir() || di.Mode()&os.ModeSymlink != 0 {
				continue // symlink、普通文件跳过
			}
			if validatePath(dir, env, true) != nil {
				continue
			}
			metaPath := filepath.Join(dir, "session.json")
			mi, err := os.Lstat(metaPath)
			if err != nil || !mi.Mode().IsRegular() || mi.Mode()&os.ModeSymlink != 0 || mi.Size() > 1<<20 {
				continue // 没有普通 session.json 或不是会话目录
			}
			if validatePath(metaPath, env, true) != nil {
				continue
			}
			data, err := os.ReadFile(metaPath)
			if err != nil {
				continue
			}
			var meta kiroSessionMeta
			if err := json.Unmarshal(data, &meta); err != nil || meta.ID != name {
				continue // 读不了或编号对不上，不列
			}
			mt := kiroTime(meta.LastModifiedAt)
			if mt.IsZero() {
				mt = kiroTime(meta.CreatedAt)
			}
			if mt.IsZero() {
				mt = mi.ModTime()
			}
			t := mt.Local().Format(i18n.T("1月2日 15:04"))
			title := strings.TrimSpace(meta.Title)
			if title == "" {
				title = t
			}
			out = append(out, Candidate{
				Path:    dir,
				Target:  Whole,
				Confirm: true,
				Title:   title,
				Group:   "Kiro",
				ModTime: mt,
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
			})
		}
	}
	return out, nil
}

// kiroDelete 把会话目录移到废纸篓，并从 session-index 日志里删掉该会话的条目。
func kiroDelete(ctx context.Context, env *Env, it Item) Outcome {
	root := filepath.Clean(env.expand("~/.kiro/sessions"))
	rel, err := filepath.Rel(root, it.Path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !kiroSessionIDRe.MatchString(parts[1]) {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	hash, id := parts[0], parts[1]
	if err := MoveToTrash(ctx, env, it.Path); err != nil {
		return Outcome{Status: StatusFailed, Reason: reasonOf(err)}
	}
	if err := kiroRemoveIndexEntries(env, hash, id); err != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已移走，但更新会话索引失败：") + err.Error()}
	}
	return Outcome{Status: StatusDone, Reason: i18n.T("已移到废纸篓")}
}

// kiroRemoveIndexEntries 从 ~/.kiro/session-index/<hash>.jsonl 里删掉 sessionPath 指向该会话的行。
func kiroRemoveIndexEntries(env *Env, hash, id string) error {
	indexPath := filepath.Join(filepath.Clean(env.expand("~/.kiro/session-index")), hash+".jsonl")
	info, err := os.Lstat(indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || validatePath(indexPath, env, true) != nil {
		return nil // 不跟 symlink / 非普通文件
	}
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return err
	}
	want := hash + "/" + id
	var kept []string
	removed := false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e struct {
			SessionPath string `json:"sessionPath"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && e.SessionPath == want {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return nil
	}
	var buf strings.Builder
	for _, line := range kept {
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	tmp, err := os.CreateTemp(filepath.Dir(indexPath), ".vole-kiro-index-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.WriteString(buf.String()); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, indexPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// qoderSessionIDRe 匹配 Qoder 的会话编号。
var qoderSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const qoderListSQL = `
SELECT
  s.session_id AS id,
  COALESCE(s.title, '') AS title,
  s.updated_at AS updated_at,
  (SELECT COUNT(*) FROM chat_sessions c WHERE c.owner_session_id = s.session_id AND c.deleted_at IS NULL) AS children,
  (
    COALESCE((SELECT SUM(length(CAST(m.payload_json AS BLOB))) FROM chat_session_messages m WHERE m.session_id = s.session_id), 0) +
    COALESCE(length(CAST(s.title AS BLOB)) + length(CAST(s.cwd AS BLOB)) + length(CAST(s.extra_json AS BLOB)) + length(CAST(s.execution_target_json AS BLOB)), 0)
  ) AS size
FROM chat_sessions s
WHERE s.deleted_at IS NULL
ORDER BY s.updated_at DESC
`

// qoderHistory 列出 Qoder main.sqlite 里的会话；有子会话的列出来但挡住。
func qoderHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	dbPath := filepath.Clean(env.expand("~/Library/Application Support/com.qoder.app.stable/main.sqlite"))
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
	out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, qoderListSQL)
	if err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		UpdatedAt int64  `json:"updated_at"`
		Children  int    `json:"children"`
		Size      int64  `json:"size"`
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	var outCands []Candidate
	for _, row := range rows {
		if row.Size <= 0 || !qoderSessionIDRe.MatchString(row.ID) {
			continue
		}
		title := row.Title
		if title == "" {
			title = time.UnixMilli(row.UpdatedAt).Local().Format(i18n.T("1月2日 15:04"))
		}
		c := Candidate{
			Path: dbPath, Key: env.pretty(dbPath) + "#" + row.ID, Target: Whole, Confirm: true,
			Title: title, Group: "Qoder", ModTime: time.UnixMilli(row.UpdatedAt), Size: row.Size,
		}
		if row.Children > 0 {
			c.Blocked, c.Block = i18n.T("还有子会话"), BlockOther
		}
		outCands = append(outCands, c)
	}
	return outCands, nil
}

// qoderDelete 删除会话记录并压缩数据库。
func qoderDelete(ctx context.Context, env *Env, it Item) Outcome {
	id, ok := keySessionID(it.Key, qoderSessionIDRe)
	if !ok {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}
	}
	freed, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, it.Path, qoderDeleteTxSQL(id))
	if delErr != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
	}
	if compactErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但压缩数据库失败：") + compactErr.Error(), Freed: freed}
	}
	return Outcome{Status: StatusDone, Freed: freed}
}

// qoderDeleteTxSQL 生成删除 Qoder 会话及其非级联关联行的 SQL。
func qoderDeleteTxSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
DELETE FROM qoder_daemon_session_store_keys WHERE session_id='%[1]s';
DELETE FROM managed_worktree_sessions WHERE session_id='%[1]s';
DELETE FROM chat_sessions WHERE session_id='%[1]s';
COMMIT;
`, escaped)
}

// kimiCodeSessionIDRe 匹配 Kimi Code 的会话编号（通常是 UUID）。
var kimiCodeSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// kimiCodeState 是 ~/.kimi-code/sessions/<workspace>/<session>/state.json 里用到的字段。
type kimiCodeState struct {
	Title     string          `json:"title"`
	CreatedAt json.RawMessage `json:"createdAt"`
	UpdatedAt json.RawMessage `json:"updatedAt"`
}

// kimiCodeTime 解析 state.json 里的时间：支持 RFC3339 字符串和 Unix 时间戳（秒或毫秒）。
func kimiCodeTime(raw json.RawMessage) time.Time {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return time.Time{}
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if json.Unmarshal(raw, &str) != nil {
			return time.Time{}
		}
		str = strings.TrimSpace(str)
		if t, err := time.Parse(time.RFC3339Nano, str); err == nil {
			return t
		}
		n, err := strconv.ParseInt(str, 10, 64)
		if err != nil {
			return time.Time{}
		}
		return kimiCodeUnixTime(n)
	}
	var n int64
	if json.Unmarshal(raw, &n) != nil {
		return time.Time{}
	}
	return kimiCodeUnixTime(n)
}

func kimiCodeUnixTime(n int64) time.Time {
	if n <= 0 {
		return time.Time{}
	}
	if n > 1e11 {
		return time.UnixMilli(n)
	}
	return time.Unix(n, 0)
}

// kimiCodeSessionLocked 判断会话锁是否仍被持有；解析不了时保守视为已锁。
func kimiCodeSessionLocked(env *Env, id string) bool {
	lockPath := filepath.Join(filepath.Clean(env.expand("~/.kimi-code/locks/sessions")), id)
	info, err := os.Lstat(lockPath)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 64<<10 || validatePath(lockPath, env, true) != nil {
		return true
	}
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return true
	}
	var holder struct {
		PID      int    `json:"pid"`
		Hostname string `json:"hostname"`
	}
	if json.Unmarshal(data, &holder) != nil || holder.PID <= 0 {
		return true
	}
	if holder.Hostname != "" {
		host, err := os.Hostname()
		if err != nil || holder.Hostname != host {
			return true
		}
	}
	return !errors.Is(unix.Kill(holder.PID, 0), unix.ESRCH)
}

// kimiCodeHistory 列出 ~/.kimi-code/sessions/<workspace>/<session>/ 下含合法 state.json 的会话目录。
func kimiCodeHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.kimi-code/sessions"))
	workspaces, err := agentProjectDirs(root)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, workspaceDir := range workspaces {
		entries, err := os.ReadDir(workspaceDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !kimiCodeSessionIDRe.MatchString(name) || kimiCodeSessionLocked(env, name) {
				continue
			}
			dir := filepath.Join(workspaceDir, name)
			di, err := os.Lstat(dir)
			if err != nil || !di.IsDir() || di.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if validatePath(dir, env, true) != nil {
				continue
			}
			statePath := filepath.Join(dir, "state.json")
			si, err := os.Lstat(statePath)
			if err != nil || !si.Mode().IsRegular() || si.Mode()&os.ModeSymlink != 0 || si.Size() > 1<<20 {
				continue
			}
			if validatePath(statePath, env, true) != nil {
				continue
			}
			data, err := os.ReadFile(statePath)
			if err != nil {
				continue
			}
			var st kimiCodeState
			if json.Unmarshal(data, &st) != nil {
				continue
			}
			mt := kimiCodeTime(st.UpdatedAt)
			if mt.IsZero() {
				mt = kimiCodeTime(st.CreatedAt)
			}
			if mt.IsZero() {
				mt = si.ModTime()
			}
			title := strings.TrimSpace(st.Title)
			if title == "" {
				title = mt.Local().Format(i18n.T("1月2日 15:04"))
			}
			out = append(out, Candidate{
				Path:    dir,
				Target:  Whole,
				Confirm: true,
				Title:   title,
				Group:   "Kimi Code",
				ModTime: mt,
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
			})
		}
	}
	return out, nil
}

// kimiCodeDelete 把会话目录移到废纸篓，写入删除墓碑并释放会话锁。
func kimiCodeDelete(ctx context.Context, env *Env, it Item) Outcome {
	root := filepath.Clean(env.expand("~/.kimi-code/sessions"))
	rel, err := filepath.Rel(root, it.Path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !kimiCodeSessionIDRe.MatchString(parts[1]) {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	id := parts[1]
	if err := MoveToTrash(ctx, env, it.Path); err != nil {
		return Outcome{Status: StatusFailed, Reason: reasonOf(err)}
	}
	kimiCodeRemoveLock(env, id)
	if err := kimiCodeAppendTombstone(env, id); err != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已移走，但更新会话索引失败：") + err.Error()}
	}
	return Outcome{Status: StatusDone, Reason: i18n.T("已移到废纸篓")}
}

// kimiCodeAppendTombstone 往 ~/.kimi-code/session_index.jsonl 追加删除记录。
func kimiCodeAppendTombstone(env *Env, id string) error {
	indexPath := filepath.Join(filepath.Clean(env.expand("~/.kimi-code")), "session_index.jsonl")
	info, err := os.Lstat(indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || validatePath(indexPath, env, true) != nil {
		return nil // 不跟 symlink / 非普通文件
	}
	line, err := json.Marshal(struct {
		SessionID string `json:"sessionId"`
		Deleted   bool   `json:"deleted"`
	}{SessionID: id, Deleted: true})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(indexPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// kimiCodeRemoveLock 删掉该会话的锁文件（已确认未持有）；失败不阻塞删除结果。
func kimiCodeRemoveLock(env *Env, id string) {
	lockPath := filepath.Join(filepath.Clean(env.expand("~/.kimi-code/locks/sessions")), id)
	info, err := os.Lstat(lockPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || validatePath(lockPath, env, true) != nil {
		return
	}
	_ = os.Remove(lockPath)
}

// workbuddySessionIDRe 匹配 WorkBuddy 的会话编号。
var workbuddySessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const workbuddyListSQL = `
SELECT
  s.id AS id,
  COALESCE(NULLIF(s.custom_title, ''), NULLIF(s.title, ''), '') AS title,
  s.updated_at AS updated_at
FROM sessions s
WHERE s.deleted_at IS NULL AND s.transport = 'local'
ORDER BY s.updated_at DESC
`

// workbuddySessionPaths 返回 WorkBuddy 会话对应的 transcript、展示缓存和会话元数据路径。
func workbuddySessionPaths(env *Env, id string) []string {
	root := filepath.Clean(env.expand("~/.workbuddy"))
	paths := []string{
		filepath.Join(root, "file-history", id),
		filepath.Join(root, "tasks", id),
		filepath.Join(root, "changes-detail", id),
		filepath.Join(root, "changes-index", id+".json"),
		filepath.Join(root, "artifact-index", id+".json"),
		filepath.Join(root, "file-tree-manifests", id+".json"),
		filepath.Join(root, "user-display", id+".json"),
		filepath.Join(root, "assistant-display", id+".json"),
	}
	for _, suffix := range []string{".jsonl", ".meta.json", ".acp-session.json", ".file-rollback.ndjson", ""} {
		matches, _ := filepath.Glob(filepath.Join(root, "projects", "*", id+suffix))
		paths = append(paths, matches...)
	}
	return paths
}

// workbuddySessionSize 统计会话相关文件的大小；symlink 和越界路径跳过。
func workbuddySessionSize(ctx context.Context, env *Env, paths []string) int64 {
	var total int64
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || validatePath(p, env, true) != nil {
			continue
		}
		if info.IsDir() {
			if n, err := diskUsage(ctx, p); err == nil {
				total += n
			}
		} else if info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

// workbuddyHistory 列出 ~/.workbuddy/workbuddy.db 里未删除的本地会话。
func workbuddyHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	dbPath := filepath.Clean(env.expand("~/.workbuddy/workbuddy.db"))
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
	out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, workbuddyListSQL)
	if err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		UpdatedAt int64  `json:"updated_at"`
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	var outCands []Candidate
	for _, row := range rows {
		if !workbuddySessionIDRe.MatchString(row.ID) {
			continue
		}
		size := workbuddySessionSize(ctx, env, workbuddySessionPaths(env, row.ID))
		if size <= 0 {
			continue
		}
		title := row.Title
		if title == "" {
			title = time.UnixMilli(row.UpdatedAt).Local().Format(i18n.T("1月2日 15:04"))
		}
		outCands = append(outCands, Candidate{
			Path: dbPath, Key: env.pretty(dbPath) + "#" + row.ID, Target: Whole, Confirm: true,
			Title: title, Group: "WorkBuddy", ModTime: time.UnixMilli(row.UpdatedAt), Size: size,
		})
	}
	return outCands, nil
}

// workbuddyDelete 删除会话记录、关联表行和会话文件，并压缩数据库。
func workbuddyDelete(ctx context.Context, env *Env, it Item) Outcome {
	id, ok := keySessionID(it.Key, workbuddySessionIDRe)
	if !ok {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}
	}
	freed, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, it.Path, workbuddyDeleteTxSQL(id))
	if delErr != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
	}
	fileFreed, fileErr := workbuddyRemoveSessionFiles(ctx, env, id)
	freed += fileFreed
	if compactErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但压缩数据库失败：") + compactErr.Error(), Freed: freed}
	}
	if fileErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但清理会话文件失败：") + fileErr.Error(), Freed: freed}
	}
	return Outcome{Status: StatusDone, Freed: freed}
}

// workbuddyRemoveSessionFiles 删除会话相关的 transcript 和缓存文件。
func workbuddyRemoveSessionFiles(ctx context.Context, env *Env, id string) (int64, error) {
	var freed int64
	var firstErr error
	for _, p := range workbuddySessionPaths(env, id) {
		info, err := os.Lstat(p)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || validatePath(p, env, true) != nil {
			continue // 不跟 symlink / 越界路径
		}
		if info.IsDir() {
			size, err := diskUsage(ctx, p)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if err := removeAllWritable(p); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			freed += size
		} else if info.Mode().IsRegular() {
			if err := os.Remove(p); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			freed += info.Size()
		}
	}
	return freed, firstErr
}

// workbuddyDeleteTxSQL 生成删除 WorkBuddy 会话及其非级联关联行的 SQL。
func workbuddyDeleteTxSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
DELETE FROM session_usage WHERE session_id='%[1]s';
DELETE FROM session_turn_interruptions WHERE session_id='%[1]s';
DELETE FROM sessions WHERE id='%[1]s';
COMMIT;
`, escaped)
}

// zedThreadIDRe 匹配 Zed 线程编号（UUID）。
var zedThreadIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const zedListSQL = `
SELECT
  t.id AS id,
  COALESCE(t.summary, '') AS title,
  COALESCE(t.updated_at, '') AS updated_at,
  COALESCE(t.parent_id, '') AS parent_id,
  (length(CAST(t.data AS BLOB)) + length(CAST(COALESCE(t.summary, '') AS BLOB))) AS size
FROM threads t
ORDER BY t.updated_at DESC
`

// zedSidebarDBPaths 返回 Zed 各 release channel 的 AppDatabase 路径（不含 0-global）。
func zedSidebarDBPaths(env *Env) []string {
	root := filepath.Clean(env.expand("~/Library/Application Support/Zed/db"))
	var out []string
	for _, channel := range []string{"0-stable", "0-preview", "0-nightly", "0-dev"} {
		out = append(out, filepath.Join(root, channel, "db.sqlite"))
	}
	return out
}

// zedHistory 列出 Zed threads.db 里的根线程（parent_id 为空或父线程不存在）；
// 子线程随根线程一起删除，大小按整棵线程树累加。
func zedHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	dbPath := filepath.Clean(env.expand("~/Library/Application Support/Zed/threads/threads.db"))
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
	out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, zedListSQL)
	if err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		UpdatedAt string `json:"updated_at"`
		ParentID  string `json:"parent_id"`
		Size      int64  `json:"size"`
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	type zedRow struct {
		row      int
		size     int64
		children []int
	}
	byID := map[string]int{}
	for i, row := range rows {
		if zedThreadIDRe.MatchString(row.ID) {
			byID[row.ID] = i
		}
	}
	infos := make([]zedRow, len(rows))
	for i := range rows {
		infos[i] = zedRow{row: i, size: rows[i].Size}
	}
	for i, row := range rows {
		if row.ParentID == "" {
			continue
		}
		if p, ok := byID[row.ParentID]; ok {
			infos[p].children = append(infos[p].children, i)
		}
	}
	var treeSize func(int, map[int]bool) int64
	treeSize = func(i int, seen map[int]bool) int64 {
		if seen[i] {
			return 0
		}
		seen[i] = true
		total := infos[i].size
		for _, c := range infos[i].children {
			total += treeSize(c, seen)
		}
		return total
	}
	var outCands []Candidate
	for i, row := range rows {
		if !zedThreadIDRe.MatchString(row.ID) {
			continue
		}
		if row.ParentID != "" {
			if _, ok := byID[row.ParentID]; ok {
				continue // 子线程跟随根线程列出
			}
		}
		size := treeSize(i, map[int]bool{})
		if size <= 0 {
			continue
		}
		mt := kiroTime(row.UpdatedAt)
		if mt.IsZero() {
			mt = info.ModTime()
		}
		title := strings.TrimSpace(row.Title)
		if title == "" {
			title = mt.Local().Format(i18n.T("1月2日 15:04"))
		}
		outCands = append(outCands, Candidate{
			Path: dbPath, Key: env.pretty(dbPath) + "#" + row.ID, Target: Whole, Confirm: true,
			Title: title, Group: "Zed", ModTime: mt, Size: size,
		})
	}
	return outCands, nil
}

// zedDelete 先清理各 release channel 的侧边栏 / 草稿 / 归档 worktree 关联，再删 threads.db 里的线程树并压缩。
func zedDelete(ctx context.Context, env *Env, it Item) Outcome {
	id, ok := keySessionID(it.Key, zedThreadIDRe)
	if !ok {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}
	}
	var freed int64
	var compactWarn error
	for _, db := range zedSidebarDBPaths(env) {
		info, err := os.Lstat(db)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if validatePath(db, env, true) != nil {
			continue
		}
		n, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, db, zedSidebarDeleteTxSQL(id))
		freed += n
		if delErr != nil {
			return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
		}
		if compactErr != nil && compactWarn == nil {
			compactWarn = compactErr
		}
	}
	n, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, it.Path, zedThreadsDeleteTxSQL(id))
	freed += n
	if delErr != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
	}
	if compactErr != nil && compactWarn == nil {
		compactWarn = compactErr
	}
	if compactWarn != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但压缩数据库失败：") + compactWarn.Error(), Freed: freed}
	}
	return Outcome{Status: StatusDone, Freed: freed}
}

// zedSidebarDeleteTxSQL 删除侧边栏记录、草稿提示和归档 worktree 关联。
func zedSidebarDeleteTxSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
DELETE FROM thread_archived_worktrees WHERE thread_id IN (SELECT thread_id FROM sidebar_threads WHERE session_id='%[1]s');
DELETE FROM scoped_kv_store WHERE namespace='agent_draft_prompts' AND key='%[1]s';
DELETE FROM sidebar_threads WHERE session_id='%[1]s';
COMMIT;
`, escaped)
}

// zedThreadsDeleteTxSQL 递归删除线程及其子线程。
func zedThreadsDeleteTxSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
WITH RECURSIVE tree(id) AS (
  SELECT id FROM threads WHERE id='%[1]s'
  UNION ALL
  SELECT t.id FROM threads t JOIN tree ON t.parent_id = tree.id
)
DELETE FROM threads WHERE id IN (SELECT id FROM tree);
COMMIT;
`, escaped)
}

// gooseSessionIDRe 匹配 Goose 的会话编号。
var gooseSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const gooseListSQL = `
SELECT
  s.id AS id,
  COALESCE(NULLIF(s.name, ''), NULLIF(s.description, ''), '') AS title,
  COALESCE(CAST(strftime('%s', s.updated_at) AS INTEGER), 0) AS updated_sec,
  COALESCE((SELECT MAX(m.created_timestamp) FROM messages m WHERE m.session_id = s.id), 0) AS last_msg,
  (
    COALESCE((SELECT SUM(length(CAST(m.content_json AS BLOB)) + COALESCE(length(CAST(m.metadata_json AS BLOB)), 0)) FROM messages m WHERE m.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(t.key AS BLOB)) + COALESCE(length(CAST(t.value AS BLOB)), 0)) FROM session_tags t WHERE t.session_id = s.id), 0) +
    COALESCE(length(CAST(s.name AS BLOB)) + COALESCE(length(CAST(s.description AS BLOB)), 0) + COALESCE(length(CAST(s.extension_data AS BLOB)), 0), 0)
  ) AS size
FROM sessions s
ORDER BY s.updated_at DESC
`

// gooseDBPaths 返回 Goose 的会话数据库路径（当前 XDG 路径和文档提到的旧路径）。
func gooseDBPaths(env *Env) []string {
	return []string{
		filepath.Clean(env.expand("~/.local/share/goose/sessions/sessions.db")),
		filepath.Clean(env.expand("~/Library/Application Support/Block/goose/data/sessions/sessions.db")),
	}
}

func gooseTime(sec, lastMsg int64) time.Time {
	var mt time.Time
	if sec > 0 {
		mt = time.Unix(sec, 0)
	}
	if lastMsg > 0 {
		var lm time.Time
		if lastMsg > 1e10 {
			lm = time.UnixMilli(lastMsg)
		} else {
			lm = time.Unix(lastMsg, 0)
		}
		if lm.After(mt) {
			mt = lm
		}
	}
	return mt
}

// gooseHistory 列出 Goose sessions.db 里的会话。
func gooseHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	type gooseDB struct {
		path  string
		mtime time.Time
	}
	var dbs []gooseDB
	for _, dbPath := range gooseDBPaths(env) {
		info, err := os.Lstat(dbPath)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if validatePath(dbPath, env, true) != nil {
			continue
		}
		dbs = append(dbs, gooseDB{path: dbPath, mtime: info.ModTime()})
	}
	if len(dbs) == 0 {
		return nil, nil
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return nil, errors.New(i18n.T("没有找到 sqlite3"))
	}
	var outCands []Candidate
	for _, db := range dbs {
		out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", db.path, gooseListSQL)
		if err != nil {
			return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
		}
		if len(bytes.TrimSpace(out)) == 0 {
			continue
		}
		var rows []struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			UpdatedSec int64  `json:"updated_sec"`
			LastMsg    int64  `json:"last_msg"`
			Size       int64  `json:"size"`
		}
		if err := json.Unmarshal(out, &rows); err != nil {
			return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
		}
		for _, row := range rows {
			if row.Size <= 0 || !gooseSessionIDRe.MatchString(row.ID) {
				continue
			}
			mt := gooseTime(row.UpdatedSec, row.LastMsg)
			if mt.IsZero() {
				mt = db.mtime
			}
			title := row.Title
			if title == "" {
				title = mt.Local().Format(i18n.T("1月2日 15:04"))
			}
			outCands = append(outCands, Candidate{
				Path: db.path, Key: env.pretty(db.path) + "#" + row.ID, Target: Whole, Confirm: true,
				Title: title, Group: "Goose", ModTime: mt, Size: row.Size,
			})
		}
	}
	return outCands, nil
}

// gooseDelete 删除会话记录并压缩数据库。
func gooseDelete(ctx context.Context, env *Env, it Item) Outcome {
	id, ok := keySessionID(it.Key, gooseSessionIDRe)
	if !ok {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}
	}
	freed, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, it.Path, gooseDeleteTxSQL(id))
	if delErr != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
	}
	if compactErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但压缩数据库失败：") + compactErr.Error(), Freed: freed}
	}
	return Outcome{Status: StatusDone, Freed: freed}
}

// gooseDeleteTxSQL 生成删除 Goose 会话及其关联行的 SQL（messages 没有级联，要先删）。
func gooseDeleteTxSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
DELETE FROM messages WHERE session_id='%[1]s';
DELETE FROM usage_ledger WHERE session_id='%[1]s';
DELETE FROM session_tags WHERE session_id='%[1]s';
DELETE FROM sessions WHERE id='%[1]s';
COMMIT;
`, escaped)
}

// continueSessionIDRe 匹配 Continue 的会话编号。
var continueSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// continueDate 解析 sessions.json 里的 dateCreated（毫秒字符串、Unix 时间戳或 ISO 字符串）。
func continueDate(raw json.RawMessage) time.Time {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return time.Time{}
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if json.Unmarshal(raw, &str) != nil {
			return time.Time{}
		}
		s = strings.TrimSpace(str)
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return kimiCodeUnixTime(n)
}

// continueHistory 列出 ~/.continue/sessions/<id>.json；标题优先用 sessions.json 里的元数据。
func continueHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.continue/sessions"))
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	type meta struct {
		Title     string
		DateAdded time.Time
	}
	index := map[string]meta{}
	indexPath := filepath.Join(root, "sessions.json")
	if info, err := os.Lstat(indexPath); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && info.Size() <= 16<<20 && validatePath(indexPath, env, true) == nil {
		if data, err := os.ReadFile(indexPath); err == nil {
			var list []struct {
				SessionID       string          `json:"sessionId"`
				LegacySessionID string          `json:"session_id"`
				Title           string          `json:"title"`
				DateCreated     json.RawMessage `json:"dateCreated"`
			}
			if json.Unmarshal(data, &list) == nil {
				for _, e := range list {
					id := e.SessionID
					if id == "" {
						id = e.LegacySessionID
					}
					if id != "" {
						index[id] = meta{Title: e.Title, DateAdded: continueDate(e.DateCreated)}
					}
				}
			}
		}
	}
	var out []Candidate
	for _, e := range entries {
		name := e.Name()
		if name == "sessions.json" || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !continueSessionIDRe.MatchString(id) {
			continue
		}
		p := filepath.Join(root, name)
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if validatePath(p, env, true) != nil {
			continue
		}
		mt := info.ModTime()
		m := index[id]
		if mt.IsZero() && !m.DateAdded.IsZero() {
			mt = m.DateAdded
		}
		title := strings.TrimSpace(m.Title)
		if title == "" && info.Size() <= 1<<20 {
			if data, err := os.ReadFile(p); err == nil {
				var st struct {
					SessionID string `json:"sessionId"`
					Title     string `json:"title"`
				}
				if json.Unmarshal(data, &st) == nil && (st.SessionID == "" || st.SessionID == id) {
					title = strings.TrimSpace(st.Title)
				}
			}
		}
		if title == "" {
			title = mt.Local().Format(i18n.T("1月2日 15:04"))
		}
		out = append(out, Candidate{
			Path: p, Target: Whole, Confirm: true, Title: title, Group: "Continue",
			ModTime: mt, Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		})
	}
	return out, nil
}

// continueDelete 把会话文件移到废纸篓，并从 sessions.json 里删掉对应条目。
func continueDelete(ctx context.Context, env *Env, it Item) Outcome {
	root := filepath.Clean(env.expand("~/.continue/sessions"))
	rel, err := filepath.Rel(root, it.Path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	if strings.ContainsRune(rel, filepath.Separator) || !strings.HasSuffix(rel, ".json") {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	id := strings.TrimSuffix(rel, ".json")
	if id == "sessions" || !continueSessionIDRe.MatchString(id) {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	if err := MoveToTrash(ctx, env, it.Path); err != nil {
		return Outcome{Status: StatusFailed, Reason: reasonOf(err)}
	}
	if err := continueRemoveIndexEntry(env, id); err != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已移走，但更新会话索引失败：") + err.Error()}
	}
	return Outcome{Status: StatusDone, Reason: i18n.T("已移到废纸篓")}
}

// continueRemoveIndexEntry 从 ~/.continue/sessions/sessions.json 里删掉该会话的条目。
func continueRemoveIndexEntry(env *Env, id string) error {
	root := filepath.Clean(env.expand("~/.continue/sessions"))
	indexPath := filepath.Join(root, "sessions.json")
	info, err := os.Lstat(indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || validatePath(indexPath, env, true) != nil {
		return nil
	}
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return err
	}
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	kept := make([]json.RawMessage, 0, len(list))
	removed := false
	for _, raw := range list {
		var e struct {
			SessionID       string `json:"sessionId"`
			LegacySessionID string `json:"session_id"`
		}
		if json.Unmarshal(raw, &e) == nil && (e.SessionID == id || e.LegacySessionID == id) {
			removed = true
			continue
		}
		kept = append(kept, raw)
	}
	if !removed {
		return nil
	}
	out, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, ".vole-continue-index-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(out); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, indexPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// clineSessionIDRe 匹配 Cline SDK 的会话编号。
var clineSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const clineListSQL = `
SELECT
  s.session_id AS id,
  COALESCE(s.prompt, '') AS prompt,
  COALESCE(s.metadata_json, '') AS metadata_json,
  COALESCE(s.started_at, '') AS started_at,
  COALESCE(s.ended_at, '') AS ended_at,
  COALESCE(s.updated_at, '') AS updated_at,
  COALESCE(s.parent_session_id, '') AS parent_id,
  COALESCE(s.is_subagent, 0) AS is_subagent,
  (length(CAST(COALESCE(s.prompt, '') AS BLOB)) + COALESCE(length(CAST(s.metadata_json AS BLOB)), 0)) AS row_size
FROM sessions s
ORDER BY s.updated_at DESC
`

// clineTitle 按 metadata_json / manifest / prompt 的顺序取标题。
func clineTitle(env *Env, dir, id, prompt, metaJSON string) string {
	type titleMeta struct {
		Title    string `json:"title"`
		Metadata struct {
			Title string `json:"title"`
		} `json:"metadata"`
	}
	pick := func(raw string) string {
		var m titleMeta
		if raw == "" || json.Unmarshal([]byte(raw), &m) != nil {
			return ""
		}
		if t := strings.TrimSpace(m.Metadata.Title); t != "" {
			return t
		}
		return strings.TrimSpace(m.Title)
	}
	if t := pick(metaJSON); t != "" {
		return t
	}
	manifest := filepath.Join(dir, id+".json")
	if info, err := os.Lstat(manifest); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && info.Size() <= 1<<20 && validatePath(manifest, env, true) == nil {
		if data, err := os.ReadFile(manifest); err == nil {
			if t := pick(string(data)); t != "" {
				return t
			}
		}
	}
	p := strings.TrimSpace(prompt)
	if i := strings.IndexAny(p, "\r\n"); i >= 0 {
		p = strings.TrimSpace(p[:i])
	}
	if r := []rune(p); len(r) > 120 {
		p = string(r[:120])
	}
	return p
}

// clineHistory 列出 ~/.cline/data/db/sessions.db 里的根会话；子会话随根会话一起删除，大小按整棵树累加。
func clineHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	dbPath := filepath.Clean(env.expand("~/.cline/data/db/sessions.db"))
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
	out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", dbPath, clineListSQL)
	if err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID         string `json:"id"`
		Prompt     string `json:"prompt"`
		Metadata   string `json:"metadata_json"`
		StartedAt  string `json:"started_at"`
		EndedAt    string `json:"ended_at"`
		UpdatedAt  string `json:"updated_at"`
		ParentID   string `json:"parent_id"`
		IsSubagent int    `json:"is_subagent"`
		RowSize    int64  `json:"row_size"`
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, errors.New(i18n.T("无法读取对话数据库：") + err.Error())
	}
	sessionsRoot := filepath.Clean(env.expand("~/.cline/data/sessions"))
	dirSize := func(id string) int64 {
		dir := filepath.Join(sessionsRoot, id)
		di, err := os.Lstat(dir)
		if err != nil || !di.IsDir() || di.Mode()&os.ModeSymlink != 0 || validatePath(dir, env, true) != nil {
			return 0
		}
		n, err := diskUsage(ctx, dir)
		if err != nil {
			return 0
		}
		return n
	}
	type node struct {
		row      int
		size     int64
		children []int
	}
	byID := map[string]int{}
	for i, row := range rows {
		if clineSessionIDRe.MatchString(row.ID) {
			byID[row.ID] = i
		}
	}
	nodes := make([]node, len(rows))
	for i := range rows {
		nodes[i] = node{row: i, size: rows[i].RowSize + dirSize(rows[i].ID)}
	}
	for i, row := range rows {
		if row.ParentID == "" {
			continue
		}
		if p, ok := byID[row.ParentID]; ok {
			nodes[p].children = append(nodes[p].children, i)
		}
	}
	var treeSize func(int, map[int]bool) int64
	treeSize = func(i int, seen map[int]bool) int64 {
		if seen[i] {
			return 0
		}
		seen[i] = true
		total := nodes[i].size
		for _, c := range nodes[i].children {
			total += treeSize(c, seen)
		}
		return total
	}
	var outCands []Candidate
	for i, row := range rows {
		if !clineSessionIDRe.MatchString(row.ID) {
			continue
		}
		if row.ParentID != "" {
			if _, ok := byID[row.ParentID]; ok {
				continue // 子会话跟随根会话列出
			}
		}
		size := treeSize(i, map[int]bool{})
		if size <= 0 {
			continue
		}
		mt := kiroTime(row.UpdatedAt)
		if mt.IsZero() {
			mt = kiroTime(row.EndedAt)
		}
		if mt.IsZero() {
			mt = kiroTime(row.StartedAt)
		}
		if mt.IsZero() {
			mt = info.ModTime()
		}
		title := clineTitle(env, filepath.Join(sessionsRoot, row.ID), row.ID, row.Prompt, row.Metadata)
		if title == "" {
			title = mt.Local().Format(i18n.T("1月2日 15:04"))
		}
		outCands = append(outCands, Candidate{
			Path: dbPath, Key: env.pretty(dbPath) + "#" + row.ID, Target: Whole, Confirm: true,
			Title: title, Group: "Cline", ModTime: mt, Size: size,
		})
	}
	return outCands, nil
}

// clineDelete 删除会话及其子会话记录、清理关联表和会话目录，并压缩数据库。
func clineDelete(ctx context.Context, env *Env, it Item) Outcome {
	id, ok := keySessionID(it.Key, clineSessionIDRe)
	if !ok {
		return Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}
	}
	sqlite, err := env.LookPath("sqlite3")
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}
	}
	out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".bail on", "-cmd", ".timeout 5000", it.Path, clineDescendantsSQL(id))
	if err != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + err.Error()}
	}
	ids := []string{id}
	seen := map[string]bool{id: true}
	if len(bytes.TrimSpace(out)) > 0 {
		var rows []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(out, &rows); err != nil {
			return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + err.Error()}
		}
		for _, row := range rows {
			if clineSessionIDRe.MatchString(row.ID) && !seen[row.ID] {
				seen[row.ID] = true
				ids = append(ids, row.ID)
			}
		}
	}
	freed, delErr, compactErr := sqliteDeleteCompact(ctx, env, sqlite, it.Path, clineDeleteTxSQL(ids))
	if delErr != nil {
		return Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + delErr.Error(), Freed: freed}
	}
	fileFreed, fileErr := clineRemoveSessionDirs(ctx, env, ids)
	freed += fileFreed
	if compactErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但压缩数据库失败：") + compactErr.Error(), Freed: freed}
	}
	if fileErr != nil {
		return Outcome{Status: StatusDone, Reason: i18n.T("已删除，但清理会话文件失败：") + fileErr.Error(), Freed: freed}
	}
	return Outcome{Status: StatusDone, Freed: freed}
}

// clineDescendantsSQL 递归找出目标会话及所有后代会话。
func clineDescendantsSQL(id string) string {
	escaped := strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`
WITH RECURSIVE tree(id) AS (
  SELECT session_id FROM sessions WHERE session_id='%[1]s'
  UNION ALL
  SELECT s.session_id FROM sessions s JOIN tree ON s.parent_session_id = tree.id
)
SELECT id FROM tree;
`, escaped)
}

// clineDeleteTxSQL 生成删除 Cline 会话树的 SQL（子会话没有外键级联，要显式删）。
func clineDeleteTxSQL(ids []string) string {
	var quoted []string
	for _, id := range ids {
		quoted = append(quoted, "'"+strings.ReplaceAll(id, "'", "''")+"'")
	}
	list := strings.Join(quoted, ",")
	return fmt.Sprintf(`
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
UPDATE schedule_executions SET session_id=NULL WHERE session_id IN (%[1]s);
DELETE FROM subagent_spawn_queue WHERE root_session_id IN (%[1]s);
DELETE FROM sessions WHERE session_id IN (%[1]s);
COMMIT;
`, list)
}

// clineRemoveSessionDirs 删除会话树对应的 ~/.cline/data/sessions/<id>/ 目录。
func clineRemoveSessionDirs(ctx context.Context, env *Env, ids []string) (int64, error) {
	root := filepath.Clean(env.expand("~/.cline/data/sessions"))
	var freed int64
	var firstErr error
	for _, id := range ids {
		dir := filepath.Join(root, id)
		info, err := os.Lstat(dir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || validatePath(dir, env, true) != nil {
			continue
		}
		size, err := diskUsage(ctx, dir)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := removeAllWritable(dir); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		freed += size
	}
	return freed, firstErr
}
