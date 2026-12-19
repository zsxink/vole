// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	h.reply("hdiutil", `<plist version="1.0"><dict><key>images</key><array>
<dict><key>system-entities</key><array>
  <dict><key>mount-point</key><string>/Volumes/Dup</string></dict>
  <dict><key>mount-point</key><string>/Volumes/Dup</string></dict>
</array></dict>
</array></dict></plist>`, 0)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusReady || c.Note != i18n.Tf("%d 个已挂载的磁盘镜像", 1) ||
		len(c.Detail) != 1 || c.Detail[0] != "/Volumes/Dup" || c.snapshot != "/Volumes/Dup" {
		t.Fatalf("重复挂载点 = %+v", c)
	}
	h.reply("hdiutil", `<plist version="1.0"><dict><key>images</key><string>bad</string></dict></plist>`, 0)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取磁盘镜像列表") {
		t.Fatalf("images 非数组 = %+v", c)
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
			case "/Volumes/Gone":
				return "hdiutil: detach failed: not mounted", 1, nil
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
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/Gone"})
	if o.Status != StatusApplied || o.Note != i18n.Tf("已弹出 %d 个磁盘镜像", 1) {
		t.Fatalf("未挂载 = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/Bad"})
	if o.Status != StatusFailed || o.Note != i18n.Tf("%d 个磁盘镜像弹出失败", 1) {
		t.Fatalf("全失败 = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: ""})
	if o.Status != StatusUnchanged || o.Note != i18n.T("没有挂载的磁盘镜像") {
		t.Fatalf("空快照 = %+v", o)
	}
}

func TestBrokenCommandLinks(t *testing.T) {
	h := newHarness(t)
	apps := h.env.ApplicationsDir
	bin := h.mkdir("usr/local/bin")
	staleTarget := filepath.Join(apps, "Gone.app", "Contents", "Resources", "bin", "tool")
	staleLink := filepath.Join(bin, "gone-tool")
	if err := os.Symlink(staleTarget, staleLink); err != nil {
		t.Fatal(err)
	}
	relTarget := filepath.Join("..", "..", "..", "Applications", "Gone2.app", "bin", "rel")
	relLink := filepath.Join(bin, "rel-tool")
	if err := os.Symlink(relTarget, relLink); err != nil {
		t.Fatal(err)
	}
	liveFile := h.write("Applications/Live.app/Contents/Resources/bin/tool", "x")
	if err := os.Symlink(liveFile, filepath.Join(bin, "live-tool")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp/somewhere/tool", filepath.Join(bin, "other-tool")); err != nil {
		t.Fatal(err)
	}
	c := checkBrokenCommandLinks(context.Background(), h.env)
	if c.Status != StatusAttention || c.Note != i18n.Tf("已删除 App 留下 %d 个命令行工具", 2) || len(c.Detail) != 2 {
		t.Fatalf("check = %+v", c)
	}
	wantRel := filepath.Join(apps, "Gone2.app", "bin", "rel")
	if c.Detail[0] != staleLink+" → "+staleTarget || c.Detail[1] != relLink+" → "+wantRel {
		t.Fatalf("detail = %q", c.Detail)
	}

	h2 := newHarness(t)
	if c := checkBrokenCommandLinks(context.Background(), h2.env); c.Status != StatusUnchanged || c.Note != i18n.T("没有发现残留的命令行工具") {
		t.Fatalf("空目录 = %+v", c)
	}
	h3 := newHarness(t)
	h3.write("usr/local/bin", "not a dir")
	if c := checkBrokenCommandLinks(context.Background(), h3.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取命令行目录") {
		t.Fatalf("读目录失败 = %+v", c)
	}
}

func TestDeadAppRegistrationsSkipsNestedAndInstalledCopies(t *testing.T) {
	h := newHarness(t)
	live := h.mkdir("Applications/Live.app")
	liveHelper := filepath.Join(live, "Contents", "Frameworks", "Live Helper.app")
	installedCopy := filepath.Join(h.env.Home, "Volumes", "Live", "Live.app")
	tempHelper := filepath.Join(h.env.Home, "Applications", ".Temp.app.installing", "Contents", "Frameworks", "Temp Helper.app")
	gone := filepath.Join(h.env.Home, "Applications", "Gone.app")
	dump := fmt.Sprintf(`bundle id:                  Live (0x1)
path:                       %s (0x2)
identifier:                 com.example.live
--------------------------------------------------------------------------------
bundle id:                  Live Helper (0x3)
path:                       %s (0x4)
identifier:                 com.example.live.helper
--------------------------------------------------------------------------------
bundle id:                  Live (0x5)
path:                       %s (0x6)
identifier:                 com.example.live
--------------------------------------------------------------------------------
bundle id:                  Temp Helper (0x7)
path:                       %s (0x8)
identifier:                 com.example.temp.helper
--------------------------------------------------------------------------------
bundle id:                  Gone (0x9)
path:                       %s (0xa)
identifier:                 com.example.gone
`, live, liveHelper, installedCopy, tempHelper, gone)
	h.reply("lsregister", dump, 0)
	c := checkDeadAppRegistrations(context.Background(), h.env)
	if c.Status != StatusReady || c.Note != i18n.Tf("%d 个已删除 App 的打开方式注册", 1) ||
		len(c.Detail) != 1 || c.Detail[0] != gone || c.snapshot != gone {
		t.Fatalf("check = %+v", c)
	}
}

func TestDeadAppRegistrations(t *testing.T) {
	h := newHarness(t)
	live := h.mkdir("Applications/Live.app")
	dead := filepath.Join(h.env.Home, "Applications", "Gone.app")
	dump := fmt.Sprintf(`path:                       %s (0x16a4)
path:                       %s (0x16a5)
path:                       /System/Applications/Safari.app (0x1)
path:                       /private/var/db/foo/Bar.app (0x2)
path:                       /Library/Daemon Containers/x/Baz.app (0x3)
path:                       /Library/Developer/CoreSimulator/Volumes/x/Sim.app (0x4)
`, dead, live)
	h.reply("lsregister", dump, 0)
	c := checkDeadAppRegistrations(context.Background(), h.env)
	if c.Status != StatusReady || c.Note != i18n.Tf("%d 个已删除 App 的打开方式注册", 1) ||
		len(c.Detail) != 1 || c.Detail[0] != dead || c.snapshot != dead {
		t.Fatalf("check = %+v", c)
	}

	var got [][]string
	h.on("lsregister", func(args []string) (string, int, error) {
		got = append(got, append([]string(nil), args...))
		if args[0] == "-u" {
			return "", 0, nil
		}
		return dump, 0, nil
	})
	o := runDeadAppRegistrations(context.Background(), h.env, c)
	if o.Status != StatusApplied || o.Note != i18n.Tf("已清理 %d 个失效注册", 1) {
		t.Fatalf("run = %+v", o)
	}
	if len(got) != 1 || strings.Join(got[0], "|") != "-u|"+dead {
		t.Fatalf("lsregister 调用 = %v", got)
	}

	h.reply("lsregister", "nope", 1)
	if o := runDeadAppRegistrations(context.Background(), h.env, c); o.Status != StatusFailed || o.Note != i18n.Tf("有 %d 个注册无法清理", 1) {
		t.Fatalf("run 失败 = %+v", o)
	}

	// 执行前路径重新出现：跳过，不调用 lsregister -u
	h2 := newHarness(t)
	dead2 := filepath.Join(h2.env.Home, "Applications", "Back.app")
	os.MkdirAll(dead2, 0o755)
	called := false
	h2.on("lsregister", func(args []string) (string, int, error) {
		if args[0] == "-u" {
			called = true
		}
		return "", 0, nil
	})
	if o := runDeadAppRegistrations(context.Background(), h2.env, Check{snapshot: dead2}); o.Status != StatusUnchanged || o.Note != i18n.T("注册已不存在") || called {
		t.Fatalf("路径恢复 = %+v called=%v", o, called)
	}

	h3 := newHarness(t)
	h3.reply("lsregister", "path: "+live+" (0x1)\n", 0)
	if c := checkDeadAppRegistrations(context.Background(), h3.env); c.Status != StatusUnchanged || c.Note != i18n.T("打开方式注册正常") {
		t.Fatalf("无失效 = %+v", c)
	}
	h4 := newHarness(t)
	h4.reply("lsregister", "", 1)
	if c := checkDeadAppRegistrations(context.Background(), h4.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取打开方式注册") {
		t.Fatalf("dump 失败 = %+v", c)
	}
}
