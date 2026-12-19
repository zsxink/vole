// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"vole/internal/i18n"
)

// RepairStatus 是快速修复的结果状态。
type RepairStatus string

const (
	RepairNormal    RepairStatus = "normal"    // 本来正常，无需重启
	RepairRefreshed RepairStatus = "refreshed" // 已重启刷新
	RepairFailed    RepairStatus = "failed"    // 修复失败
)

// RepairOutcome 是单次快速修复的结果。
type RepairOutcome struct {
	Status RepairStatus
	Note   string
}

// RepairIDs 返回可用的快速修复项 id，每次返回新切片。
func RepairIDs() []string {
	return []string{"input_method", "spotlight", "notifications", "universal_clipboard"}
}

// kickstart 通过 launchctl kickstart -k 重启当前用户域的指定服务。
func kickstart(ctx context.Context, env *Env, label string) bool {
	_, exit, err := env.runTimeout(ctx, 5*time.Second, "/bin/launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", env.UID, label))
	return err == nil && exit == 0
}

// RestartRepair 重启与 id 对应的用户级服务；只处理当前用户，不需要管理员权限。
func RestartRepair(ctx context.Context, env *Env, id string) RepairOutcome {
	switch id {
	case "input_method":
		// 两个服务都要重启，不短路。
		a := kickstart(ctx, env, "com.apple.TextInputMenuAgent")
		b := kickstart(ctx, env, "com.apple.TextInputSwitcher")
		if a && b {
			return RepairOutcome{Status: RepairRefreshed}
		}
		return RepairOutcome{Status: RepairFailed, Note: i18n.T("重启输入法失败")}
	case "notifications":
		if kickstart(ctx, env, "com.apple.notificationcenterui.agent") {
			return RepairOutcome{Status: RepairRefreshed}
		}
		return RepairOutcome{Status: RepairFailed, Note: i18n.T("重启通知中心失败")}
	case "universal_clipboard":
		if kickstart(ctx, env, "com.apple.coreservices.useractivityd") {
			return RepairOutcome{Status: RepairRefreshed}
		}
		return RepairOutcome{Status: RepairFailed, Note: i18n.T("重启通用剪贴板失败")}
	case "spotlight":
		if kickstart(ctx, env, "com.apple.Spotlight") {
			return RepairOutcome{Status: RepairRefreshed}
		}
		// 服务可能未加载：bootstrap 后再试一次。
		_, _, _ = env.runTimeout(ctx, 5*time.Second, "/bin/launchctl", "bootstrap", fmt.Sprintf("gui/%d", env.UID), "/System/Library/LaunchAgents/com.apple.Spotlight.plist")
		if kickstart(ctx, env, "com.apple.Spotlight") {
			return RepairOutcome{Status: RepairRefreshed}
		}
		// 最后结束进程，让系统自动拉起。
		out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/killall", "-u", strconv.Itoa(env.UID), "Spotlight")
		if err == nil && exit == 0 {
			return RepairOutcome{Status: RepairRefreshed}
		}
		if err == nil && strings.Contains(strings.ToLower(string(out)), "no matching processes") {
			return RepairOutcome{Status: RepairNormal, Note: i18n.T("Spotlight 未在运行")}
		}
		return RepairOutcome{Status: RepairFailed, Note: i18n.T("重启 Spotlight 失败")}
	default:
		return RepairOutcome{Status: RepairFailed, Note: i18n.T("未知的修复项")}
	}
}
