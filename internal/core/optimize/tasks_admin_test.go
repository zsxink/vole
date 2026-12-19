// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"vole/internal/i18n"
)

func TestVPNDetection(t *testing.T) {
	h := newHarness(t)
	h.reply("scutil", "", 0)
	h.reply("route", "   interface: en0\n", 0)
	if vpnStatus(context.Background(), h.env) != vpnNone {
		t.Fatal("无 VPN 应为 vpnNone")
	}
	h.reply("scutil", "* (Connected) VPN\n", 0)
	if vpnStatus(context.Background(), h.env) != vpnActive {
		t.Fatal("scutil Connected 应 vpnActive")
	}
	h.reply("scutil", "", 0)
	h.reply("route", "   interface: utun4\n", 0)
	if vpnStatus(context.Background(), h.env) != vpnActive {
		t.Fatal("utun 默认路由应 vpnActive")
	}
	h.reply("route", "route: writing to routing socket: not in table\n", 1)
	if vpnStatus(context.Background(), h.env) != vpnNone {
		t.Fatal("not in table 应 vpnNone")
	}
	h.reply("route", "something else\n", 2)
	if vpnStatus(context.Background(), h.env) != vpnUnknown {
		t.Fatal("其他非 0 应 vpnUnknown")
	}
	h.reply("scutil", "", 1)
	if vpnStatus(context.Background(), h.env) != vpnUnknown {
		t.Fatal("scutil 非 0 应 vpnUnknown")
	}
}

func TestNetworkOptimization(t *testing.T) {
	h := newHarness(t)
	h.reply("scutil", "", 0)
	h.reply("route", "   interface: en0\n", 0)
	h.reply("plutil", "com.apple.mDNSResponder.reloaded\n", 0)
	c := checkNetworkOptimization(context.Background(), h.env)
	if c.Status != StatusReady || c.snapshot != "com.apple.mDNSResponder.reloaded" {
		t.Fatalf("check = %+v", c)
	}
	snip, err := adminNetworkOptimization(h.env, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"/usr/bin/dscacheutil -flushcache", `/bin/launchctl kill SIGHUP "system/com.apple.mDNSResponder.reloaded"`, "VOLE:network_optimization:OK", "VOLE:network_optimization:SKIP:mdns_signal_refused", "VOLE:network_optimization:FAIL", "/usr/bin/sudo -u _mdnsresponder /usr/bin/killall -u _mdnsresponder -HUP mDNSResponder"} {
		if !strings.Contains(snip, s) {
			t.Fatalf("片段缺 %q：%s", s, snip)
		}
	}
	if _, err := adminNetworkOptimization(h.env, Check{snapshot: "com.evil"}); err == nil {
		t.Fatal("异常 label 应报错")
	}
	h.reply("plutil", "com.apple.mDNSResponder\n", 0)
	h.reply("scutil", "* (Connected) VPN\n", 0)
	if c := checkNetworkOptimization(context.Background(), h.env); c.Status != StatusSkipped {
		t.Fatalf("VPN 应跳过：%+v", c)
	}
}

func TestNetworkStackOptimize(t *testing.T) {
	h := newHarness(t)
	h.reply("scutil", "", 0)
	h.reply("route", "   interface: en0\n", 0)
	h.reply("dscacheutil", "name: example.com\n", 0)
	if c := checkNetworkStackOptimize(context.Background(), h.env); c.Status != StatusUnchanged {
		t.Fatalf("健康应 unchanged：%+v", c)
	}
	h.reply("route", "not in table\n", 1)
	if c := checkNetworkStackOptimize(context.Background(), h.env); c.Status != StatusReady {
		t.Fatalf("路由异常应 ready：%+v", c)
	}
	snip, _ := adminNetworkStackOptimize(h.env, Check{})
	if !strings.Contains(snip, "/sbin/route -n flush") || !strings.Contains(snip, "/usr/sbin/arp -a -d") || !strings.Contains(snip, "VOLE:network_stack_optimize:OK") {
		t.Fatalf("片段 = %s", snip)
	}
	h.on("dscacheutil", func(args []string) (string, int, error) { return "", -1, context.DeadlineExceeded })
	if c := checkNetworkStackOptimize(context.Background(), h.env); c.Status != StatusFailed {
		t.Fatalf("探测超时应 failed：%+v", c)
	}
}

func TestDiskPermissionsRepair(t *testing.T) {
	h := newHarness(t)
	h.env.UID = os.Getuid()
	if c := checkDiskPermissionsRepair(context.Background(), h.env); c.Status != StatusUnchanged {
		t.Fatalf("正常应 unchanged：%+v", c)
	}
	h.env.UID = os.Getuid() + 1
	c := checkDiskPermissionsRepair(context.Background(), h.env)
	if c.Status != StatusReady {
		t.Fatalf("uid 不一致应 ready：%+v", c)
	}
	snip, err := adminDiskPermissionsRepair(h.env, c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(snip, "/usr/sbin/diskutil resetUserPermissions / "+strconv.Itoa(os.Getuid()+1)) {
		t.Fatalf("片段 = %s", snip)
	}
}

func TestSpotlightIndexOptimize(t *testing.T) {
	h := newHarness(t)
	h.reply("mdutil", "/:\n\tIndexing enabled.\n", 0)
	h.reply("pmset", "Now drawing from 'AC Power'\n", 0)
	h.on("mdfind", func(args []string) (string, int, error) { h.advance(4 * time.Second); return "/Applications\n", 0, nil })
	c := checkSpotlightIndexOptimize(context.Background(), h.env)
	if c.Status != StatusReady {
		t.Fatalf("两次慢探测应 ready：%+v", c)
	}
	if len(h.sleeps) != 1 || h.sleeps[0] != time.Second {
		t.Fatalf("两次探测应间隔 1s：%v", h.sleeps)
	}
	snip, _ := adminSpotlightIndexOptimize(h.env, c)
	if !strings.Contains(snip, "/usr/bin/mdutil -E /") || !strings.Contains(snip, "VOLE:spotlight_index_optimize:OK") {
		t.Fatalf("片段 = %s", snip)
	}

	h2 := newHarness(t)
	h2.reply("mdutil", "/:\n\tIndexing disabled.\n", 0)
	if c := checkSpotlightIndexOptimize(context.Background(), h2.env); c.Status != StatusSkipped {
		t.Fatalf("禁用应跳过：%+v", c)
	}
	h3 := newHarness(t)
	h3.reply("mdutil", "/:\n\tIndexing enabled.\n", 0)
	h3.reply("pmset", "Now drawing from 'Battery Power'\n", 0)
	if c := checkSpotlightIndexOptimize(context.Background(), h3.env); c.Status != StatusSkipped {
		t.Fatalf("电池应跳过：%+v", c)
	}
	h4 := newHarness(t)
	h4.reply("mdutil", "/:\n\tIndexing enabled.\n", 0)
	h4.reply("pmset", "Now drawing from 'AC Power'\n", 0)
	h4.reply("mdfind", "/Applications\n", 0)
	if c := checkSpotlightIndexOptimize(context.Background(), h4.env); c.Status != StatusUnchanged {
		t.Fatalf("快探测应 unchanged：%+v", c)
	}
}

func TestSpotlightIndexOptimizeSearchingDisabled(t *testing.T) {
	h := newHarness(t)
	h.reply("mdutil", "/:\n\tIndexing and searching disabled.\n", 0)
	c := checkSpotlightIndexOptimize(context.Background(), h.env)
	if c.Status != StatusSkipped || c.Note != i18n.T("Spotlight 索引已关闭") {
		t.Fatalf("搜索与索引均禁用应跳过：%+v", c)
	}
}

func TestPeriodicMaintenance(t *testing.T) {
	h := newHarness(t)
	if c := checkPeriodicMaintenance(context.Background(), h.env); c.Status != StatusUnavailable {
		t.Fatalf("没有 periodic 应 unavailable：%+v", c)
	}
	h.tools["periodic"] = "/usr/sbin/periodic"
	if c := checkPeriodicMaintenance(context.Background(), h.env); c.Status != StatusReady {
		t.Fatalf("没有日志应 ready：%+v", c)
	}
	log := h.write("var/log/daily.out", "x")
	h.env.DailyLogPath = log
	os.Chtimes(log, h.now.Add(-2*24*time.Hour), h.now.Add(-2*24*time.Hour))
	if c := checkPeriodicMaintenance(context.Background(), h.env); c.Status != StatusUnchanged || !strings.Contains(c.Note, "2 天前") {
		t.Fatalf("2 天前应 unchanged：%+v", c)
	}
	os.Chtimes(log, h.now.Add(-8*24*time.Hour), h.now.Add(-8*24*time.Hour))
	c := checkPeriodicMaintenance(context.Background(), h.env)
	if c.Status != StatusReady {
		t.Fatalf("8 天前应 ready：%+v", c)
	}
	snip, err := adminPeriodicMaintenance(h.env, c)
	if err != nil || !strings.Contains(snip, "/usr/sbin/periodic") || !strings.Contains(snip, "daily weekly monthly") || !strings.Contains(snip, "VOLE:periodic_maintenance:OK") {
		t.Fatalf("片段 = %q, err = %v", snip, err)
	}
}
