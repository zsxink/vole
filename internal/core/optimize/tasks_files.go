// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"vole/internal/core/fsops"
	"vole/internal/i18n"
)

// hintScan 是扫描类检查（损坏偏好设置）的总时间预算。
const hintScan = 15 * time.Second

func init() {
	register("cache_refresh", impl{check: checkCacheRefresh, run: runCacheRefresh})
	register("saved_state_cleanup", impl{check: checkSavedStateCleanup, run: runSavedStateCleanup})
	register("fix_broken_configs", impl{check: checkFixBrokenConfigs, run: runFixBrokenConfigs})
}

// removeVerified 逐项校验并删除扫描时记下的文件：
// CheckPath 通过、Identity 未变、valid（若有）仍通过，才用 RemoveAllWritable 删除。
// 循环内不检查 ctx：当前项做完就停由 Run 的取消机制保证。
func removeVerified(ctx context.Context, env *Env, files []fileID, valid func(fileID) bool) (removed int, freed int64, failed int, firstErr error) {
	for _, f := range files {
		if err := fsops.CheckPath(f.path, env.Home); err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ident, _, err := fsops.IdentityOf(f.path)
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if ident != f.ident {
			failed++
			if firstErr == nil {
				firstErr = errors.New("identity changed: " + f.path)
			}
			continue
		}
		if valid != nil && !valid(f) {
			failed++
			if firstErr == nil {
				firstErr = errors.New("no longer eligible: " + f.path)
			}
			continue
		}
		if err := fsops.RemoveAllWritable(f.path); err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
		freed += f.size
	}
	return
}

// statFile 读路径（不跟随 symlink）的身份和大小；只接受普通文件和目录。
// 目录的 size 是 info.Size()，由调用方用 DiskUsage 覆盖。
func statFile(p string) (fileID, bool) {
	ident, info, err := fsops.IdentityOf(p)
	if err != nil || info == nil {
		return fileID{}, false
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return fileID{}, false
	}
	return fileID{path: p, ident: ident, size: info.Size()}, true
}

// checkCacheRefresh 检查 QuickLook 缩略图与图标缓存目录是否存在。
func checkCacheRefresh(ctx context.Context, env *Env) Check {
	targets := []string{
		"~/Library/Caches/com.apple.QuickLook.thumbnailcache",
		"~/Library/Caches/com.apple.iconservices.store",
		"~/Library/Caches/com.apple.iconservices",
	}
	var files []fileID
	var total int64
	for _, raw := range targets {
		p := env.expand(raw)
		if fsops.CheckPath(p, env.Home) != nil {
			continue
		}
		f, ok := statFile(p)
		if !ok {
			continue
		}
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() {
			continue
		}
		size, _ := fsops.DiskUsage(ctx, p)
		f.size = size
		files = append(files, f)
		total += size
	}
	if len(files) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有需要刷新的缓存")}
	}
	return Check{Status: StatusReady, Size: total, Note: i18n.T("重建 QuickLook 缩略图与图标缓存"), files: files}
}

// runCacheRefresh 删除缓存目录并重建 QuickLook 与图标缓存。
func runCacheRefresh(ctx context.Context, env *Env, c Check) Outcome {
	_, freed, failed, _ := removeVerified(ctx, env, c.files, nil)
	for _, args := range [][]string{{"-r", "cache"}, {"-r"}} {
		_, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/qlmanage", args...)
		if err != nil || exit != 0 {
			failed++
		}
	}
	if failed > 0 {
		return Outcome{Status: StatusFailed, Note: i18n.T("部分缓存删除或重建失败")}
	}
	return Outcome{Status: StatusApplied, Freed: freed}
}

// listOldSavedStates 列出 ~/Library/Saved Application State 下修改时间早于 now-30 天的 *.savedState 目录。
func listOldSavedStates(ctx context.Context, env *Env, now time.Time) []fileID {
	dir := env.expand("~/Library/Saved Application State")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	cutoff := now.Add(-30 * 24 * time.Hour)
	var files []fileID
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".savedState") {
			continue
		}
		p := filepath.Join(dir, entry.Name())
		if fsops.CheckPath(p, env.Home) != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		ident, _, err := fsops.IdentityOf(p)
		if err != nil {
			continue
		}
		size, _ := fsops.DiskUsage(ctx, p)
		files = append(files, fileID{path: p, ident: ident, size: size})
	}
	return files
}

// checkSavedStateCleanup 检查 30 天前的旧保存状态目录。
func checkSavedStateCleanup(ctx context.Context, env *Env) Check {
	files := listOldSavedStates(ctx, env, env.Now())
	if len(files) == 0 {
		return Check{Status: StatusUnchanged, Note: i18n.T("没有 30 天前的保存状态")}
	}
	var total int64
	paths := make([]string, 0, len(files))
	for _, f := range files {
		total += f.size
		paths = append(paths, env.pretty(f.path))
	}
	return Check{
		Status: StatusReady,
		Size:   total,
		Note:   i18n.Tf("%d 个 30 天前的保存状态", len(files)),
		Detail: capDetail(paths, 50),
		files:  files,
	}
}

// runSavedStateCleanup 重新扫描并只删除仍超过 30 天且身份未变的保存状态。
func runSavedStateCleanup(ctx context.Context, env *Env, c Check) Outcome {
	fresh := listOldSavedStates(ctx, env, env.Now())
	type key struct {
		path  string
		ident fsops.Identity
	}
	byKey := make(map[key]fileID, len(fresh))
	for _, f := range fresh {
		byKey[key{f.path, f.ident}] = f
	}
	var kept []fileID
	for _, f := range c.files {
		if g, ok := byKey[key{f.path, f.ident}]; ok {
			kept = append(kept, g)
		}
	}
	if len(kept) == 0 {
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
	removed, freed, failed, _ := removeVerified(ctx, env, kept, nil)
	switch {
	case failed > 0:
		return Outcome{Status: StatusFailed, Note: i18n.Tf("%d 个删除失败", failed)}
	case removed > 0:
		return Outcome{Status: StatusApplied, Freed: freed}
	default:
		return Outcome{Status: StatusSkipped, Note: i18n.T("状态已变化")}
	}
}

// plistCandidate 判断偏好设置目录里的一项是否该送去 plutil -lint。
func plistCandidate(env *Env, p string, d fs.DirEntry) bool {
	name := d.Name()
	if !strings.HasSuffix(name, ".plist") {
		return false
	}
	if strings.HasPrefix(name, "com.apple.") {
		return false
	}
	if strings.HasPrefix(name, ".GlobalPreferences") {
		return false
	}
	if name == "loginwindow.plist" {
		return false
	}
	info, err := d.Info()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if fsops.CheckPath(p, env.Home) != nil {
		return false
	}
	return unix.Access(p, unix.R_OK) == nil
}

// lintChunk 用 /usr/bin/plutil -lint 检查一批文件；非 0 退出时二分找出损坏文件。
// 返回 true 表示命令出错（超时等）或 ctx 到期，只检查了一部分。
func lintChunk(ctx context.Context, env *Env, files []string, corrupt *[]string) bool {
	if ctx.Err() != nil {
		return true
	}
	args := make([]string, 0, len(files)+1)
	args = append(args, "-lint")
	args = append(args, files...)
	_, exit, err := env.Run(ctx, "/usr/bin/plutil", args...)
	if err != nil {
		return true
	}
	if exit == 0 {
		return false
	}
	if len(files) == 1 {
		*corrupt = append(*corrupt, files[0])
		return false
	}
	mid := len(files) / 2
	if lintChunk(ctx, env, files[:mid], corrupt) {
		return true
	}
	return lintChunk(ctx, env, files[mid:], corrupt)
}

// scanCorruptPlists 扫描 ~/Library/Preferences（第一层）与 ByHost（递归）里的损坏 plist。
func scanCorruptPlists(ctx context.Context, env *Env) (corrupt []fileID, partial bool) {
	ctx, cancel := context.WithTimeout(ctx, hintScan)
	defer cancel()

	var paths []string
	add := func(p string, d fs.DirEntry) {
		if plistCandidate(env, p, d) {
			paths = append(paths, p)
		}
	}
	prefs := env.expand("~/Library/Preferences")
	if entries, err := os.ReadDir(prefs); err == nil {
		for _, entry := range entries {
			add(filepath.Join(prefs, entry.Name()), entry)
		}
	}
	byHost := env.expand("~/Library/Preferences/ByHost")
	_ = filepath.WalkDir(byHost, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		add(p, d)
		return nil
	})

	var bad []string
	for start := 0; start < len(paths); start += 512 {
		end := min(start+512, len(paths))
		if lintChunk(ctx, env, paths[start:end], &bad) {
			partial = true
			break
		}
	}
	for _, p := range bad {
		if f, ok := statFile(p); ok {
			corrupt = append(corrupt, f)
		}
	}
	return corrupt, partial
}

// checkFixBrokenConfigs 检查损坏的用户偏好设置文件。
func checkFixBrokenConfigs(ctx context.Context, env *Env) Check {
	corrupt, partial := scanCorruptPlists(ctx, env)
	if len(corrupt) == 0 {
		if partial {
			return Check{Status: StatusUnchanged, Note: i18n.T("偏好设置检查达到时间上限，只检查了部分文件")}
		}
		return Check{Status: StatusUnchanged, Note: i18n.T("偏好设置全部正常")}
	}
	var total int64
	paths := make([]string, 0, len(corrupt))
	for _, f := range corrupt {
		total += f.size
		paths = append(paths, env.pretty(f.path))
	}
	note := i18n.Tf("%d 个损坏的偏好设置文件", len(corrupt))
	if partial {
		note = i18n.Tf("修复 %d 个损坏的偏好设置文件（只检查了部分文件）", len(corrupt))
	}
	return Check{
		Status: StatusReady,
		Size:   total,
		Note:   note,
		Detail: capDetail(paths, 50),
		files:  corrupt,
	}
}

// runFixBrokenConfigs 删除仍不可读且仍无法通过 plutil -lint 的损坏偏好设置文件。
func runFixBrokenConfigs(ctx context.Context, env *Env, c Check) Outcome {
	valid := func(f fileID) bool {
		_, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", "-lint", f.path)
		return err == nil && exit != 0 && unix.Access(f.path, unix.R_OK) == nil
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
