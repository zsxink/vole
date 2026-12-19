// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"vole/internal/core/fsops"
	"vole/internal/i18n"
)

func init() {
	register("prevent_network_dsstore", impl{check: checkPreventNetworkDsstore, run: runPreventNetworkDsstore})
	register("legacy_overrides_audit", impl{check: checkLegacyOverridesAudit, run: runLegacyOverridesAudit})
	register("spotlight_orphan_rules_cleanup", impl{check: checkSpotlightOrphanRules, run: runSpotlightOrphanRules})
	register("shared_file_list_repair", impl{check: checkSharedFileListRepair, run: runSharedFileListRepair})
}

const desktopServicesDomain = "com.apple.desktopservices"

var dsstoreKeys = []string{"DSDontWriteNetworkStores", "DSDontWriteUSBStores"}

// readDsstoreKey 读一个 .DS_Store 偏好；key 不存在（非 0 退出）视为未开启。
func readDsstoreKey(ctx context.Context, env *Env, key string) (bool, error) {
	out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/defaults", "read", desktopServicesDomain, key)
	if err != nil {
		return false, err
	}
	return exit == 0 && strings.TrimSpace(string(out)) == "1", nil
}

// checkPreventNetworkDsstore 检查是否已在网络与 USB 卷上禁止生成 .DS_Store。
func checkPreventNetworkDsstore(ctx context.Context, env *Env) Check {
	var off []string
	for _, key := range dsstoreKeys {
		on, err := readDsstoreKey(ctx, env, key)
		if err != nil {
			return Check{Status: StatusFailed, Note: i18n.T("无法读取 Finder 偏好设置")}
		}
		if !on {
			off = append(off, key)
		}
	}
	if len(off) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("已开启")}
	}
	return Check{
		Status: StatusReady,
		Note:   i18n.T("在网络与 USB 卷上禁止生成 .DS_Store"),
		Detail: off,
	}
}

// runPreventNetworkDsstore 重新读取后把仍未开启的 key 写为 true。
func runPreventNetworkDsstore(ctx context.Context, env *Env, c Check) Outcome {
	var off []string
	for _, key := range dsstoreKeys {
		on, err := readDsstoreKey(ctx, env, key)
		if err != nil {
			return Outcome{Status: StatusFailed, Note: i18n.T("无法读取 Finder 偏好设置")}
		}
		if !on {
			off = append(off, key)
		}
	}
	if len(off) == 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
	failed := 0
	for _, key := range off {
		_, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/defaults", "write", desktopServicesDomain, key, "-bool", "true")
		if err != nil || exit != 0 {
			failed++
		}
	}
	if failed > 0 {
		return Outcome{Status: StatusFailed, Note: i18n.T("写入偏好设置失败")}
	}
	return Outcome{Status: StatusApplied}
}

// legacyOverride 是旧工具可能留下的覆盖项。
type legacyOverride struct {
	domain string
	key    string
}

var legacyOverrides = []legacyOverride{
	{domain: "-g", key: "NSAppSleepDisabled"},
	{domain: "com.apple.frameworks.diskimages", key: "skip-verify"},
	{domain: "com.apple.frameworks.diskimages", key: "skip-verify-locked"},
	{domain: "com.apple.frameworks.diskimages", key: "skip-verify-remote"},
}

// readLegacyTruthy 返回值为 truthy（1/true/yes，忽略大小写）的旧覆盖项。
func readLegacyTruthy(ctx context.Context, env *Env) ([]legacyOverride, error) {
	var out []legacyOverride
	for _, o := range legacyOverrides {
		raw, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/defaults", "read", o.domain, o.key)
		if err != nil {
			return nil, err
		}
		if exit != 0 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(string(raw))) {
		case "1", "true", "yes":
			out = append(out, o)
		}
	}
	return out, nil
}

func legacyOverrideDetail(o legacyOverride) string {
	if o.domain == "-g" {
		return i18n.T("App Nap 全局关闭（NSAppSleepDisabled）")
	}
	return i18n.Tf("跳过磁盘映像校验（%s）", o.key)
}

// checkLegacyOverridesAudit 检查 App Nap 与磁盘映像校验的旧覆盖项。
func checkLegacyOverridesAudit(ctx context.Context, env *Env) Check {
	truthy, err := readLegacyTruthy(ctx, env)
	if err != nil {
		return Check{Status: StatusFailed, Note: i18n.T("无法读取偏好设置")}
	}
	if len(truthy) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有发现旧覆盖项")}
	}
	detail := make([]string, 0, len(truthy))
	for _, o := range truthy {
		detail = append(detail, legacyOverrideDetail(o))
	}
	return Check{
		Status: StatusReady,
		Note:   i18n.Tf("发现 %d 个旧覆盖项", len(truthy)),
		Detail: detail,
	}
}

// runLegacyOverridesAudit 重新确认后删除仍为 truthy 的旧覆盖项。
func runLegacyOverridesAudit(ctx context.Context, env *Env, c Check) Outcome {
	truthy, err := readLegacyTruthy(ctx, env)
	if err != nil {
		return Outcome{Status: StatusFailed, Note: i18n.T("无法读取偏好设置")}
	}
	if len(truthy) == 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
	failed := 0
	for _, o := range truthy {
		_, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/defaults", "delete", o.domain, o.key)
		if err != nil || exit != 0 {
			failed++
		}
	}
	if failed > 0 {
		return Outcome{Status: StatusFailed, Note: i18n.Tf("%d 个旧覆盖项删除失败", failed)}
	}
	return Outcome{Status: StatusApplied}
}

var errNoSpotlightRules = errors.New("no spotlight rules")

var (
	spotlightRuleRE     = regexp.MustCompile(`^[A-Za-z0-9][-A-Za-z0-9]*(\.[A-Za-z0-9][-A-Za-z0-9]*)+$`)
	spotlightFirstSegRE = regexp.MustCompile(`^[a-z0-9]+$`)
)

// readSpotlightRules 读 com.apple.Spotlight 的 EnabledPreferenceRules：返回原始 JSON 与规则列表。
func readSpotlightRules(ctx context.Context, env *Env) (raw string, rules []string, err error) {
	plist := env.expand("~/Library/Preferences/com.apple.Spotlight.plist")
	if _, err := os.Lstat(plist); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil, errNoSpotlightRules
		}
		return "", nil, err
	}
	out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/plutil", "-convert", "json", "-o", "-", plist)
	if err != nil {
		return "", nil, err
	}
	if exit != 0 {
		return "", nil, fmt.Errorf("plutil exit %d: %s", exit, strings.TrimSpace(string(out)))
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(out, &obj); err != nil {
		return "", nil, err
	}
	rawBytes, ok := obj["EnabledPreferenceRules"]
	if !ok {
		return "", nil, errNoSpotlightRules
	}
	if err := json.Unmarshal(rawBytes, &rules); err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(string(rawBytes)), rules, nil
}

// isOrphanCandidate 判断一条 Spotlight 规则是否像某个 app 的 bundle id，值得去查它是否已安装。
func isOrphanCandidate(rule string) bool {
	if strings.HasPrefix(rule, "System.") || strings.HasPrefix(rule, "com.apple.") {
		return false
	}
	if !spotlightRuleRE.MatchString(rule) {
		return false
	}
	first, _, _ := strings.Cut(rule, ".")
	return spotlightFirstSegRE.MatchString(first)
}

// classifySpotlightRules 把规则分成已卸载 app 的孤立规则与要保留的规则（保持原顺序）。
func classifySpotlightRules(ctx context.Context, env *Env, rules []string) (orphans, kept []string) {
	for _, rule := range rules {
		if !isOrphanCandidate(rule) {
			kept = append(kept, rule)
			continue
		}
		installed, uncertain := bundleInstalled(ctx, env, rule)
		if !installed && !uncertain {
			orphans = append(orphans, rule)
			continue
		}
		kept = append(kept, rule)
	}
	return orphans, kept
}

// checkSpotlightOrphanRules 检查 Spotlight 规则里属于已卸载 app 的条目。
func checkSpotlightOrphanRules(ctx context.Context, env *Env) Check {
	raw, rules, err := readSpotlightRules(ctx, env)
	if err != nil {
		if errors.Is(err, errNoSpotlightRules) {
			return Check{Status: StatusUnchanged, Note: i18n.T("没有 Spotlight 孤立规则")}
		}
		return Check{Status: StatusFailed, Note: i18n.T("无法读取 Spotlight 规则")}
	}
	orphans, _ := classifySpotlightRules(ctx, env, rules)
	if len(orphans) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有 Spotlight 孤立规则")}
	}
	return Check{
		Status:   StatusReady,
		Note:     i18n.Tf("%d 个已卸载 app 的 Spotlight 规则", len(orphans)),
		Detail:   capDetail(orphans, 50),
		snapshot: raw,
	}
}

// runSpotlightOrphanRules 确认规则未变后移除孤立规则。
func runSpotlightOrphanRules(ctx context.Context, env *Env, c Check) Outcome {
	raw, rules, err := readSpotlightRules(ctx, env)
	if err != nil || raw != c.snapshot {
		return Outcome{Status: StatusFailed, Note: i18n.T("规则已变化，请重新检查")}
	}
	orphans, kept := classifySpotlightRules(ctx, env, rules)
	if len(orphans) == 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
	var exit int
	if len(kept) > 0 {
		args := append([]string{"write", "com.apple.Spotlight", "EnabledPreferenceRules", "-array"}, kept...)
		_, exit, err = env.runTimeout(ctx, 5*time.Second, "/usr/bin/defaults", args...)
	} else {
		_, exit, err = env.runTimeout(ctx, 5*time.Second, "/usr/bin/defaults", "delete", "com.apple.Spotlight", "EnabledPreferenceRules")
	}
	if err != nil || exit != 0 {
		return Outcome{Status: StatusFailed, Note: i18n.T("写入 Spotlight 规则失败")}
	}
	return Outcome{Status: StatusApplied}
}

var sharedFileListExts = map[string]bool{".sfl2": true, ".sfl3": true, ".sfl4": true}

// checkSharedFileListRepair 扫描共享文件列表，用 plutil -lint 找出损坏的 .sfl 文件。
func checkSharedFileListRepair(ctx context.Context, env *Env) Check {
	root := env.expand("~/Library/Application Support/com.apple.sharedfilelist")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := os.Lstat(root); err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return Check{Status: StatusUnchanged, Note: i18n.T("没有损坏的共享文件列表")}
		case errors.Is(err, fs.ErrPermission):
			return Check{Status: StatusUnavailable, Note: i18n.T("无法读取共享文件列表（可能需要完全磁盘访问）")}
		default:
			return Check{Status: StatusFailed, Note: i18n.T("无法扫描共享文件列表")}
		}
	}

	var files []fileID
	var scanErr error
	permErr := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				permErr = true
			} else if scanErr == nil {
				scanErr = err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		if !sharedFileListExts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		if strings.Contains(p, "ApplicationRecentDocuments") {
			return nil
		}
		if fsops.CheckPath(p, env.Home) != nil {
			return nil
		}
		if unix.Access(p, unix.R_OK) != nil {
			return nil
		}
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		_, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", "-lint", p)
		if err != nil {
			return fs.SkipAll
		}
		if exit == 0 {
			return nil
		}
		if f, ok := statFile(p); ok {
			files = append(files, f)
		}
		return nil
	})

	if len(files) > 0 {
		var total int64
		paths := make([]string, 0, len(files))
		for _, f := range files {
			total += f.size
			paths = append(paths, env.pretty(f.path))
		}
		return Check{
			Status: StatusReady,
			Size:   total,
			Note:   i18n.Tf("%d 个损坏的共享文件列表", len(files)),
			Detail: capDetail(paths, 50),
			files:  files,
		}
	}
	switch {
	case scanErr != nil:
		return Check{Status: StatusFailed, Note: i18n.T("无法扫描共享文件列表")}
	case permErr:
		return Check{Status: StatusUnavailable, Note: i18n.T("无法读取共享文件列表（可能需要完全磁盘访问）")}
	default:
		return Check{Status: StatusUnchanged, Note: i18n.T("没有损坏的共享文件列表")}
	}
}

// runSharedFileListRepair 重新确认仍不可读且仍无法通过 plutil -lint 后删除损坏的共享文件列表。
func runSharedFileListRepair(ctx context.Context, env *Env, c Check) Outcome {
	valid := func(f fileID) bool {
		if unix.Access(f.path, unix.R_OK) != nil {
			return false
		}
		_, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", "-lint", f.path)
		return err == nil && exit != 0
	}
	removed, freed, failed, _ := removeVerified(ctx, env, c.files, valid)
	switch {
	case failed > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("%d 个删除失败", failed)}
	case removed > 0:
		return Outcome{Status: StatusApplied, Freed: freed}
	default:
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
}
