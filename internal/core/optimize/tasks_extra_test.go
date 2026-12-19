// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"vole/internal/i18n"
)

func setMemoryProbes(h *harness, level string, freePct int, swapUsed string) {
	h.on("sysctl", func(args []string) (string, int, error) {
		switch args[len(args)-1] {
		case "kern.memorystatus_vm_pressure_level":
			return level + "\n", 0, nil
		case "vm.swapusage":
			return "total = 4.00G  used = " + swapUsed + "  free = 1.00G  (encrypted)\n", 0, nil
		}
		return "", 1, nil
	})
	h.reply("memory_pressure", fmt.Sprintf("The system has 16384 MB physical memory.\nSystem-wide memory free percentage: %d%%\n", freePct), 0)
}

func TestMemoryPurgeCheck(t *testing.T) {
	h := newHarness(t)
	setMemoryProbes(h, "1", 82, "0.00M")
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusUnchanged || c.Note != i18n.T("内存压力正常") {
		t.Fatalf("正常 = %+v", c)
	}
	for _, tc := range []struct {
		name  string
		level string
		free  int
		swap  string
	}{
		{"等级2", "2", 82, "0.00M"},
		{"可用低", "1", 10, "0.00M"},
		{"swap高", "1", 82, "1.50G"},
	} {
		setMemoryProbes(h, tc.level, tc.free, tc.swap)
		if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusReady || !strings.Contains(c.Note, "内存压力偏高") {
			t.Fatalf("%s 应 ready：%+v", tc.name, c)
		}
	}
	setMemoryProbes(h, "1", 82, "500.00M")
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusUnchanged {
		t.Fatalf("swap 500M 应正常：%+v", c)
	}
	h.reply("memory_pressure", "unexpected output\n", 0)
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取内存压力") {
		t.Fatalf("不可解析应 failed：%+v", c)
	}
	setMemoryProbes(h, "1", 82, "0.00M")
	h.reply("memory_pressure", "", 1)
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusFailed {
		t.Fatalf("命令失败应 failed：%+v", c)
	}
}

func TestMemoryPurgeAdmin(t *testing.T) {
	h := newHarness(t)
	task, _ := TaskByID("memory_purge")
	s, err := adminMemoryPurge(h.env, Check{Task: task})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/usr/sbin/purge", "VOLE:memory_purge:OK", "VOLE:memory_purge:FAIL"} {
		if !strings.Contains(s, want) {
			t.Fatalf("片段缺 %q：%s", want, s)
		}
	}
}

func TestMemoryPurgeRunRecheck(t *testing.T) {
	h := newHarness(t)
	setMemoryProbes(h, "1", 82, "0.00M")
	task, _ := TaskByID("memory_purge")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Note != i18n.T("内存压力正常") {
		t.Fatalf("outcomes = %+v", rep.Outcomes)
	}
	if len(h.admin) != 0 {
		t.Fatalf("复核正常时不应运行管理员脚本：%v", h.admin)
	}
}

const hdiutilTwoMounts = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>images</key><array>
<dict><key>image-path</key><string>/tmp/install.dmg</string><key>system-entities</key><array>
  <dict><key>dev-entry</key><string>/dev/disk4</string><key>mount-point</key><string>/Volumes/Install</string></dict>
  <dict><key>dev-entry</key><string>/dev/disk5</string><key>mount-point</key><string>/</string></dict>
  <dict><key>dev-entry</key><string>/dev/disk6</string><key>mount-point</key><string></string></dict>
</array></dict>
</array></dict></plist>`

func TestEjectDiskImagesCheck(t *testing.T) {
	h := newHarness(t)
	h.reply("hdiutil", hdiutilTwoMounts, 0)
	c := checkEjectDiskImages(context.Background(), h.env)
	if c.Status != StatusReady || c.Note != i18n.Tf("%d 个已挂载的磁盘镜像", 1) ||
		len(c.Detail) != 1 || c.Detail[0] != "/Volumes/Install" || c.snapshot != "/Volumes/Install" {
		t.Fatalf("check = %+v", c)
	}
	h.reply("hdiutil", `<plist version="1.0"><dict><key>images</key><array/></dict></plist>`, 0)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusUnchanged || c.Note != i18n.T("没有挂载的磁盘镜像") {
		t.Fatalf("无挂载 = %+v", c)
	}
	h.reply("hdiutil", "<plist><dict>", 0)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取磁盘镜像列表") {
		t.Fatalf("坏 XML = %+v", c)
	}
	h.reply("hdiutil", "", 1)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusFailed {
		t.Fatalf("命令失败 = %+v", c)
	}
}

func TestEjectDiskImagesRun(t *testing.T) {
	h := newHarness(t)
	var calls [][]string
	h.on("hdiutil", func(args []string) (string, int, error) {
		calls = append(calls, append([]string(nil), args...))
		if len(args) == 2 && args[0] == "detach" {
			switch args[1] {
			case "/Volumes/OK":
				return "disk4 ejected", 0, nil
			case "/Volumes/Busy":
				return "Resource busy", 1, nil
			case "/Volumes/Bad":
				return "failed", 1, nil
			}
		}
		return "", 1, nil
	})
	o := runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/OK"})
	if o.Status != StatusApplied || o.Note != i18n.Tf("已弹出 %d 个磁盘镜像", 1) {
		t.Fatalf("成功 = %+v", o)
	}
	if len(calls) != 1 || len(calls[0]) != 2 || calls[0][0] != "detach" || calls[0][1] != "/Volumes/OK" {
		t.Fatalf("detach 参数 = %v（不能带 -force）", calls)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/Busy"})
	if o.Status != StatusSkipped || o.Note != i18n.T("磁盘镜像正在使用中，已跳过") {
		t.Fatalf("busy = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/OK\n/Volumes/Busy"})
	if o.Status != StatusApplied || o.Note != i18n.Tf("已弹出 %d 个，%d 个正在使用中未弹出", 1, 1) {
		t.Fatalf("混合 = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/OK\n/Volumes/Bad"})
	if o.Status != StatusFailed || o.Note != i18n.Tf("已弹出 %d 个，%d 个失败", 1, 1) {
		t.Fatalf("部分失败 = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/Bad"})
	if o.Status != StatusFailed || o.Note != i18n.Tf("%d 个磁盘镜像弹出失败", 1) {
		t.Fatalf("全失败 = %+v", o)
	}
}
