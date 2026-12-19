// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"vole/internal/i18n"
)

const (
	mdnsLabelDefault  = "com.apple.mDNSResponder"
	mdnsLabelReloaded = "com.apple.mDNSResponder.reloaded"
)

func init() {
	register("network_optimization", impl{check: checkNetworkOptimization, admin: adminNetworkOptimization})
	register("network_stack_optimize", impl{check: checkNetworkStackOptimize, admin: adminNetworkStackOptimize})
	register("disk_permissions_repair", impl{check: checkDiskPermissionsRepair, admin: adminDiskPermissionsRepair})
	register("spotlight_index_optimize", impl{check: checkSpotlightIndexOptimize, admin: adminSpotlightIndexOptimize})
	register("periodic_maintenance", impl{check: checkPeriodicMaintenance, admin: adminPeriodicMaintenance})
}

// vpnState 是 VPN 探测结果：无 VPN、VPN 活跃、无法判断。
type vpnState int

const (
	vpnNone vpnState = iota
	vpnActive
	vpnUnknown
)

var (
	vpnConnectedRe = regexp.MustCompile(`(?m)^\* \(Connected\)`)
	vpnUtunRe      = regexp.MustCompile(`(?m)^\s*interface:\s*(utun\d+)\s*$`)
)

// vpnStatus 用 scutil --nc list 与默认路由的接口判断是否有 VPN。
func vpnStatus(ctx context.Context, env *Env) vpnState {
	out, exit, err := env.runTimeout(ctx, 3*time.Second, "/usr/sbin/scutil", "--nc", "list")
	if err != nil || exit != 0 {
		return vpnUnknown
	}
	if vpnConnectedRe.Match(out) {
		return vpnActive
	}
	out, exit, err = env.runTimeout(ctx, 3*time.Second, "/sbin/route", "-n", "get", "default")
	if err != nil {
		return vpnUnknown
	}
	if exit != 0 {
		if strings.Contains(string(out), "not in table") {
			return vpnNone
		}
		return vpnUnknown
	}
	if vpnUtunRe.Match(out) {
		return vpnActive
	}
	return vpnNone
}

// mdnsLabel 读取 mDNSResponder 服务的 Label，只接受两个已知值。
func mdnsLabel(ctx context.Context, env *Env) (string, error) {
	out, exit, err := env.runTimeout(ctx, 3*time.Second, "/usr/bin/plutil", "-extract", "Label", "raw", "-o", "-", "/System/Library/LaunchDaemons/com.apple.mDNSResponder.plist")
	if err != nil || exit != 0 {
		return "", errors.New("cannot read mDNSResponder label")
	}
	label := strings.TrimSpace(string(out))
	if label != mdnsLabelDefault && label != mdnsLabelReloaded {
		return "", fmt.Errorf("unexpected mDNSResponder label: %q", label)
	}
	return label, nil
}

// checkNetworkOptimization 检查是否可以刷新 DNS 缓存。
func checkNetworkOptimization(ctx context.Context, env *Env) Check {
	switch vpnStatus(ctx, env) {
	case vpnActive:
		return Check{Status: StatusSkipped, Note: i18n.T("检测到 VPN，已跳过")}
	case vpnUnknown:
		return Check{Status: StatusFailed, Note: i18n.T("无法判断 VPN 状态")}
	}
	label, err := mdnsLabel(ctx, env)
	if err != nil {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取 mDNSResponder 服务")}
	}
	return Check{Status: StatusReady, Note: i18n.T("刷新 DNS 缓存（需要管理员权限）"), snapshot: label}
}

const networkOptimizationScript = `if /usr/bin/dscacheutil -flushcache >/dev/null 2>&1; then
  err=$(/bin/launchctl kill SIGHUP "system/%s" 2>&1)
  if [ $? -eq 0 ]; then echo 'VOLE:network_optimization:OK'
  elif printf '%%s' "$err" | /usr/bin/grep -q 'Not privileged to signal service'; then
    if /usr/bin/sudo -u _mdnsresponder /usr/bin/killall -u _mdnsresponder -HUP mDNSResponder >/dev/null 2>&1; then
      echo 'VOLE:network_optimization:OK'
    else
      echo 'VOLE:network_optimization:SKIP:mdns_signal_refused'
    fi
  else echo 'VOLE:network_optimization:FAIL'; fi
else echo 'VOLE:network_optimization:FAIL'; fi`

// adminNetworkOptimization 生成刷新 DNS 缓存的管理员脚本片段。
func adminNetworkOptimization(env *Env, c Check) (string, error) {
	if c.snapshot != mdnsLabelDefault && c.snapshot != mdnsLabelReloaded {
		return "", errors.New(i18n.T("mDNSResponder 服务标签异常"))
	}
	return fmt.Sprintf(networkOptimizationScript, c.snapshot), nil
}

// checkNetworkStackOptimize 检查默认路由与 DNS 解析是否正常。
func checkNetworkStackOptimize(ctx context.Context, env *Env) Check {
	switch vpnStatus(ctx, env) {
	case vpnActive:
		return Check{Status: StatusSkipped, Note: i18n.T("检测到 VPN，已跳过")}
	case vpnUnknown:
		return Check{Status: StatusFailed, Note: i18n.T("无法判断 VPN 状态")}
	}
	// probe 返回 0 = 正常、1 = 异常、2 = 探测失败。
	probe := func(name string, args ...string) int {
		_, exit, err := env.runTimeout(ctx, 3*time.Second, name, args...)
		if err != nil {
			return 2
		}
		switch exit {
		case 0:
			return 0
		case 1:
			return 1
		}
		return 2
	}
	route := probe("/sbin/route", "-n", "get", "default")
	dns := probe("/usr/bin/dscacheutil", "-q", "host", "-a", "name", "example.com")
	if route == 2 || dns == 2 {
		return Check{Status: StatusFailed, Note: i18n.T("网络健康检查失败")}
	}
	if route == 0 && dns == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("网络栈正常")}
	}
	return Check{Status: StatusReady, Note: i18n.T("清空路由表和 ARP 缓存（需要管理员权限）")}
}

// adminNetworkStackOptimize 生成清空路由表和 ARP 缓存的管理员脚本片段。
func adminNetworkStackOptimize(env *Env, c Check) (string, error) {
	return "if /sbin/route -n flush >/dev/null 2>&1 && /usr/sbin/arp -a -d >/dev/null 2>&1; then echo 'VOLE:network_stack_optimize:OK'; else echo 'VOLE:network_stack_optimize:FAIL'; fi", nil
}

// needsPermissionsRepair 判断家目录属主是否不是当前用户，或关键目录不可写。
func needsPermissionsRepair(env *Env) bool {
	if info, err := os.Lstat(env.Home); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != uint32(env.UID) {
			return true
		}
	}
	for _, p := range []string{env.Home, filepath.Join(env.Home, "Library"), filepath.Join(env.Home, "Library", "Preferences")} {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if unix.Access(p, unix.W_OK) != nil {
			return true
		}
	}
	return false
}

// checkDiskPermissionsRepair 检查家目录权限是否正常。
func checkDiskPermissionsRepair(ctx context.Context, env *Env) Check {
	if !needsPermissionsRepair(env) {
		return Check{Status: StatusUnchanged, Note: i18n.T("家目录权限正常")}
	}
	return Check{Status: StatusReady, Note: i18n.T("检测到家目录权限异常（需要管理员权限）")}
}

// adminDiskPermissionsRepair 生成修复家目录权限的管理员脚本片段。
func adminDiskPermissionsRepair(env *Env, c Check) (string, error) {
	return fmt.Sprintf("if /usr/sbin/diskutil resetUserPermissions / %s >/dev/null 2>&1; then echo 'VOLE:disk_permissions_repair:OK'; else echo 'VOLE:disk_permissions_repair:FAIL'; fi", strconv.Itoa(env.UID)), nil
}

// checkSpotlightIndexOptimize 检查 Spotlight 索引是否开启、是否在交流电下且搜索变慢。
func checkSpotlightIndexOptimize(ctx context.Context, env *Env) Check {
	out, exit, err := env.runTimeout(ctx, 3*time.Second, "/usr/bin/mdutil", "-s", "/")
	if err != nil || exit != 0 {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取 Spotlight 索引状态")}
	}
	low := strings.ToLower(string(out))
	if strings.Contains(low, "indexing disabled") {
		return Check{Status: StatusSkipped, Note: i18n.T("Spotlight 索引已关闭")}
	}
	if !strings.Contains(low, "indexing enabled") || strings.Contains(low, "indexing and searching disabled") {
		return Check{Status: StatusUnchanged, Note: i18n.T("Spotlight 索引正常")}
	}
	pout, pexit, perr := env.runTimeout(ctx, 3*time.Second, "/usr/bin/pmset", "-g", "batt")
	if perr != nil || pexit != 0 {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取电源状态")}
	}
	if !strings.Contains(string(pout), "AC Power") {
		return Check{Status: StatusSkipped, Note: i18n.T("使用电池时不重建 Spotlight 索引")}
	}
	slow, probeFailed := 0, 0
	for i := 0; i < 2; i++ {
		if i > 0 {
			env.sleep(ctx, time.Second)
		}
		start := env.Now()
		_, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/mdfind", "kMDItemFSName == 'Applications'")
		elapsed := env.Now().Sub(start)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				slow++
			} else {
				probeFailed++
			}
		} else if exit != 0 {
			probeFailed++
		} else if elapsed > 3*time.Second {
			slow++
		}
	}
	if probeFailed > 0 {
		return Check{Status: StatusFailed, Note: i18n.T("Spotlight 搜索探测失败")}
	}
	if slow >= 2 {
		return Check{Status: StatusReady, Note: i18n.T("Spotlight 搜索较慢，将重建索引（可能需要 1–2 小时）")}
	}
	return Check{Status: StatusUnchanged, Note: i18n.T("Spotlight 索引正常")}
}

// adminSpotlightIndexOptimize 生成重建 Spotlight 索引的管理员脚本片段。
func adminSpotlightIndexOptimize(env *Env, c Check) (string, error) {
	return "if /usr/bin/mdutil -E / >/dev/null 2>&1; then echo 'VOLE:spotlight_index_optimize:OK'; else echo 'VOLE:spotlight_index_optimize:FAIL'; fi", nil
}

// checkPeriodicMaintenance 检查定期维护脚本是否超过 7 天没运行。
func checkPeriodicMaintenance(ctx context.Context, env *Env) Check {
	if _, err := env.LookPath("periodic"); err != nil {
		return Check{Status: StatusUnavailable, Note: i18n.T("当前 macOS 版本没有 periodic（macOS 26+ 已移除）")}
	}
	info, err := os.Stat(env.DailyLogPath)
	if err != nil {
		return Check{Status: StatusReady, Note: i18n.T("运行 daily/weekly/monthly 维护脚本（需要管理员权限）")}
	}
	age := env.Now().Sub(info.ModTime())
	if age > 7*24*time.Hour {
		return Check{Status: StatusReady, Note: i18n.T("运行 daily/weekly/monthly 维护脚本（需要管理员权限）")}
	}
	return Check{Status: StatusUnchanged, Note: i18n.Tf("定期维护最近已运行（%d 天前）", int(age/(24*time.Hour)))}
}

// adminPeriodicMaintenance 生成运行 daily/weekly/monthly 维护脚本的管理员片段。
func adminPeriodicMaintenance(env *Env, c Check) (string, error) {
	p, err := env.LookPath("periodic")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("if %s daily weekly monthly >/dev/null 2>&1; then echo 'VOLE:periodic_maintenance:OK'; else echo 'VOLE:periodic_maintenance:FAIL'; fi", shellQuote(p)), nil
}
