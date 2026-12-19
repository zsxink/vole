// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vole/internal/i18n"
)

func init() {
	register("disk_verify", impl{check: checkDiskVerify, run: runDiskVerify})
	register("login_items_audit", impl{check: checkLoginItemsAudit})
	register("launch_agents_cleanup", impl{check: checkLaunchAgentsCleanup})
}

// checkDiskVerify 总是可执行：磁盘校验只读，但可能耗时，默认不勾选。
func checkDiskVerify(ctx context.Context, env *Env) Check {
	return Check{Status: StatusReady, Note: i18n.T("只读校验文件系统，可能需要一些时间；默认不勾选")}
}

// firstLine 返回输出里第一行非空内容（去掉首尾空白）。
func firstLine(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			return s
		}
	}
	return ""
}

// runDiskVerify 运行 diskutil verifyVolume / 并根据输出判断文件系统状态。
func runDiskVerify(ctx context.Context, env *Env, c Check) Outcome {
	out, exit, err := env.runTimeout(ctx, 30*time.Second, "/usr/sbin/diskutil", "verifyVolume", "/")
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Outcome{Status: StatusFailed, Note: i18n.T("磁盘校验超时（超过 30 秒）")}
		}
		return Outcome{Status: StatusFailed, Note: i18n.T("无法运行磁盘校验：") + err.Error()}
	}
	if exit != 0 {
		line := firstLine(out)
		if line == "" {
			line = i18n.Tf("退出码 %d", exit)
		}
		return Outcome{Status: StatusFailed, Note: i18n.T("磁盘校验失败：") + line}
	}
	low := strings.ToLower(string(out))
	if strings.Contains(low, "appears to be ok") {
		return Outcome{Status: StatusUnchanged, Note: i18n.T("文件系统正常")}
	}
	if strings.Contains(low, "error") || strings.Contains(low, "corrupt") || strings.Contains(low, "invalid") {
		return Outcome{Status: StatusAttention, Note: i18n.T("检测到磁盘问题，建议运行 sudo diskutil repairVolume /")}
	}
	return Outcome{Status: StatusFailed, Note: i18n.T("无法识别磁盘校验结果")}
}

// loginItemsScript 读取 System Events 登录项，每行输出 name<TAB>path。
const loginItemsScript = `set oldDelimiters to AppleScript's text item delimiters
set tabChar to ASCII character 9
set linefeedChar to ASCII character 10
set outputLines to {}
tell application "System Events"
    repeat with loginItem in login items
        set itemName to ""
        set itemPath to ""
        try
            set itemName to name of loginItem as text
        end try
        try
            set itemPath to POSIX path of (path of loginItem as alias)
        on error
            try
                set itemPath to path of loginItem as text
            end try
        end try
        set end of outputLines to itemName & tabChar & itemPath
    end repeat
end tell
set AppleScript's text item delimiters to linefeedChar
set outputText to outputLines as text
set AppleScript's text item delimiters to oldDelimiters
return outputText`

var loginItemSuffixes = []string{"Client", "Helper", "Agent", "Launcher", "Service"}

// loginItemNameVariants 返回登录项名字的候选变体：原名、去空格、去掉常见 helper 后缀；去重保序。
func loginItemNameVariants(name string) []string {
	base := strings.TrimSpace(name)
	if base == "" {
		return nil
	}
	raw := []string{base, strings.ReplaceAll(base, " ", "")}
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		key := strings.ToLower(v)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, v)
	}
	for _, b := range raw {
		add(b)
	}
	for _, b := range raw {
		lower := strings.ToLower(b)
		for _, suffix := range loginItemSuffixes {
			if strings.HasSuffix(lower, strings.ToLower(suffix)) {
				add(b[:len(b)-len(suffix)])
			}
		}
	}
	return out
}

// loginItem 是登录项检查里解析出来的一行。
type loginItem struct {
	name string
	path string
}

// parseLoginItems 把 osascript 输出解析成登录项列表。
func parseLoginItems(out string) []loginItem {
	var items []loginItem
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, path, _ := strings.Cut(line, "\t")
		items = append(items, loginItem{name: name, path: path})
	}
	return items
}

// checkLoginItemsAudit 读取登录项并找出指向不存在 app 的条目。
func checkLoginItemsAudit(ctx context.Context, env *Env) Check {
	out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/osascript", "-e", loginItemsScript)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Check{Status: StatusUnavailable, Note: i18n.T("读取登录项超时")}
		}
		return Check{Status: StatusFailed, Note: i18n.T("无法读取登录项（可能需要允许 Vole 控制 System Events）")}
	}
	if exit != 0 {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取登录项（可能需要允许 Vole 控制 System Events）")}
	}
	items := parseLoginItems(string(out))
	if len(items) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有登录项")}
	}

	var metas []appMeta
	metasLoaded := false
	loadMetas := func() []appMeta {
		if !metasLoaded {
			metasLoaded = true
			metas = appMetas(ctx, env, installedApps(env))
		}
		return metas
	}
	rootsReadable := func() bool {
		for _, root := range env.AppRoots {
			if _, err := os.ReadDir(root); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false
			}
		}
		return true
	}

	var broken []string
	uncertainCount := 0
	for _, item := range items {
		if item.path != "" {
			if _, err := os.Lstat(item.path); err == nil {
				continue
			}
		}
		variants := loginItemNameVariants(item.name)
		hit := false
		uncertain := false
		for _, v := range variants {
			mout, mexit, merr := env.runTimeout(ctx, 2*time.Second, "/usr/bin/mdfind", fmt.Sprintf("kMDItemFSName == '%s.app'", v))
			if merr != nil || mexit != 0 {
				uncertain = true
				continue
			}
			if strings.TrimSpace(string(mout)) != "" {
				hit = true
				break
			}
		}
		if !hit && !uncertain {
			if !rootsReadable() {
				uncertain = true
			} else {
				for _, meta := range loadMetas() {
					for _, v := range variants {
						if appNameMatches(meta, v) {
							hit = true
							break
						}
					}
					if hit {
						break
					}
				}
			}
		}
		if hit {
			continue
		}
		if uncertain {
			uncertainCount++
			continue
		}
		broken = append(broken, item.name)
	}

	switch {
	case uncertainCount > 0:
		return Check{Status: StatusFailed, Note: i18n.T("登录项检查未完成"), Detail: broken}
	case len(broken) > 0:
		return Check{
			Status: StatusAttention,
			Note:   i18n.Tf("%d 个登录项指向不存在的 app · 可在 系统设置 › 通用 › 登录项 中移除", len(broken)),
			Detail: broken,
		}
	default:
		return Check{Status: StatusUnchanged, Note: i18n.Tf("%d 个登录项正常", len(items))}
	}
}

// plistBuddy 用 PlistBuddy 读取一个 plist 值；超时或取消时 timedOut=true。
func plistBuddy(ctx context.Context, env *Env, file, cmd string) (value string, timedOut bool) {
	out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/libexec/PlistBuddy", "-c", cmd, file)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return "", true
		}
		return "", false
	}
	if exit != 0 {
		return "", false
	}
	return strings.TrimSpace(string(out)), false
}

// volumeMounted 判断程序所在卷是否已挂载：不在 /Volumes/ 下视为已挂载；在 /Volumes/<disk>/… 下则要求 /Volumes/<disk> 存在。
func volumeMounted(program string) bool {
	rest, ok := strings.CutPrefix(program, "/Volumes/")
	if !ok {
		return true
	}
	disk, _, _ := strings.Cut(rest, "/")
	if disk == "" {
		return true
	}
	_, err := os.Stat("/Volumes/" + disk)
	return err == nil
}

// checkLaunchAgentsCleanup 报告 ~/Library/LaunchAgents 中指向不存在程序的 plist（不删除）。
func checkLaunchAgentsCleanup(ctx context.Context, env *Env) Check {
	dir := env.expand("~/Library/LaunchAgents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return Check{Status: StatusUnchanged, Note: i18n.T("LaunchAgents 全部正常")}
		}
		return Check{Status: StatusFailed, Note: i18n.T("无法读取 LaunchAgents 目录")}
	}
	var broken []string
	timedOut := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".plist") {
			continue
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() {
			continue
		}
		file := filepath.Join(dir, name)
		program, timedOutOne := plistBuddy(ctx, env, file, "Print :Program")
		if !timedOutOne && program == "" {
			program, timedOutOne = plistBuddy(ctx, env, file, "Print :ProgramArguments:0")
		}
		if timedOutOne {
			timedOut++
			continue
		}
		if program == "" || !filepath.IsAbs(program) {
			continue
		}
		if _, err := os.Lstat(program); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if !volumeMounted(program) {
			continue
		}
		label, _ := plistBuddy(ctx, env, file, "Print :Label")
		if label == "" {
			label = strings.TrimSuffix(name, ".plist")
		}
		broken = append(broken, i18n.Tf("%s: 程序不存在 %s", label, program))
	}
	switch {
	case len(broken) > 0:
		return Check{
			Status: StatusAttention,
			Note:   i18n.Tf("%d 个 LaunchAgent 指向不存在的程序（未删除）", len(broken)),
			Detail: broken,
		}
	case timedOut > 0:
		return Check{Status: StatusFailed, Note: i18n.Tf("%d 个 LaunchAgent 读取超时", timedOut)}
	default:
		return Check{Status: StatusUnchanged, Note: i18n.T("LaunchAgents 全部正常")}
	}
}
