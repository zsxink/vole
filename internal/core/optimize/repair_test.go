// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"strings"
	"testing"

	"vole/internal/i18n"
)

func TestRepairIDs(t *testing.T) {
	ids := RepairIDs()
	if strings.Join(ids, ",") != "input_method,spotlight,notifications,universal_clipboard" {
		t.Fatalf("RepairIDs = %v", ids)
	}
	ids[0] = "changed"
	if RepairIDs()[0] != "input_method" {
		t.Fatal("RepairIDs 应返回副本")
	}
}

func TestRestartRepairLaunchd(t *testing.T) {
	h := newHarness(t)
	var calls [][]string
	h.on("launchctl", func(args []string) (string, int, error) {
		calls = append(calls, append([]string(nil), args...))
		return "", 0, nil
	})
	if o := RestartRepair(context.Background(), h.env, "input_method"); o.Status != RepairRefreshed {
		t.Fatalf("input_method = %+v", o)
	}
	want := []string{
		"kickstart|-k|gui/501/com.apple.TextInputMenuAgent",
		"kickstart|-k|gui/501/com.apple.TextInputSwitcher",
	}
	if len(calls) != 2 || strings.Join(calls[0], "|") != want[0] || strings.Join(calls[1], "|") != want[1] {
		t.Fatalf("input_method calls = %v", calls)
	}

	calls = nil
	h.on("launchctl", func(args []string) (string, int, error) {
		calls = append(calls, append([]string(nil), args...))
		return "failed", 1, nil
	})
	if o := RestartRepair(context.Background(), h.env, "input_method"); o.Status != RepairFailed || o.Note != i18n.T("重启输入法失败") {
		t.Fatalf("input_method 失败 = %+v", o)
	}
	if len(calls) != 2 || strings.Join(calls[0], "|") != want[0] || strings.Join(calls[1], "|") != want[1] {
		t.Fatalf("input_method 失败时两次 kickstart 都应调用：%v", calls)
	}
	if o := RestartRepair(context.Background(), h.env, "notifications"); o.Status != RepairFailed || o.Note != i18n.T("重启通知中心失败") {
		t.Fatalf("notifications 失败 = %+v", o)
	}
	if o := RestartRepair(context.Background(), h.env, "universal_clipboard"); o.Status != RepairFailed || o.Note != i18n.T("重启通用剪贴板失败") {
		t.Fatalf("clipboard 失败 = %+v", o)
	}

	h2 := newHarness(t)
	var got [][]string
	h2.on("launchctl", func(args []string) (string, int, error) {
		got = append(got, append([]string(nil), args...))
		return "", 0, nil
	})
	if o := RestartRepair(context.Background(), h2.env, "notifications"); o.Status != RepairRefreshed {
		t.Fatalf("notifications = %+v", o)
	}
	if o := RestartRepair(context.Background(), h2.env, "universal_clipboard"); o.Status != RepairRefreshed {
		t.Fatalf("clipboard = %+v", o)
	}
	if strings.Join(got[0], "|") != "kickstart|-k|gui/501/com.apple.notificationcenterui.agent" ||
		strings.Join(got[1], "|") != "kickstart|-k|gui/501/com.apple.coreservices.useractivityd" {
		t.Fatalf("calls = %v", got)
	}
	if o := RestartRepair(context.Background(), h2.env, "unknown"); o.Status != RepairFailed || o.Note != i18n.T("未知的修复项") {
		t.Fatalf("unknown = %+v", o)
	}

	h3 := newHarness(t)
	h3.on("launchctl", func(args []string) (string, int, error) { return "", -1, errors.New("timeout") })
	if o := RestartRepair(context.Background(), h3.env, "notifications"); o.Status != RepairFailed || o.Note != i18n.T("重启通知中心失败") {
		t.Fatalf("超时 = %+v", o)
	}
}

func TestRestartRepairSpotlight(t *testing.T) {
	// 1) kickstart 直接成功
	h := newHarness(t)
	h.reply("launchctl", "", 0)
	if o := RestartRepair(context.Background(), h.env, "spotlight"); o.Status != RepairRefreshed {
		t.Fatalf("kickstart 成功 = %+v", o)
	}
	if n := len(h.calls("launchctl")); n != 1 {
		t.Fatalf("只应调一次 kickstart，实际 %d", n)
	}

	// 2) kickstart 失败 → bootstrap → kickstart 成功
	h2 := newHarness(t)
	step := 0
	var seq [][]string
	h2.on("launchctl", func(args []string) (string, int, error) {
		seq = append(seq, append([]string(nil), args...))
		step++
		if args[0] == "kickstart" && step == 1 {
			return "Could not find service", 1, nil
		}
		return "", 0, nil
	})
	if o := RestartRepair(context.Background(), h2.env, "spotlight"); o.Status != RepairRefreshed {
		t.Fatalf("bootstrap 兜底 = %+v", o)
	}
	wantSeq := []string{
		"kickstart|-k|gui/501/com.apple.Spotlight",
		"bootstrap|gui/501|/System/Library/LaunchAgents/com.apple.Spotlight.plist",
		"kickstart|-k|gui/501/com.apple.Spotlight",
	}
	if len(seq) != 3 {
		t.Fatalf("seq = %v", seq)
	}
	for i := range wantSeq {
		if strings.Join(seq[i], "|") != wantSeq[i] {
			t.Fatalf("seq[%d] = %v，要 %s", i, seq[i], wantSeq[i])
		}
	}

	// 3) kickstart/bootstrap 都失败 → killall 无进程 → normal
	h3 := newHarness(t)
	h3.reply("launchctl", "nope", 1)
	h3.reply("killall", "No matching processes belonging to you were found\n", 1)
	if o := RestartRepair(context.Background(), h3.env, "spotlight"); o.Status != RepairNormal || o.Note != i18n.T("Spotlight 未在运行") {
		t.Fatalf("killall 无进程 = %+v", o)
	}

	// 4) killall 成功 → refreshed
	h4 := newHarness(t)
	h4.reply("launchctl", "nope", 1)
	h4.reply("killall", "", 0)
	if o := RestartRepair(context.Background(), h4.env, "spotlight"); o.Status != RepairRefreshed {
		t.Fatalf("killall 成功 = %+v", o)
	}
	if c := h4.calls("killall"); len(c) != 1 || strings.Join(c[0].args, "|") != "-u|501|Spotlight" {
		t.Fatalf("killall 参数 = %+v", c)
	}

	// 5) killall 失败/超时 → failed
	h5 := newHarness(t)
	h5.reply("launchctl", "nope", 1)
	h5.reply("killall", "Operation not permitted", 1)
	if o := RestartRepair(context.Background(), h5.env, "spotlight"); o.Status != RepairFailed || o.Note != i18n.T("重启 Spotlight 失败") {
		t.Fatalf("killall 失败 = %+v", o)
	}
	h6 := newHarness(t)
	h6.reply("launchctl", "nope", 1)
	h6.on("killall", func(args []string) (string, int, error) { return "", -1, errors.New("timeout") })
	if o := RestartRepair(context.Background(), h6.env, "spotlight"); o.Status != RepairFailed {
		t.Fatalf("killall 错误 = %+v", o)
	}
}
