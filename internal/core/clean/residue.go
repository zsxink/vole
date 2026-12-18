// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"vole/internal/core/fsops"
	"vole/internal/core/leftovers"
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
			scanNestedBundles(ctx, env, p, ix)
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
	return readPlistBundleID(ctx, env, filepath.Join(appPath, "Contents", "Info.plist"))
}

func readPlistBundleID(ctx context.Context, env *Env, plistPath string) (string, error) {
	out, err := plutilExtractRaw(ctx, env, "CFBundleIdentifier", plistPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func plutilExtractRaw(ctx context.Context, env *Env, key, plistPath string) ([]byte, error) {
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return env.Run(rctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-", plistPath)
}

// readBundleIDAny 支持 .app（Contents/Info.plist）和 .bundle（根目录 Info.plist）。
func readBundleIDAny(ctx context.Context, env *Env, bundlePath string) (string, error) {
	for _, rel := range []string{filepath.Join("Contents", "Info.plist"), "Info.plist"} {
		plist := filepath.Join(bundlePath, rel)
		if info, err := os.Stat(plist); err == nil && info.Mode().IsRegular() {
			return readPlistBundleID(ctx, env, plist)
		}
	}
	return "", os.ErrNotExist
}

// scanNestedBundles 找已装 app 内嵌的辅助 app / 插件（Frameworks 里的 helper、LoginItems、
// MacOS 下的 feedback.app、Resources 里的 updater 等）。只看常见位置并限深；读不了就跳过（尽力而为）。
func scanNestedBundles(ctx context.Context, env *Env, appPath string, ix *installedIndex) {
	for _, sd := range []struct {
		rel   string
		depth int
	}{
		{"Contents/Frameworks", 7},
		{"Contents/Library/LoginItems", 5},
		{"Contents/MacOS", 4},
		{"Contents/Resources", 7},
		{"Contents/PlugIns", 5},
		{"Contents/XPCServices", 5},
		{"Contents/Helpers", 5},
		{"Contents/Applications", 5},
	} {
		findBundles(ctx, env, filepath.Join(appPath, sd.rel), sd.depth, ix)
	}
}

func findBundles(ctx context.Context, env *Env, dir string, depth int, ix *installedIndex) {
	if depth <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		lower := strings.ToLower(name)
		p := filepath.Join(dir, name)
		if strings.HasSuffix(lower, ".app") || strings.HasSuffix(lower, ".bundle") {
			if id, err := readBundleIDAny(ctx, env, p); err == nil && id != "" {
				ix.add(id)
			}
			continue
		}
		if e.IsDir() {
			findBundles(ctx, env, p, depth-1, ix)
		}
	}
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

// ownsGroup 在 owns 之外按厂商前两段放宽：已装 app 的组件/共享容器经常不叫 app 自己的 bundle id
// （如 com.google.Chrome 的更新器 com.google.GoogleUpdater）。卸载残留扫描各目录都使用它，
// 宁可少列疑似项，也不把已装 app 的组件当残留。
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
	residueDarwin // Darwin 用户缓存 / 临时目录：<bundle id> 或 com.apple.WebKit.<进程>+<bundle id>
)

// webkitTempOwner 从 WebKit 网页进程的临时目录名（com.apple.WebKit.GPU+<bundle id>）取出 bundle id。
func webkitTempOwner(name string) (string, bool) {
	if !strings.HasPrefix(name, "com.apple.WebKit.") {
		return "", false
	}
	_, owner, ok := strings.Cut(name, "+")
	if !ok || owner == "" {
		return "", false
	}
	return owner, true
}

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
	activeAgents := scanActiveLaunchAgents(ctx, env, ix)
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

	roots := append([]residueRoot(nil), residueRoots...)
	for _, d := range []string{env.DarwinCache, env.DarwinTemp} {
		if d != "" {
			roots = append(roots, residueRoot{d, residueDarwin})
		}
	}
	var out []Candidate
	for _, root := range roots {
		dir := env.expand("~/" + root.rel)
		if root.kind == residueDarwin {
			dir = root.rel
		}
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
			if fsops.UndeletableInfo(info) {
				continue // WebKit 临时目录带 sunlnk：删不掉，还会把 Finder 卡住
			}
			if root.kind == residuePlain && (root.rel == ".config" || root.rel == ".cache" || root.rel == ".local/share") && !isDir {
				continue // XDG 配置目录里的散文件（p10k *.zwc 等）常带点号，不是 app 数据
			}
			if residuePackage(abs, isDir) {
				continue // 备份/嵌入的 .app/.bundle 包，不是 app 留下的数据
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
			if root.rel == "Library/LaunchAgents" && activeAgents[abs] {
				continue // 仍在运行/程序文件还在的 LaunchAgent，不是卸载残留
			}
			if root.rel == "Library/Containers" && (id == "com.tencent.xinwechat" || id == "com.tencent.weworkmac") {
				continue // 通讯工具类目已覆盖这些容器里的日志和缓存，不重复列出
			}
			if ix.owns(id) || (ix.ownsGroup(id) && !residueProtectedException(id)) {
				continue
			}
			if residueSystemID(origID) || residueSystemID(id) || (root.kind != residueDarwin && residueSystemID(raw)) {
				continue
			}
			if residueNonAppID(id) {
				continue
			}
			exempt := residueProtectedException(id)
			if (!exempt && (protectedName(origID) || protectedName(id) || (root.kind != residueDarwin && protectedName(raw)))) || protectedPath(abs, env.Home) || whitelisted(abs, env) {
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
	// 系统级卸载残留（/Library、/usr/local/bin、receipts）：规则在 leftovers 包里维护。
	rootsForLeftovers := leftovers.DefaultRoots()
	if env.LeftoverRoots != nil {
		rootsForLeftovers = *env.LeftoverRoots
	}
	lctx := ctx
	lenv := &leftovers.Env{Home: env.Home, Roots: rootsForLeftovers, Now: env.Now, Run: env.Run, RunAdmin: env.RunAdmin}
	seenSys := map[string]bool{}
	for _, it := range leftovers.ScanAll(lctx, lenv) {
		// 已知规则用的是精确 bundle id：同厂商其他已装 app（如 Microsoft Edge）不能挡掉 Rewards 残留。
		if ix.owns(it.Group) {
			continue
		}
		if validateLeftoverPath(it.Path, lenv) != nil {
			continue
		}
		seenSys[it.Path] = true
		out = append(out, Candidate{Path: it.Path, Target: Whole, Group: it.Group, NeedsAdmin: true,
			LaunchLabel: it.LaunchLabel, PackageID: it.PackageID})
	}
	for _, c := range genericSystemCandidates(lenv, ix) {
		if seenSys[c.Path] {
			continue
		}
		seenSys[c.Path] = true
		out = append(out, c)
	}
	return out, ctx.Err()
}

// genericSystemCandidates 扫 /Library 顶层和 receipts 里像 bundle id、但不属于已安装 app 的系统级残留。
func genericSystemCandidates(env *leftovers.Env, ix *installedIndex) []Candidate {
	var out []Candidate
	add := func(p, raw string, kind residueKind, launch bool) {
		p = filepath.Clean(p)
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		if validateLeftoverPath(p, env) != nil {
			return
		}
		if parent := filepath.Dir(p); func() bool { real, err := filepath.EvalSymlinks(parent); return err != nil || real != parent }() {
			return
		}
		idRaw, ok := residueID(kind, raw, info.Mode().IsRegular())
		if !ok {
			return
		}
		id := strings.ToLower(idRaw)
		if residueSystemID(idRaw) || residueSystemID(id) || residueNonAppID(id) {
			return
		}
		if ix.owns(id) || ix.ownsGroup(id) {
			return
		}
		if (protectedName(idRaw) || protectedName(id)) && !residueProtectedException(id) {
			return
		}
		c := Candidate{Path: p, Target: Whole, Group: id, NeedsAdmin: true}
		if launch {
			if strings.HasSuffix(raw, ".plist") {
				c.LaunchLabel = strings.TrimSuffix(raw, ".plist")
			}
		}
		out = append(out, c)
	}
	for _, root := range []struct {
		rel  string
		kind residueKind
	}{
		{"Application Support", residuePlain}, {"Caches", residuePlain}, {"Logs", residuePlain},
		{"Preferences", residuePrefs}, {"LaunchAgents", residueAgents}, {"LaunchDaemons", residueAgents},
		{"PrivilegedHelperTools", residuePlain},
	} {
		dir := filepath.Join(env.Roots.Library, root.rel)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			add(filepath.Join(dir, e.Name()), e.Name(), root.kind, root.rel == "LaunchDaemons")
		}
	}
	if entries, err := os.ReadDir(env.Roots.Receipts); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".plist") && !strings.HasSuffix(name, ".bom") {
				continue
			}
			p := filepath.Join(env.Roots.Receipts, name)
			info, err := os.Lstat(p)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			pkg := strings.TrimSuffix(strings.TrimSuffix(name, ".plist"), ".bom")
			if !bundleLike.MatchString(pkg) {
				continue
			}
			id := strings.ToLower(pkg)
			if ix.owns(id) || (ix.ownsGroup(id) && !residueProtectedException(id)) {
				continue
			}
			if (protectedName(pkg) || protectedName(id)) && !residueProtectedException(id) {
				continue
			}
			if validateLeftoverPath(p, env) != nil {
				continue
			}
			out = append(out, Candidate{Path: p, Target: Whole, Group: id, NeedsAdmin: true, PackageID: pkg})
		}
	}
	return out
}

// residueProtectedException：明确知道属于某个已卸载 app 的厂商保护前缀例外。
func residueProtectedException(id string) bool {
	return id == "com.microsoft.rewards.desktop" || id == "com.microsoft.bing.sunfish.updater"
}

func validateLeftoverPath(p string, env *leftovers.Env) error {
	if p == "" || !filepath.IsAbs(p) || p != filepath.Clean(p) {
		return errors.New("路径不规范")
	}
	ok := false
	for _, root := range []string{env.Roots.Library, env.Roots.LocalBin, env.Roots.Receipts} {
		if root != "" && strings.HasPrefix(p, filepath.Clean(root)+"/") {
			ok = true
		}
	}
	if !ok {
		return errors.New("不在系统残留目录里")
	}
	return nil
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
		// 名字可能是 group.<id>、TEAMID.<id> 或 TEAMID.group.<id>：循环去前缀，顺序不限。
		for {
			before := id
			id = strings.TrimPrefix(id, "group.")
			id = residueTeam.ReplaceAllString(id, "")
			if id == before {
				break
			}
		}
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
	case residueDarwin:
		if owner, ok := webkitTempOwner(raw); ok {
			id = owner
		}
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

func residueSystemID(id string) bool {
	l := strings.ToLower(id)
	for _, p := range []string{
		"com.apple.", "group.com.apple.", "groups.com.apple.", "systemgroup.com.apple.",
		"is.workflow.", "group.is.workflow.",
	} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}

// residueNonAppID 是常见 SDK / 框架 / 通用开发壳的 bundle id，不是已卸载 app 留下的数据。
func residueNonAppID(id string) bool {
	l := strings.ToLower(id)
	for _, p := range []string{
		"com.github.electron", "com.firebase.", "com.segment.", "org.webkit.playwright",
		"jetbrains.", "org.sparkle-project.",
	} {
		if p == "com.github.electron" || p == "org.webkit.playwright" {
			if l == p || strings.HasPrefix(l, p+".") {
				return true
			}
			continue
		}
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}

// scanActiveLaunchAgents 找 ~/Library/LaunchAgents 里 Program/ProgramArguments[0] 仍存在的 agent：
// 返回它们的绝对路径集合，并把程序所在 .app / .bundle 的 bundle id 加入已安装索引。
func scanActiveLaunchAgents(ctx context.Context, env *Env, ix *installedIndex) map[string]bool {
	active := map[string]bool{}
	dir := env.expand("~/Library/LaunchAgents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return active
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(strings.ToLower(e.Name()), ".plist") {
			continue
		}
		abs := filepath.Join(dir, e.Name())
		prog := launchAgentProgram(ctx, env, abs)
		if prog == "" {
			continue
		}
		prog = env.expand(prog)
		info, err := os.Stat(prog)
		if err != nil || info.IsDir() {
			continue
		}
		active[abs] = true
		if id := bundleIDForExecutable(ctx, env, prog); id != "" {
			ix.add(id)
		}
	}
	return active
}

func launchAgentProgram(ctx context.Context, env *Env, plistPath string) string {
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, err := env.Run(rctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath)
	cancel()
	if err == nil {
		var agent struct {
			Program          string   `json:"Program"`
			ProgramArguments []string `json:"ProgramArguments"`
		}
		if json.Unmarshal(out, &agent) == nil {
			if agent.Program != "" {
				return agent.Program
			}
			if len(agent.ProgramArguments) > 0 {
				return agent.ProgramArguments[0]
			}
		}
	}
	// plist 里有 <data>/<date> 时转 JSON 会失败；逐个 key 用 raw 抽。
	for _, key := range []string{"Program", "ProgramArguments.0"} {
		if out, err := plutilExtractRaw(ctx, env, key, plistPath); err == nil {
			if prog := strings.TrimSpace(string(out)); prog != "" {
				return prog
			}
		}
	}
	return ""
}

// bundleIDForExecutable 从可执行文件路径向上找最近的 .app / .bundle，读它的 CFBundleIdentifier。
func bundleIDForExecutable(ctx context.Context, env *Env, exe string) string {
	dir := filepath.Dir(exe)
	for {
		lower := strings.ToLower(filepath.Base(dir))
		if strings.HasSuffix(lower, ".app") || strings.HasSuffix(lower, ".bundle") {
			if id, err := readBundleIDAny(ctx, env, dir); err == nil && id != "" {
				return id
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// residuePackage 报告路径是不是以包后缀命名、且真的有 Info.plist 的 .app/.bundle 等；
// 只是恰好叫 com.gone.app 的数据目录不算（没有 Info.plist）。
func residuePackage(abs string, isDir bool) bool {
	lower := strings.ToLower(filepath.Base(abs))
	matched := false
	for _, suffix := range []string{".app", ".bundle", ".framework", ".plugin", ".prefpane"} {
		if strings.HasSuffix(lower, suffix) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	if !isDir {
		return true
	}
	for _, rel := range []string{filepath.Join("Contents", "Info.plist"), "Info.plist"} {
		if info, err := os.Stat(filepath.Join(abs, rel)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}
