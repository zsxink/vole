// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"vole/internal/i18n"
)

func init() {
	register("memory_purge", impl{check: checkMemoryPurge, admin: adminMemoryPurge})
	register("eject_stale_disk_images", impl{check: checkEjectDiskImages, run: runEjectDiskImages})
	register("broken_command_links_audit", impl{check: checkBrokenCommandLinks})
	register("dead_app_registrations_cleanup", impl{check: checkDeadAppRegistrations, run: runDeadAppRegistrations})
}

var (
	memFreeRe  = regexp.MustCompile(`System-wide memory free percentage:\s*(\d+)%`)
	swapUsedRe = regexp.MustCompile(`used\s*=\s*([0-9]+(?:\.[0-9]+)?)([KMGT]?)`)
)

// probeMemory 读取内存压力等级、空闲内存百分比和已用 swap 字节数；任一项失败则 ok=false。
func probeMemory(ctx context.Context, env *Env) (level, freePct int, swapUsed int64, ok bool) {
	out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/sbin/sysctl", "-n", "kern.memorystatus_vm_pressure_level")
	if err != nil || exit != 0 {
		return 0, 0, 0, false
	}
	level, err = strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || level < 1 {
		return 0, 0, 0, false
	}

	out, exit, err = env.runTimeout(ctx, 5*time.Second, "/usr/bin/memory_pressure")
	if err != nil || exit != 0 {
		return 0, 0, 0, false
	}
	m := memFreeRe.FindSubmatch(out)
	if m == nil {
		return 0, 0, 0, false
	}
	freePct, err = strconv.Atoi(string(m[1]))
	if err != nil {
		return 0, 0, 0, false
	}

	out, exit, err = env.runTimeout(ctx, 2*time.Second, "/usr/sbin/sysctl", "-n", "vm.swapusage")
	if err != nil || exit != 0 {
		return 0, 0, 0, false
	}
	m = swapUsedRe.FindSubmatch(out)
	if m == nil {
		return 0, 0, 0, false
	}
	value, err := strconv.ParseFloat(string(m[1]), 64)
	if err != nil {
		return 0, 0, 0, false
	}
	var mult float64 = 1
	switch string(m[2]) {
	case "K":
		mult = 1024
	case "M":
		mult = 1024 * 1024
	case "G":
		mult = 1024 * 1024 * 1024
	case "T":
		mult = 1024 * 1024 * 1024 * 1024
	}
	return level, freePct, int64(math.Round(value * mult)), true
}

// checkMemoryPurge 检查内存压力等级、空闲内存百分比和 swap 使用量。
func checkMemoryPurge(ctx context.Context, env *Env) Check {
	level, freePct, swapUsed, ok := probeMemory(ctx, env)
	if !ok {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取内存压力")}
	}
	if level >= 2 || freePct < 20 || swapUsed >= 1<<30 {
		return Check{Status: StatusReady, Note: i18n.T("内存压力偏高，将释放闲置物理内存（需要管理员权限）")}
	}
	return Check{Status: StatusUnchanged, Note: i18n.T("内存压力正常")}
}

// adminMemoryPurge 生成释放闲置物理内存的管理员脚本片段。
func adminMemoryPurge(env *Env, c Check) (string, error) {
	return "if /usr/sbin/purge >/dev/null 2>&1; then echo 'VOLE:memory_purge:OK'; else echo 'VOLE:memory_purge:FAIL'; fi", nil
}

// hdiutilMounts 从 hdiutil info -plist 的输出里提取已挂载的磁盘镜像挂载点，按出现顺序去重。
func hdiutilMounts(data []byte) ([]string, error) {
	v, err := parsePlistXML(data)
	if err != nil {
		return nil, err
	}
	root, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("hdiutil plist 根不是 dict")
	}
	rawImages, ok := root["images"]
	if !ok {
		return nil, nil
	}
	images, ok := rawImages.([]any)
	if !ok {
		return nil, errors.New("hdiutil images 不是数组")
	}
	var mounts []string
	seen := map[string]bool{}
	for _, rawImg := range images {
		img, ok := rawImg.(map[string]any)
		if !ok {
			continue
		}
		ents, ok := img["system-entities"].([]any)
		if !ok {
			continue
		}
		for _, rawEnt := range ents {
			ent, ok := rawEnt.(map[string]any)
			if !ok {
				continue
			}
			mp, ok := ent["mount-point"].(string)
			if !ok {
				continue
			}
			mp = strings.TrimSpace(mp)
			if mp == "" || mp == "/" || seen[mp] {
				continue
			}
			seen[mp] = true
			mounts = append(mounts, mp)
		}
	}
	return mounts, nil
}

// checkEjectDiskImages 检查是否有已挂载的磁盘镜像。
func checkEjectDiskImages(ctx context.Context, env *Env) Check {
	out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/hdiutil", "info", "-plist")
	if err != nil || exit != 0 {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取磁盘镜像列表")}
	}
	mounts, err := hdiutilMounts(out)
	if err != nil {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取磁盘镜像列表")}
	}
	if len(mounts) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有挂载的磁盘镜像")}
	}
	return Check{
		Status:   StatusReady,
		Note:     i18n.Tf("%d 个已挂载的磁盘镜像", len(mounts)),
		Detail:   capDetail(mounts, 50),
		snapshot: strings.Join(mounts, "\n"),
	}
}

// runEjectDiskImages 逐个弹出扫描时记下的磁盘镜像；从不传 -force。
func runEjectDiskImages(ctx context.Context, env *Env, c Check) Outcome {
	var mounts []string
	for _, m := range strings.Split(c.snapshot, "\n") {
		if m = strings.TrimSpace(m); m != "" {
			mounts = append(mounts, m)
		}
	}
	if len(mounts) == 0 {
		return Outcome{Status: StatusUnchanged, Note: i18n.T("没有挂载的磁盘镜像")}
	}
	ejected, busy, failed := 0, 0, 0
	for _, mount := range mounts {
		out, exit, err := env.runTimeout(ctx, 10*time.Second, "/usr/bin/hdiutil", "detach", mount)
		if err != nil {
			failed++
			continue
		}
		if exit == 0 {
			ejected++
			continue
		}
		low := strings.ToLower(string(out))
		switch {
		case strings.Contains(low, "resource busy") || strings.Contains(low, "busy"):
			busy++
		case strings.Contains(low, "not mounted") || strings.Contains(low, "no such file"):
			ejected++
		default:
			failed++
		}
	}
	switch {
	case failed > 0 && ejected > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("已弹出 %d 个，%d 个失败", ejected, failed)}
	case failed > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("%d 个磁盘镜像弹出失败", failed)}
	case ejected == 0 && busy > 0:
		return Outcome{Status: StatusSkipped, Note: i18n.T("磁盘镜像正在使用中，已跳过")}
	case busy > 0:
		return Outcome{Status: StatusApplied, Note: i18n.Tf("已弹出 %d 个，%d 个正在使用中未弹出", ejected, busy)}
	default:
		return Outcome{Status: StatusApplied, Note: i18n.Tf("已弹出 %d 个磁盘镜像", ejected)}
	}
}

// checkBrokenCommandLinks 只读检查命令行目录里指向已删除 App 的符号链接。
func checkBrokenCommandLinks(ctx context.Context, env *Env) Check {
	appsDir := filepath.Clean(env.ApplicationsDir)
	prefix := appsDir + string(filepath.Separator)
	var details []string
	for _, dir := range env.CommandDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return Check{Status: StatusFailed, Note: i18n.T("无法读取命令行目录")}
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			link := filepath.Join(dir, entry.Name())
			target, err := os.Readlink(link)
			if err != nil {
				continue
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(dir, target)
			}
			target = filepath.Clean(target)
			rel, ok := strings.CutPrefix(target, prefix)
			if !ok {
				continue
			}
			first, _, _ := strings.Cut(rel, string(filepath.Separator))
			if first == "" || !strings.HasSuffix(first, ".app") {
				continue
			}
			owner := filepath.Join(appsDir, first)
			if _, err := os.Lstat(owner); !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			details = append(details, link+" → "+target)
		}
	}
	if len(details) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有发现残留的命令行工具")}
	}
	sort.Strings(details)
	return Check{
		Status: StatusAttention,
		Note:   i18n.Tf("已删除 App 留下 %d 个命令行工具", len(details)),
		Detail: capDetail(details, 50),
	}
}

const lsregisterPath = "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister"

var lsregisterSuffixRe = regexp.MustCompile(`\s+\(0x[0-9a-fA-F]+\)$`)

// excludedRegistration 判断路径是否属于系统/模拟器等不该清理的注册。
func excludedRegistration(p string) bool {
	return strings.HasPrefix(p, "/System/") ||
		strings.HasPrefix(p, "/private/var/db/") ||
		strings.HasPrefix(p, "/Library/Daemon Containers/") ||
		strings.Contains(p, "/Developer/CoreSimulator/")
}

// parseLSRegisterDump 从 lsregister -dump 输出里提取 .app 路径，去重保序。
func parseLSRegisterDump(out []byte) []string {
	var paths []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "path:")
		if !ok {
			continue
		}
		p := strings.TrimSpace(rest)
		p = lsregisterSuffixRe.ReplaceAllString(p, "")
		p = strings.TrimRight(p, "/")
		if !filepath.IsAbs(p) || !strings.HasSuffix(p, ".app") || excludedRegistration(p) {
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	return paths
}

// checkDeadAppRegistrations 找出打开方式注册里指向已删除 App 的条目。
func checkDeadAppRegistrations(ctx context.Context, env *Env) Check {
	out, exit, err := env.runTimeout(ctx, 15*time.Second, lsregisterPath, "-dump")
	if err != nil || exit != 0 {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取打开方式注册")}
	}
	var dead []string
	for _, p := range parseLSRegisterDump(out) {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			dead = append(dead, p)
		}
	}
	if len(dead) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("打开方式注册正常")}
	}
	return Check{
		Status:   StatusReady,
		Note:     i18n.Tf("%d 个已删除 App 的打开方式注册", len(dead)),
		Detail:   capDetail(dead, 50),
		snapshot: strings.Join(dead, "\n"),
	}
}

// runDeadAppRegistrations 逐个注销扫描时记下的失效注册；执行前复核路径仍不存在。
func runDeadAppRegistrations(ctx context.Context, env *Env, c Check) Outcome {
	var paths []string
	for _, p := range strings.Split(c.snapshot, "\n") {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	cleaned, failed := 0, 0
	for _, p := range paths {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		_, exit, err := env.runTimeout(ctx, 5*time.Second, lsregisterPath, "-u", p)
		if err == nil && exit == 0 {
			cleaned++
		} else {
			failed++
		}
	}
	switch {
	case failed > 0 && cleaned > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("已清理 %d 个，%d 个失败", cleaned, failed)}
	case failed > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("有 %d 个注册无法清理", failed)}
	case cleaned > 0:
		return Outcome{Status: StatusApplied, Note: i18n.Tf("已清理 %d 个失效注册", cleaned)}
	default:
		return Outcome{Status: StatusUnchanged, Note: i18n.T("注册已不存在")}
	}
}
