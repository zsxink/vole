// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// appMeta 是已装 app 的 Info.plist 关键字段。
type appMeta struct {
	Path        string
	BundleID    string
	DisplayName string
	Name        string
	Executable  string
}

// installedApps 遍历 AppRoots（最多 6 层），收集 *.app 目录，不进入 .app 内部，跳过 symlink 和隐藏目录。
func installedApps(env *Env) []string {
	var apps []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			childDepth := depth + 1
			if childDepth > 6 {
				continue
			}
			p := filepath.Join(dir, name)
			if strings.HasSuffix(name, ".app") {
				apps = append(apps, p)
				continue
			}
			walk(p, childDepth)
		}
	}
	for _, root := range env.AppRoots {
		walk(root, 0)
	}
	sort.Strings(apps)
	return apps
}

// infoPlistKeys 是 appMetas 依次读取的 Info.plist key。
var infoPlistKeys = []string{"CFBundleIdentifier", "CFBundleDisplayName", "CFBundleName", "CFBundleExecutable"}

// splitPlutilLines 把 plutil 批量输出拆成 n 行；行数不符时返回 false。
func splitPlutilLines(out []byte, n int) ([]string, bool) {
	if n == 0 {
		return nil, true
	}
	s := strings.TrimSuffix(string(out), "\n")
	lines := strings.Split(s, "\n")
	if len(lines) != n {
		return nil, false
	}
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], "\r")
	}
	return lines, true
}

// appMetas 读取每个 app 的 Info.plist 关键字段；批量 plutil 失败时逐文件回退。
func appMetas(ctx context.Context, env *Env, paths []string) []appMeta {
	metas := make([]appMeta, len(paths))
	type entry struct {
		index int
		file  string
	}
	var entries []entry
	for i, p := range paths {
		metas[i].Path = p
		for _, rel := range []string{filepath.Join("Contents", "Info.plist"), "Info.plist"} {
			cand := filepath.Join(p, rel)
			if _, err := os.Stat(cand); err == nil {
				entries = append(entries, entry{i, cand})
				break
			}
		}
	}
	set := func(meta *appMeta, key, value string) {
		switch key {
		case "CFBundleIdentifier":
			meta.BundleID = value
		case "CFBundleDisplayName":
			meta.DisplayName = value
		case "CFBundleName":
			meta.Name = value
		case "CFBundleExecutable":
			meta.Executable = value
		}
	}
	for _, key := range infoPlistKeys {
		for start := 0; start < len(entries); start += 64 {
			end := min(start+64, len(entries))
			batch := entries[start:end]
			args := make([]string, 0, 5+len(batch))
			args = append(args, "-extract", key, "raw", "-o", "-")
			for _, e := range batch {
				args = append(args, e.file)
			}
			out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", args...)
			if err == nil && exit == 0 {
				if lines, ok := splitPlutilLines(out, len(batch)); ok {
					for i, line := range lines {
						set(&metas[batch[i].index], key, line)
					}
					continue
				}
			}
			for _, e := range batch {
				out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-", e.file)
				if err != nil || exit != 0 {
					continue
				}
				set(&metas[e.index], key, strings.TrimRight(string(out), "\r\n"))
			}
		}
	}
	return metas
}

var bundleIDSuffixes = []string{".helper", ".daemon", ".agent", ".xpc", ".service"}

// parentID 去掉 bundle id 末尾的 helper/daemon/agent/xpc/service 后缀（大小写不敏感）。
func parentID(id string) string {
	lower := strings.ToLower(id)
	for _, suffix := range bundleIDSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return id[:len(id)-len(suffix)]
		}
	}
	return id
}

// normAppName 把名字去空格后转小写，用于宽松匹配。
func normAppName(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

// idCandidates 返回 id 与 parentID(id) 的规范化形式及其最后一段。
func idCandidates(id string) []string {
	var out []string
	for _, v := range []string{id, parentID(id)} {
		n := normAppName(v)
		if n == "" {
			continue
		}
		out = append(out, n)
		if i := strings.LastIndexByte(n, '.'); i >= 0 && i+1 < len(n) {
			out = append(out, n[i+1:])
		}
	}
	return out
}

// appNames 返回 app 的可匹配名字：文件名去 .app、显示名、名称、可执行文件名。
func appNames(m appMeta) []string {
	return []string{strings.TrimSuffix(filepath.Base(m.Path), ".app"), m.DisplayName, m.Name, m.Executable}
}

// appMatchesID 判断 app 是否对应给定的 bundle id 或名字。
func appMatchesID(m appMeta, id string) bool {
	if m.BundleID != "" && (m.BundleID == id || m.BundleID == parentID(id)) {
		return true
	}
	cands := idCandidates(id)
	if len(cands) == 0 {
		return false
	}
	for _, n := range appNames(m) {
		nn := normAppName(n)
		if nn == "" {
			continue
		}
		for _, c := range cands {
			if nn == c {
				return true
			}
		}
	}
	return false
}

// appNameMatches 判断 app 的名字是否匹配给定的显示名 / 文件名 / 可执行名。
func appNameMatches(m appMeta, name string) bool {
	target := normAppName(name)
	if target == "" {
		return false
	}
	for _, n := range appNames(m) {
		if nn := normAppName(n); nn != "" && nn == target {
			return true
		}
	}
	return false
}

// bundleInstalled 判断 bundle id 对应的 app 是否已安装；不确定时 uncertain=true（调用方应保留）。
func bundleInstalled(ctx context.Context, env *Env, id string) (installed, uncertain bool) {
	q := fmt.Sprintf("kMDItemCFBundleIdentifier == '%s'c", id)
	if parent := parentID(id); parent != "" && parent != id {
		q += fmt.Sprintf(" || kMDItemCFBundleIdentifier == '%s'c", parent)
	}
	out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/mdfind", q)
	if err != nil || exit != 0 {
		return false, true
	}
	if strings.TrimSpace(string(out)) != "" {
		return true, false
	}
	for _, m := range appMetas(ctx, env, installedApps(env)) {
		if appMatchesID(m, id) {
			return true, false
		}
	}
	for _, root := range env.AppRoots {
		if _, err := os.ReadDir(root); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, true
		}
	}
	return false, false
}
