// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"strings"
	"testing"
)

func TestDiskVerify(t *testing.T) {
	h := newHarness(t)
	c := checkDiskVerify(context.Background(), h.env)
	if c.Status != StatusReady {
		t.Fatalf("check = %+v", c)
	}
	h.reply("diskutil", "Verifying volume \"/\"\nThe volume / appears to be OK.\n", 0)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusUnchanged {
		t.Fatalf("OK 应 unchanged：%+v", o)
	}
	h.reply("diskutil", "error: could not verify volume\n", 0)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusAttention {
		t.Fatalf("error 应 attention：%+v", o)
	}
	h.reply("diskutil", "Permission denied\n", 1)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusFailed || !strings.Contains(o.Note, "Permission denied") {
		t.Fatalf("退出非 0 应 failed：%+v", o)
	}
	h.reply("diskutil", "something unexpected\n", 0)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusFailed {
		t.Fatalf("无法识别应 failed：%+v", o)
	}
	h.on("diskutil", func(args []string) (string, int, error) { return "", -1, context.DeadlineExceeded })
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusFailed || !strings.Contains(o.Note, "超时") {
		t.Fatalf("超时应 failed：%+v", o)
	}
}

func TestLoginItemsAudit(t *testing.T) {
	h := newHarness(t)
	existing := h.mkdir("Applications/Existing.app")
	h.on("osascript", func(args []string) (string, int, error) {
		if args[0] != "-e" || args[1] != loginItemsScript {
			return "", 1, nil
		}
		return "Existing\t" + existing + "\nMissing\t/Applications/Missing.app\nByName\t\n", 0, nil
	})
	h.on("mdfind", func(args []string) (string, int, error) { return "", 0, nil })
	h.on("plutil", func(args []string) (string, int, error) { return "", 1, nil })
	c := checkLoginItemsAudit(context.Background(), h.env)
	if c.Status != StatusAttention || len(c.Detail) != 2 || c.Detail[0] != "Missing" || c.Detail[1] != "ByName" {
		t.Fatalf("check = %+v", c)
	}

	h2 := newHarness(t)
	h2.on("osascript", func(args []string) (string, int, error) { return "", -1, context.DeadlineExceeded })
	if c := checkLoginItemsAudit(context.Background(), h2.env); c.Status != StatusUnavailable {
		t.Fatalf("超时应 unavailable：%+v", c)
	}
	h3 := newHarness(t)
	h3.on("osascript", func(args []string) (string, int, error) {
		return "Not authorized to send Apple events", 1, nil
	})
	if c := checkLoginItemsAudit(context.Background(), h3.env); c.Status != StatusFailed {
		t.Fatalf("权限被拒应 failed：%+v", c)
	}
	h4 := newHarness(t)
	h4.on("osascript", func(args []string) (string, int, error) { return "", 0, nil })
	if c := checkLoginItemsAudit(context.Background(), h4.env); c.Status != StatusUnchanged {
		t.Fatalf("空应 unchanged：%+v", c)
	}
}

func TestLaunchAgentsCleanup(t *testing.T) {
	h := newHarness(t)
	h.write("Library/LaunchAgents/com.example.gone.plist", "x")
	h.write("Library/LaunchAgents/com.example.ok.plist", "x")
	h.on("PlistBuddy", func(args []string) (string, int, error) {
		file := args[len(args)-1]
		cmd := args[1]
		switch {
		case strings.Contains(file, "gone") && cmd == "Print :Program":
			return "/Applications/Gone.app/Contents/MacOS/Gone\n", 0, nil
		case strings.Contains(file, "gone") && cmd == "Print :Label":
			return "com.example.gone\n", 0, nil
		case strings.Contains(file, "ok") && cmd == "Print :Program":
			return "/bin/ls\n", 0, nil
		case strings.Contains(file, "ok") && cmd == "Print :Label":
			return "com.example.ok\n", 0, nil
		}
		return "", 1, nil
	})
	c := checkLaunchAgentsCleanup(context.Background(), h.env)
	if c.Status != StatusAttention || len(c.Detail) != 1 || !strings.Contains(c.Detail[0], "com.example.gone") || !strings.Contains(c.Detail[0], "/Applications/Gone.app/Contents/MacOS/Gone") {
		t.Fatalf("check = %+v", c)
	}
}

func TestAllTasksRegistered(t *testing.T) {
	if len(impls) != 21 {
		t.Fatalf("注册了 %d 个任务，要 21", len(impls))
	}
	for _, task := range catalog {
		im, ok := impls[task.ID]
		if !ok || im.check == nil {
			t.Fatalf("%s 没有 check", task.ID)
		}
		switch {
		case task.Group == GroupAdmin:
			if im.admin == nil || im.run != nil {
				t.Fatalf("%s 应只有 admin", task.ID)
			}
		case !task.Actionable:
			if im.run != nil {
				t.Fatalf("%s 是只读检查，不应有 run", task.ID)
			}
		default:
			if im.run == nil {
				t.Fatalf("%s 缺少 run", task.ID)
			}
		}
	}
}
