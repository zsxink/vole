// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"vole/internal/core/fsops"
	"vole/internal/i18n"
)

const sqliteMagic = "SQLite format 3\x00"

const (
	sqliteVacuumMaxSize   = 100 << 20 // 超过 100 MB 的数据库按策略跳过
	notificationMinSize   = 50 << 20  // 通知数据库达到 50 MB 才清理
	coreduetMinSize       = 100 << 20 // 使用记录数据库达到 100 MB 才清理
	sqliteStatsSQL        = "PRAGMA page_count; PRAGMA freelist_count; PRAGMA page_size;"
	sqliteVacuumSQL       = "VACUUM;"
	sqliteIntegritySQL    = "PRAGMA integrity_check;"
	quarantineCountSQL    = "SELECT COUNT(*) FROM LSQuarantineEvent;"
	quarantineDeleteSQL   = "DELETE FROM LSQuarantineEvent; VACUUM;"
	notificationDeleteSQL = "DELETE FROM record WHERE delivered_date < strftime('%s','now','-30 days') - strftime('%s','2001-01-01'); VACUUM;"
	coreduetDeleteSQL     = "DELETE FROM ZOBJECT WHERE ZCREATIONDATE < (strftime('%s','now','-90 days') - strftime('%s','2001-01-01')); VACUUM;"
)

func init() {
	register("sqlite_vacuum", impl{check: checkSQLiteVacuum, run: runSQLiteVacuum})
	register("quarantine_cleanup", impl{check: checkQuarantineCleanup, run: runQuarantineCleanup})
	register("notification_cleanup", impl{check: checkNotificationCleanup, run: runNotificationCleanup})
	register("coreduet_cleanup", impl{check: checkCoreduetCleanup, run: runCoreduetCleanup})
}

// sqliteBinary 找 sqlite3 可执行文件。
func sqliteBinary(env *Env) (string, bool) {
	p, err := env.LookPath("sqlite3")
	if err != nil || p == "" {
		return "", false
	}
	return p, true
}

// sqliteRead 以只读方式跑一条 SQL，返回去掉首尾空白的输出。
func sqliteRead(ctx context.Context, env *Env, sqlite, db, sql string, timeout time.Duration) (string, error) {
	out, exit, err := env.runTimeout(ctx, timeout, sqlite, "-readonly", db, sql)
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", fmt.Errorf("sqlite3 exit %d: %s", exit, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// sqliteWrite 对数据库执行一条会修改文件的 SQL。
func sqliteWrite(ctx context.Context, env *Env, sqlite, db, sql string, timeout time.Duration) error {
	out, exit, err := env.runTimeout(ctx, timeout, sqlite, db, sql)
	if err != nil {
		return err
	}
	if exit != 0 {
		return fmt.Errorf("sqlite3 exit %d: %s", exit, strings.TrimSpace(string(out)))
	}
	return nil
}

// runningApps 用 /usr/bin/pgrep -x 逐个检查进程名，返回正在运行的名字。
func runningApps(ctx context.Context, env *Env, names ...string) ([]string, error) {
	var busy []string
	for _, name := range names {
		_, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/pgrep", "-x", name)
		if err != nil {
			return nil, err
		}
		switch exit {
		case 0:
			busy = append(busy, name)
		case 1:
			// 没有匹配的进程
		default:
			return nil, fmt.Errorf("pgrep %s exit %d", name, exit)
		}
	}
	return busy, nil
}

// fileSize 返回文件大小；读不到时为 0。
func fileSize(p string) int64 {
	info, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return info.Size()
}

// sqliteCandidates 列出可能值得压缩的数据库，去重后按路径排序。
func sqliteCandidates(env *Env) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	matches, _ := filepath.Glob(env.expand("~/Library/Mail/V*/MailData/Envelope Index*"))
	for _, p := range matches {
		base := filepath.Base(p)
		if strings.HasSuffix(base, "-wal") || strings.HasSuffix(base, "-shm") {
			continue
		}
		add(p)
	}
	for _, raw := range []string{"~/Library/Messages/chat.db", "~/Library/Safari/History.db", "~/Library/Safari/TopSites.db"} {
		add(env.expand(raw))
	}
	sort.Strings(out)
	return out
}

// isRegularFile 报告路径（不跟随 symlink）是否是普通文件。
func isRegularFile(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode().IsRegular()
}

// hasSQLiteHeader 读文件前 16 字节，判断是不是 SQLite 数据库。
func hasSQLiteHeader(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(sqliteMagic))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	return string(buf) == sqliteMagic
}

// sqliteStats 读取 page_count、freelist_count、page_size。
func sqliteStats(ctx context.Context, env *Env, sqlite, db string) (pageCount, freelist, pageSize int64, ok bool) {
	out, err := sqliteRead(ctx, env, sqlite, db, sqliteStatsSQL, 5*time.Second)
	if err != nil {
		return 0, 0, 0, false
	}
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) != 3 {
		return 0, 0, 0, false
	}
	vals := make([]int64, 3)
	for i, line := range lines {
		v, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return 0, 0, 0, false
		}
		vals[i] = v
	}
	return vals[0], vals[1], vals[2], true
}

// checkSQLiteVacuum 检查 Mail、Safari、Messages 的数据库碎片率是否值得压缩。
func checkSQLiteVacuum(ctx context.Context, env *Env) Check {
	sqlite, ok := sqliteBinary(env)
	if !ok {
		return Check{Status: StatusUnavailable, Note: i18n.T("没有找到 sqlite3")}
	}
	busy, err := runningApps(ctx, env, "Mail", "Safari", "Messages")
	if err != nil {
		return Check{Status: StatusFailed, Note: i18n.T("无法检查正在运行的 app：") + err.Error()}
	}
	if len(busy) > 0 {
		return Check{Status: StatusSkipped, Note: i18n.Tf("请先退出 %s", strings.Join(busy, i18n.T("、")))}
	}

	var files []fileID
	var sizeEst int64
	var failedN, policySkipped, optimal int
	for _, p := range sqliteCandidates(env) {
		f, ok := statFile(p)
		if !ok || !isRegularFile(p) {
			continue
		}
		if fsops.CheckPath(p, env.Home) != nil {
			continue
		}
		if !hasSQLiteHeader(p) {
			continue
		}
		if f.size > sqliteVacuumMaxSize {
			policySkipped++
			continue
		}
		pageCount, freelist, pageSize, ok := sqliteStats(ctx, env, sqlite, p)
		if !ok {
			failedN++
			continue
		}
		if pageCount == 0 || freelist*100 < pageCount*5 {
			optimal++
			continue
		}
		files = append(files, f)
		sizeEst += freelist * pageSize
	}

	if len(files) > 0 {
		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, env.pretty(f.path))
		}
		return Check{
			Status: StatusReady,
			Size:   sizeEst,
			Note:   i18n.Tf("%d 个数据库可压缩", len(files)),
			Detail: capDetail(paths, 50),
			files:  files,
		}
	}
	switch {
	case failedN > 0:
		return Check{Status: StatusFailed, Note: i18n.Tf("%d 个数据库检查失败", failedN)}
	case policySkipped > 0:
		return Check{Status: StatusUnchanged, Note: i18n.Tf("%d 个数据库超过 100 MB，已跳过", policySkipped)}
	case optimal > 0:
		return Check{Status: StatusUnchanged, Note: i18n.T("数据库已是最优")}
	default:
		return Check{Status: StatusUnchanged, Note: i18n.T("没有需要压缩的数据库")}
	}
}

// runSQLiteVacuum 重新确认条件后对候选数据库执行 VACUUM。
func runSQLiteVacuum(ctx context.Context, env *Env, c Check) Outcome {
	sqlite, ok := sqliteBinary(env)
	if !ok {
		return Outcome{Status: StatusFailed, Note: i18n.T("没有找到 sqlite3")}
	}
	busy, err := runningApps(ctx, env, "Mail", "Safari", "Messages")
	if err != nil {
		return Outcome{Status: StatusFailed, Note: i18n.T("无法检查正在运行的 app：") + err.Error()}
	}
	if len(busy) > 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.Tf("请先退出 %s", strings.Join(busy, i18n.T("、")))}
	}

	var vacuumed, failedN int
	var freed int64
	for _, f := range c.files {
		p := f.path
		pageCount, freelist, _, ok := sqliteStats(ctx, env, sqlite, p)
		if !ok {
			failedN++
			continue
		}
		if pageCount == 0 || freelist*100 < pageCount*5 {
			continue
		}
		out, err := sqliteRead(ctx, env, sqlite, p, sqliteIntegritySQL, 10*time.Second)
		if err != nil || out != "ok" {
			failedN++
			continue
		}
		before := fileSize(p)
		if err := sqliteWrite(ctx, env, sqlite, p, sqliteVacuumSQL, 20*time.Second); err != nil {
			failedN++
			continue
		}
		vacuumed++
		if d := before - fileSize(p); d > 0 {
			freed += d
		}
	}

	switch {
	case failedN > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("压缩了 %d 个数据库，%d 个失败", vacuumed, failedN), Freed: freed}
	case vacuumed > 0:
		return Outcome{Status: StatusApplied, Freed: freed}
	default:
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
}

// quarantineCount 读取隔离数据库里的记录数。
func quarantineCount(ctx context.Context, env *Env, sqlite, db string) (int64, error) {
	out, err := sqliteRead(ctx, env, sqlite, db, quarantineCountSQL, 5*time.Second)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// checkQuarantineCleanup 检查 Gatekeeper 下载隔离记录。
func checkQuarantineCleanup(ctx context.Context, env *Env) Check {
	sqlite, ok := sqliteBinary(env)
	if !ok {
		return Check{Status: StatusUnavailable, Note: i18n.T("没有找到 sqlite3")}
	}
	db := env.expand("~/Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2")
	f, ok := statFile(db)
	if !ok || !isRegularFile(db) || fsops.CheckPath(db, env.Home) != nil {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有隔离数据库")}
	}
	n, err := quarantineCount(ctx, env, sqlite, db)
	if err != nil {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取隔离数据库")}
	}
	if n == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("隔离数据库已经是空的")}
	}
	return Check{
		Status: StatusReady,
		Size:   fileSize(db),
		Note:   i18n.Tf("%d 条 Gatekeeper 下载记录", n),
		files:  []fileID{f},
	}
}

// runQuarantineCleanup 清空隔离数据库并压缩。
func runQuarantineCleanup(ctx context.Context, env *Env, c Check) Outcome {
	sqlite, ok := sqliteBinary(env)
	if !ok {
		return Outcome{Status: StatusFailed, Note: i18n.T("没有找到 sqlite3")}
	}
	if len(c.files) == 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
	db := c.files[0].path
	n, err := quarantineCount(ctx, env, sqlite, db)
	if err != nil {
		return Outcome{Status: StatusFailed, Note: i18n.T("无法读取隔离数据库")}
	}
	if n == 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
	before := fileSize(db)
	if err := sqliteWrite(ctx, env, sqlite, db, quarantineDeleteSQL, 20*time.Second); err != nil {
		return Outcome{Status: StatusFailed, Note: i18n.T("清理隔离数据库失败")}
	}
	freed := before - fileSize(db)
	if freed < 0 {
		freed = 0
	}
	return Outcome{Status: StatusApplied, Freed: freed}
}

// notificationDBPath 找通知中心数据库：优先 Group Containers，其次 DARWIN_USER_DIR。
// 权限错误也算「找到」，留给调用方用 os.Stat 报不可用。
func notificationDBPath(ctx context.Context, env *Env) (string, bool) {
	exists := func(p string) bool {
		_, err := os.Lstat(p)
		return err == nil || errors.Is(err, fs.ErrPermission)
	}
	primary := env.expand("~/Library/Group Containers/group.com.apple.usernoted/db2/db")
	if exists(primary) {
		return primary, true
	}
	out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/getconf", "DARWIN_USER_DIR")
	if err != nil || exit != 0 {
		return "", false
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", false
	}
	p := filepath.Join(dir, "com.apple.notificationcenter", "db2", "db")
	if exists(p) {
		return p, true
	}
	return "", false
}

// checkNotificationCleanup 检查通知中心数据库大小。
func checkNotificationCleanup(ctx context.Context, env *Env) Check {
	if _, ok := sqliteBinary(env); !ok {
		return Check{Status: StatusUnavailable, Note: i18n.T("没有找到 sqlite3")}
	}
	db, ok := notificationDBPath(ctx, env)
	if !ok {
		return Check{Status: StatusUnavailable, Note: i18n.T("找不到通知中心数据库")}
	}
	info, err := os.Stat(db)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return Check{Status: StatusUnavailable, Note: i18n.T("无法读取通知数据库（可能需要完全磁盘访问）")}
		}
		return Check{Status: StatusFailed, Note: i18n.T("无法读取通知数据库")}
	}
	size := info.Size()
	if size < notificationMinSize {
		return Check{Status: StatusUnchanged, Note: i18n.Tf("通知数据库正常（%s）", humanSize(size))}
	}
	return Check{
		Status:   StatusReady,
		Size:     size,
		Note:     i18n.Tf("通知数据库较大（%s），将清理 30 天前的已送达通知", humanSize(size)),
		snapshot: db,
	}
}

// runNotificationCleanup 清理 30 天前的已送达通知并重启通知代理。
func runNotificationCleanup(ctx context.Context, env *Env, c Check) Outcome {
	sqlite, ok := sqliteBinary(env)
	if !ok {
		return Outcome{Status: StatusFailed, Note: i18n.T("没有找到 sqlite3")}
	}
	db := c.snapshot
	before := fileSize(db)
	if err := sqliteWrite(ctx, env, sqlite, db, notificationDeleteSQL, 20*time.Second); err != nil {
		return Outcome{Status: StatusFailed, Note: i18n.T("数据库忙或被锁")}
	}
	env.runTimeout(ctx, 5*time.Second, "/bin/launchctl", "kill", "SIGTERM", fmt.Sprintf("gui/%d/com.apple.notificationcenterui.agent", env.UID))
	freed := before - fileSize(db)
	if freed < 0 {
		freed = 0
	}
	return Outcome{Status: StatusApplied, Freed: freed}
}

// totalSize 返回 db 与 -wal、-shm 的大小和；任一项 os.Stat 权限错误时返回该错误。
func totalSize(db string) (int64, error) {
	var total int64
	for _, p := range []string{db, db + "-wal", db + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return 0, err
			}
			continue
		}
		total += info.Size()
	}
	return total, nil
}

// checkCoreduetCleanup 检查使用记录数据库（含 -wal、-shm）的大小。
func checkCoreduetCleanup(ctx context.Context, env *Env) Check {
	if _, ok := sqliteBinary(env); !ok {
		return Check{Status: StatusUnavailable, Note: i18n.T("没有找到 sqlite3")}
	}
	db := env.expand("~/Library/Application Support/Knowledge/knowledgeC.db")
	if _, err := os.Stat(db); err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return Check{Status: StatusUnchanged, Note: i18n.T("没有使用记录数据库")}
		case errors.Is(err, fs.ErrPermission):
			return Check{Status: StatusUnavailable, Note: i18n.T("无法读取使用记录数据库（可能需要完全磁盘访问）")}
		default:
			return Check{Status: StatusFailed, Note: i18n.T("无法读取使用记录数据库")}
		}
	}
	total, err := totalSize(db)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return Check{Status: StatusUnavailable, Note: i18n.T("无法读取使用记录数据库（可能需要完全磁盘访问）")}
		}
		return Check{Status: StatusFailed, Note: i18n.T("无法读取使用记录数据库")}
	}
	if total < coreduetMinSize {
		return Check{Status: StatusUnchanged, Note: i18n.Tf("使用记录数据库正常（%s）", humanSize(total))}
	}
	return Check{
		Status:   StatusReady,
		Size:     total,
		Note:     i18n.Tf("使用记录数据库较大（%s），将清理 90 天前的记录", humanSize(total)),
		snapshot: db,
	}
}

// runCoreduetCleanup 清理 90 天前的使用记录并压缩数据库；不碰 -wal / -shm。
func runCoreduetCleanup(ctx context.Context, env *Env, c Check) Outcome {
	sqlite, ok := sqliteBinary(env)
	if !ok {
		return Outcome{Status: StatusFailed, Note: i18n.T("没有找到 sqlite3")}
	}
	db := c.snapshot
	before, _ := totalSize(db)
	if err := sqliteWrite(ctx, env, sqlite, db, coreduetDeleteSQL, 20*time.Second); err != nil {
		return Outcome{Status: StatusFailed, Note: i18n.T("数据库忙或被锁")}
	}
	after, _ := totalSize(db)
	freed := before - after
	if freed < 0 {
		freed = 0
	}
	return Outcome{Status: StatusApplied, Freed: freed}
}
