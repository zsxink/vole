// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteVacuumCheckAndRun(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	h.write("Library/Mail/V10/MailData/Envelope Index", "SQLite format 3\x00"+strings.Repeat("x", 100))
	h.reply("pgrep", "", 1)
	h.on("sqlite3", func(args []string) (string, int, error) {
		sql := args[len(args)-1]
		switch {
		case strings.Contains(sql, "page_count"):
			return "1000\n100\n4096\n", 0, nil // freelist 10% > 5%
		case strings.Contains(sql, "integrity_check"):
			return "ok\n", 0, nil
		case strings.Contains(sql, "VACUUM"):
			return "", 0, nil
		}
		return "", 1, nil
	})
	c := checkSQLiteVacuum(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.Size != 100*4096 {
		t.Fatalf("check = %+v", c)
	}
	if got := h.calls("sqlite3")[0].args; got[0] != "-readonly" {
		t.Fatalf("检查必须 -readonly：%v", got)
	}
	o := runSQLiteVacuum(context.Background(), h.env, c)
	if o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
	// 执行前复核 busy apps
	h2 := newHarness(t)
	h2.tools["sqlite3"] = "/usr/bin/sqlite3"
	h2.write("Library/Mail/V10/MailData/Envelope Index", "SQLite format 3\x00xxxx")
	h2.reply("pgrep", "123\n", 0)
	if c := checkSQLiteVacuum(context.Background(), h2.env); c.Status != StatusSkipped || !strings.Contains(c.Note, "Mail") {
		t.Fatalf("运行中 app 应跳过：%+v", c)
	}
}

func TestSQLiteVacuumCheckQueryFailure(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	h.write("Library/Safari/History.db", "SQLite format 3\x00xxxx")
	h.reply("pgrep", "", 1)
	h.on("sqlite3", func(args []string) (string, int, error) { return "Error: database disk image is malformed", 1, nil })
	if c := checkSQLiteVacuum(context.Background(), h.env); c.Status != StatusFailed {
		t.Fatalf("查询失败应 failed：%+v", c)
	}
}

func TestQuarantineCleanup(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2", "SQLite format 3\x00xxxx")
	h.reply("sqlite3", "3\n", 0)
	c := checkQuarantineCleanup(context.Background(), h.env)
	if c.Status != StatusReady || c.Size != int64(len("SQLite format 3\x00xxxx")) || !strings.Contains(c.Note, "3") {
		t.Fatalf("check = %+v", c)
	}
	h.on("sqlite3", func(args []string) (string, int, error) {
		if strings.Contains(args[len(args)-1], "DELETE") {
			os.Truncate(db, 0)
			return "", 0, nil
		}
		return "3\n", 0, nil
	})
	if o := runQuarantineCleanup(context.Background(), h.env, c); o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestNotificationAndCoreDuetThresholds(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Group Containers/group.com.apple.usernoted/db2/db", "SQLite format 3\x00")
	os.Truncate(db, 0)
	f, _ := os.OpenFile(db, os.O_WRONLY, 0)
	f.Truncate(60 << 20)
	f.Close() // 稀疏文件造到 60MB
	c := checkNotificationCleanup(context.Background(), h.env)
	if c.Status != StatusReady || c.Size != 60<<20 || c.snapshot != db {
		t.Fatalf("check = %+v", c)
	}
	h.on("sqlite3", func(args []string) (string, int, error) { os.Truncate(db, 0); return "", 0, nil })
	if o := runNotificationCleanup(context.Background(), h.env, c); o.Status != StatusApplied || o.Freed != 60<<20 {
		t.Fatalf("outcome = %+v", o)
	}
	if len(h.calls("launchctl")) != 1 {
		t.Fatalf("应尝试重启通知代理：%v", h.calls("launchctl"))
	}

	h2 := newHarness(t)
	h2.tools["sqlite3"] = "/usr/bin/sqlite3"
	kd := h2.write("Library/Application Support/Knowledge/knowledgeC.db", "SQLite format 3\x00")
	os.Truncate(kd, 0)
	f2, _ := os.OpenFile(kd, os.O_WRONLY, 0)
	f2.Truncate(120 << 20)
	f2.Close()
	if c := checkCoreduetCleanup(context.Background(), h2.env); c.Status != StatusReady || c.Size != 120<<20 {
		t.Fatalf("check = %+v", c)
	}
}

func TestNotificationPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限限制")
	}
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Group Containers/group.com.apple.usernoted/db2/db", "SQLite format 3\x00")
	os.Chmod(filepath.Dir(db), 0)
	defer os.Chmod(filepath.Dir(db), 0o755)
	if c := checkNotificationCleanup(context.Background(), h.env); c.Status != StatusUnavailable || !strings.Contains(c.Note, "完全磁盘访问") {
		t.Fatalf("权限错误应 unavailable：%+v", c)
	}
}

func TestCoreDuetPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限限制")
	}
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Application Support/Knowledge/knowledgeC.db", "SQLite format 3\x00")
	// os.Stat 对 chmod 000 的文件本身仍会成功（只需要上级目录可进入），
	// 所以像通知库测试一样锁住上级目录，才能触发 fs.ErrPermission。
	dir := filepath.Dir(db)
	os.Chmod(dir, 0)
	defer os.Chmod(dir, 0o755)
	if c := checkCoreduetCleanup(context.Background(), h.env); c.Status != StatusUnavailable || !strings.Contains(c.Note, "完全磁盘访问") {
		t.Fatalf("权限错误应 unavailable：%+v", c)
	}
}
