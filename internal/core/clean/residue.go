// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"vole/internal/i18n"
)

// installedIndex 是已安装（以及正在运行）的 app 的 bundle id 索引，全部小写。
type installedIndex struct {
	ids    map[string]bool // 完整 bundle id
	vendor map[string]bool // 每个 id 的前两段，如 com.vendor（Group Containers 判断用）
}

// scanInstalled 扫 AppRoots 下已安装 app 的 bundle id。不存在的根目录忽略；根目录或子目录读不了、
// 或一个 app 都没扫到时报错（宁可不把数据当残留）。.app 本身和沿途目录是符号链接时都跟随。
func scanInstalled(ctx context.Context, env *Env) (*installedIndex, error) {
	ix := &installedIndex{ids: map[string]bool{}, vendor: map[string]bool{}}
	for _, root := range env.AppRoots {
		root = filepath.Clean(root)
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
		if err := walkApps(ctx, env, real, 0, map[string]bool{}, ix); err != nil {
			return nil, err
		}
	}
	if len(ix.ids) == 0 {
		return nil, errors.New(i18n.T("没有找到已安装的 app，无法判断卸载残留"))
	}
	return ix, nil
}

// walkApps 递归找 .app（深度 3，同 apps.discover）；不进入 .app 内部；读不了的目录直接报错（fail closed）。
func walkApps(ctx context.Context, env *Env, dir string, depth int, seen map[string]bool, ix *installedIndex) error {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if seen[real] {
		return nil // 符号链接成环
	}
	seen[real] = true
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		isApp := strings.HasSuffix(strings.ToLower(name), ".app")
		if strings.HasPrefix(name, ".") && !isApp {
			continue
		}
		p := filepath.Join(dir, name)
		if isApp {
			if id, err := readBundleID(ctx, env, p); err == nil && id != "" {
				ix.add(id)
			}
			continue
		}
		if depth+1 >= 3 {
			continue
		}
		if e.IsDir() {
			if err := walkApps(ctx, env, p, depth+1, seen, ix); err != nil {
				return err
			}
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			info, err := os.Stat(p)
			if err != nil {
				return err
			}
			if info.IsDir() {
				if err := walkApps(ctx, env, p, depth+1, seen, ix); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (ix *installedIndex) add(id string) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return
	}
	ix.ids[id] = true
	parts := strings.Split(id, ".")
	if len(parts) >= 2 {
		ix.vendor[parts[0]+"."+parts[1]] = true
	}
}

// readBundleID 读 .app 的 CFBundleIdentifier。用 plutil -extract raw：Info.plist 里有 <data>/<date> 时
// 转 JSON 会失败，只取这个 key 没这个问题。
func readBundleID(ctx context.Context, env *Env, appPath string) (string, error) {
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := env.Run(rctx, "/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-",
		filepath.Join(appPath, "Contents", "Info.plist"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// owns 报告候选 id 是否属于已安装 app：相等或互为父子 bundle id（com.foo.app 与 com.foo.app.helper）。
func (ix *installedIndex) owns(id string) bool {
	id = strings.ToLower(id)
	if ix.ids[id] {
		return true
	}
	for inst := range ix.ids {
		if strings.HasPrefix(id, inst+".") || strings.HasPrefix(inst, id+".") {
			return true
		}
	}
	return false
}

// ownsGroup 在 owns 之外，Group Containers 再按厂商前两段放宽（group 共享容器经常不叫 app 自己的 bundle id）。
func (ix *installedIndex) ownsGroup(id string) bool {
	if ix.owns(id) {
		return true
	}
	parts := strings.Split(strings.ToLower(id), ".")
	return len(parts) >= 2 && ix.vendor[parts[0]+"."+parts[1]]
}

// residueRules：「卸载残留」类目。Custom 规则扫用户目录里 bundle id 形状、但不属于已安装/运行中 app 的数据。
// 默认不勾（界面显示「需确认」），清理一律移到废纸篓。
func residueRules() []Rule {
	return inCategory(CatResidue, []Rule{{
		ID: "residue.bundles", Title: i18n.T("卸载残留"), Target: Whole, Disposal: ToTrash, Default: false,
		Custom: residueCandidates,
		Note:   i18n.T("对应 app 已不在安装列表里，也可能是命令行工具或系统组件的数据；确认不再需要再清理，会移到废纸篓。"),
	}})
}

type residueKind int

const (
	residuePlain residueKind = iota
	residuePrefs
	residueByHost
	residueGroup
	residueSaved
	residueCookies
	residueAgents
)

type residueRoot struct {
	rel  string
	kind residueKind
}

var residueRoots = []residueRoot{
	{"Library/Application Support", residuePlain},
	{"Library/Containers", residuePlain},
	{"Library/HTTPStorages", residuePlain},
	{"Library/WebKit", residuePlain},
	{"Library/Application Scripts", residuePlain},
	{".config", residuePlain},
	{".cache", residuePlain},
	{".local/share", residuePlain},
	{"Library/Preferences", residuePrefs},
	{"Library/Preferences/ByHost", residueByHost},
	{"Library/Group Containers", residueGroup},
	{"Library/Saved Application State", residueSaved},
	{"Library/Cookies", residueCookies},
	{"Library/LaunchAgents", residueAgents},
}

func residueCandidates(ctx context.Context, env *Env) ([]Candidate, error) {
	snap, err := env.Processes(ctx)
	if err != nil || snap == nil {
		return nil, errors.New(i18n.T("无法读取进程列表，无法判断卸载残留"))
	}
	ix, err := scanInstalled(ctx, env)
	if err != nil {
		return nil, err
	}
	for id := range snap.BundleIDs {
		ix.add(id)
	}
	var tokens []string
	for _, app := range snap.Uncertain {
		name := strings.ToLower(strings.TrimSuffix(filepath.Base(app), ".app"))
		compact := strings.ReplaceAll(name, " ", "")
		first := ""
		if fs := strings.Fields(name); len(fs) > 0 {
			first = fs[0]
		}
		for _, tk := range []string{compact, first} {
			if len(tk) >= 3 && !slices.Contains(tokens, tk) {
				tokens = append(tokens, tk)
			}
		}
	}

	var out []Candidate
	for _, root := range residueRoots {
		dir := env.expand("~/" + root.rel)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // 根目录不存在或读不了：跳过这个位置，不列项（宁可不删）
		}
		for _, e := range entries {
			raw := e.Name()
			if strings.HasPrefix(raw, ".") {
				continue
			}
			abs := filepath.Join(dir, raw)
			info, err := os.Lstat(abs)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			isDir, isFile := info.IsDir(), info.Mode().IsRegular()
			if !isDir && !isFile {
				continue
			}
			origID, ok := residueID(root.kind, raw, isFile)
			if !ok {
				continue
			}
			id := strings.ToLower(origID)
			if root.kind == residuePlain && root.rel == "Library/Application Support" && isDir && hasElectronLeaf(abs) {
				continue // 顶层是 Electron 缓存目录：和「App 缓存 › App 网页缓存」重复
			}
			if root.rel == "Library/Containers" && isDir && residueContainerStub(abs) {
				continue
			}
			group := root.kind == residueGroup
			if root.rel == "Library/Containers" && (id == "com.tencent.xinwechat" || id == "com.tencent.weworkmac") {
				continue // 通讯工具类目已覆盖这些容器里的日志和缓存，不重复列出
			}
			if ix.owns(id) || (group && ix.ownsGroup(id)) {
				continue
			}
			if protectedName(origID) || protectedName(id) || protectedName(raw) || protectedPath(abs, env.Home) || whitelisted(abs, env) {
				continue
			}
			if validatePath(abs, env, true) != nil {
				continue
			}
			matchedUncertain := false
			for _, tk := range tokens {
				if strings.Contains(id, tk) {
					matchedUncertain = true
					break
				}
			}
			if matchedUncertain {
				continue
			}
			out = append(out, Candidate{Path: abs, Target: Whole, Group: id})
		}
	}
	return out, ctx.Err()
}

var (
	residueUUID = regexp.MustCompile(`^[0-9A-Fa-f-]{8,}$`)
	residueTeam = regexp.MustCompile(`^[A-Z0-9]{10}\.`)
)

// residueID 把目录里的原始名字还原成小写 bundle id；不像 bundle id 的返回 false。
func residueID(kind residueKind, raw string, isFile bool) (string, bool) {
	id := raw
	switch kind {
	case residuePrefs:
		if !isFile || !strings.HasSuffix(raw, ".plist") {
			return "", false
		}
		id = strings.TrimSuffix(raw, ".plist")
	case residueByHost:
		if !isFile || !strings.HasSuffix(raw, ".plist") {
			return "", false
		}
		id = strings.TrimSuffix(raw, ".plist")
		if i := strings.LastIndex(id, "."); i > 0 && residueUUID.MatchString(id[i+1:]) {
			id = id[:i]
		}
	case residueGroup:
		id = strings.TrimPrefix(id, "group.")
		id = residueTeam.ReplaceAllString(id, "")
	case residueSaved:
		if !strings.HasSuffix(raw, ".savedState") {
			return "", false
		}
		id = strings.TrimSuffix(raw, ".savedState")
	case residueCookies:
		if !isFile || !strings.HasSuffix(raw, ".binarycookies") {
			return "", false
		}
		id = strings.TrimSuffix(raw, ".binarycookies")
	case residueAgents:
		if !isFile || !strings.HasSuffix(raw, ".plist") {
			return "", false
		}
		id = strings.TrimSuffix(raw, ".plist")
	}
	if !bundleLike.MatchString(id) {
		return "", false
	}
	return id, true
}

// hasElectronLeaf 报告目录顶层有没有 Electron / Chromium 可重建缓存目录。
func hasElectronLeaf(dir string) bool {
	for _, leaf := range electronLeaves {
		if info, err := os.Stat(filepath.Join(dir, leaf)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// residueContainerStub：只剩系统元数据的 Container 空壳（同 apps/files.go 的 containerStub）。
func residueContainerStub(p string) bool {
	es, err := os.ReadDir(p)
	if err != nil {
		return false
	}
	for _, e := range es {
		if e.Name() != ".com.apple.containermanagerd.metadata.plist" {
			return false
		}
	}
	return true
}
