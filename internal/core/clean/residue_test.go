// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vole/internal/core/leftovers"
)

// writeApp 在 dir 下造一个 .app（Info.plist 是 XML plist，plutil 用真的读）。
func writeApp(t *testing.T, dir, name, bundleID string) string {
	t.Helper()
	app := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>%s</string></dict></plist>`, bundleID)
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestScanInstalledApps(t *testing.T) {
	f := newFakeEnv(t)
	root := f.AppRoots[0]
	writeApp(t, root, "Foo.app", "com.example.foo")
	writeApp(t, filepath.Join(root, "Utilities"), "Bar.app", "com.example.bar")
	cask := filepath.Join(t.TempDir(), "Caskroom", "Baz.app")
	writeApp(t, filepath.Dir(cask), "Baz.app", "com.example.baz")
	if err := os.Symlink(cask, filepath.Join(root, "Link.app")); err != nil {
		t.Fatal(err)
	}

	ix, err := scanInstalled(context.Background(), f.Env)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"com.example.foo", "com.example.bar", "com.example.baz"} {
		if !ix.ids[id] {
			t.Fatalf("应找到已安装 app %s：%v", id, ix.ids)
		}
	}
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"com.example.foo", true},
		{"com.example.foo.helper", true},
		{"com.example", true},
		{"com.other.app", false},
	} {
		if got := ix.owns(tc.id); got != tc.want {
			t.Fatalf("owns(%q) = %v，应为 %v", tc.id, got, tc.want)
		}
	}
	if !ix.ownsGroup("com.example.shared") || ix.ownsGroup("com.other.shared") {
		t.Fatal("Group Containers 应排除已装 app 同厂商前两段")
	}
}

func TestScanInstalledErrors(t *testing.T) {
	f := newFakeEnv(t)
	if _, err := scanInstalled(context.Background(), f.Env); err == nil {
		t.Fatal("没有任何 .app 时应报错")
	}
	f.AppRoots = []string{filepath.Join(f.Home, "Headquarters")}
	if _, err := scanInstalled(context.Background(), f.Env); err == nil {
		t.Fatal("只有一个不存在的根目录时应报错（没有扫到任何 app）")
	}
	// 不存在的根目录和有 app 的根目录一起出现：忽略不存在的那个
	root := filepath.Join(t.TempDir(), "Applications")
	writeApp(t, root, "Foo.app", "com.example.foo")
	bad := writeApp(t, root, "Bad.app", "com.example.bad")
	if err := os.Remove(filepath.Join(bad, "Contents", "Info.plist")); err != nil {
		t.Fatal(err)
	}
	f.AppRoots = []string{filepath.Join(f.Home, "Missing"), root}
	ix, err := scanInstalled(context.Background(), f.Env)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.owns("com.example.foo") {
		t.Fatal("读不了 Info.plist 的 app 只跳过它自己，不影响别的 app")
	}
}

func categoryOf(res *ScanResult, id string) (CategoryResult, bool) {
	for _, c := range res.Categories {
		if c.ID == id {
			return c, true
		}
	}
	return CategoryResult{}, false
}

func TestResidueScan(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.procs.BundleIDs["com.running.app"] = t.TempDir()
	f.procs.Uncertain = []string{"/Applications/Ghost App.app"}

	want := map[string]string{
		"~/Library/Application Support/com.gone.app":                                            "com.gone.app",
		"~/Library/Containers/com.gone.cont":                                                    "com.gone.cont",
		"~/Library/Preferences/com.gone.pref.plist":                                             "com.gone.pref",
		"~/Library/Preferences/ByHost/com.gone.host.12345678-1234-1234-1234-123456789ABC.plist": "com.gone.host",
		"~/Library/Group Containers/group.com.gone.shared":                                      "com.gone.shared",
		"~/Library/Saved Application State/com.gone.state.savedState":                           "com.gone.state",
		"~/Library/HTTPStorages/com.gone.http":                                                  "com.gone.http",
		"~/Library/WebKit/com.gone.webkit":                                                      "com.gone.webkit",
		"~/Library/Cookies/com.gone.cookie.binarycookies":                                       "com.gone.cookie",
		"~/Library/LaunchAgents/com.gone.agent.plist":                                           "com.gone.agent",
		"~/Library/Application Scripts/com.gone.script":                                         "com.gone.script",
		"~/.config/com.gone.config":                                                             "com.gone.config",
		"~/.cache/com.gone.cache":                                                               "com.gone.cache",
		"~/.local/share/com.gone.share":                                                         "com.gone.share",
	}
	files := map[string]bool{
		"~/Library/Preferences/com.gone.pref.plist":                                             true,
		"~/Library/Preferences/ByHost/com.gone.host.12345678-1234-1234-1234-123456789ABC.plist": true,
		"~/Library/Cookies/com.gone.cookie.binarycookies":                                       true,
		"~/Library/LaunchAgents/com.gone.agent.plist":                                           true,
	}
	for p := range want {
		rel := strings.TrimPrefix(strings.TrimPrefix(p, "~/"), "/")
		if files[p] {
			f.file(t, rel, 1000)
		} else {
			f.file(t, rel+"/blob", 1000)
		}
	}

	// 不该列出的
	for _, rel := range []string{
		"Library/Application Support/com.installed.app/x",
		"Library/Application Support/com.installed.app.helper/x",
		"Library/Application Support/com.running.app/x",
		"Library/Application Support/com.apple.foo/x",
		"Library/Application Support/com.microsoft.foo/x",
		"Library/Application Support/Foo/x",
		"Library/Application Support/.com.hidden.app/x",
		"Library/Preferences/plain.plist",
		"Library/Caches/com.gone.app/x",
		"Library/Logs/com.gone.app/x",
		"Library/Application Support/com.gone.electron/Cache/x",
		"Library/Group Containers/group.com.installed.shared/x",
		"Library/Preferences/com.ghost.app.plist",
	} {
		f.file(t, rel, 1000)
	}
	f.file(t, "Library/Containers/com.gone.stub/.com.apple.containermanagerd.metadata.plist", 1000)
	if err := os.Symlink(filepath.Join(f.Home, "Library/Application Support/com.gone.app"), filepath.Join(f.Home, "Library/Application Support/com.link.app")); err != nil {
		t.Fatal(err)
	}

	res := scanAll(t, f)
	cat, ok := categoryOf(res, CatResidue)
	if !ok {
		t.Fatal("应有卸载残留类目")
	}
	if cat.Note != "" {
		t.Fatalf("不该有类别错误：%s", cat.Note)
	}
	got := map[string]Item{}
	for _, it := range cat.Items {
		got[it.ID] = it
	}
	for pretty, group := range want {
		id := "residue.bundles:" + pretty
		it, ok := got[id]
		if !ok {
			t.Fatalf("应列出 %s；实际：%v", id, keysOf(got))
		}
		if it.Category != CatResidue || it.RuleID != "residue.bundles" || it.Default || it.Disposal != ToTrash ||
			it.Target != Whole || it.Group != group || it.Size <= 0 || it.Title != "卸载残留" {
			t.Fatalf("%s 属性不对：%+v", id, it)
		}
	}
	for _, bad := range []string{
		"residue.bundles:~/Library/Application Support/com.installed.app",
		"residue.bundles:~/Library/Application Support/com.installed.app.helper",
		"residue.bundles:~/Library/Application Support/com.running.app",
		"residue.bundles:~/Library/Application Support/com.apple.foo",
		"residue.bundles:~/Library/Application Support/com.microsoft.foo",
		"residue.bundles:~/Library/Application Support/Foo",
		"residue.bundles:~/Library/Application Support/.com.hidden.app",
		"residue.bundles:~/Library/Application Support/com.link.app",
		"residue.bundles:~/Library/Application Support/com.gone.electron",
		"residue.bundles:~/Library/Preferences/plain.plist",
		"residue.bundles:~/Library/Caches/com.gone.app",
		"residue.bundles:~/Library/Logs/com.gone.app",
		"residue.bundles:~/Library/Group Containers/group.com.installed.shared",
		"residue.bundles:~/Library/Preferences/com.ghost.app.plist",
		"residue.bundles:~/Library/Containers/com.gone.stub",
	} {
		if _, ok := got[bad]; ok {
			t.Fatalf("不该列出 %s", bad)
		}
	}
}

func keysOf(m map[string]Item) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestResidueFailClosed(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.file(t, "Library/Preferences/com.gone.pref.plist", 1000)
	f.procErr = errors.New("ps failed")
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	if len(cat.Items) != 0 || cat.Note == "" {
		t.Fatalf("读不到进程列表时不列项且有说明：%+v", cat)
	}

	f2 := newFakeEnv(t)
	f2.file(t, "Library/Preferences/com.gone.pref.plist", 1000)
	res2 := scanAll(t, f2)
	cat2, _ := categoryOf(res2, CatResidue)
	if len(cat2.Items) != 0 || cat2.Note == "" {
		t.Fatalf("找不到已安装 app 时不列项且有说明：%+v", cat2)
	}
}

func TestResidueRunMovesToTrash(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	orig := f.file(t, "Library/Preferences/com.gone.pref.plist", 1000)
	res := scanAll(t, f)
	it := mustFind(t, res, "residue.bundles:~/Library/Preferences/com.gone.pref.plist")
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("应清理成功：%+v", rep.Outcomes)
	}
	if exists(orig) || !exists(filepath.Join(f.Home, ".Trash", "com.gone.pref.plist")) {
		t.Fatal("卸载残留应移到废纸篓")
	}
}

func TestResidueReinstalledBeforeRunSkipped(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	orig := f.file(t, "Library/Preferences/com.gone.pref.plist", 1000)
	res := scanAll(t, f)
	it := mustFind(t, res, "residue.bundles:~/Library/Preferences/com.gone.pref.plist")
	writeApp(t, f.AppRoots[0], "Returned.app", "com.gone.pref")
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped {
		t.Fatalf("重装 app 后应跳过：%+v", rep.Outcomes)
	}
	if !exists(orig) {
		t.Fatal("重装后原数据应保留")
	}
}

func TestScanInstalledFollowsSymlinks(t *testing.T) {
	f := newFakeEnv(t)
	realRoot := filepath.Join(t.TempDir(), "Applications")
	writeApp(t, realRoot, "Foo.app", "com.example.foo")
	linkRoot := filepath.Join(t.TempDir(), "AppsLink")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatal(err)
	}
	f.AppRoots = []string{linkRoot}
	ix, err := scanInstalled(context.Background(), f.Env)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.owns("com.example.foo") {
		t.Fail()
	}

	ext := filepath.Join(t.TempDir(), "Vendor")
	writeApp(t, ext, "Bar.app", "com.example.bar")
	if err := os.Symlink(ext, filepath.Join(realRoot, "Vendor")); err != nil {
		t.Fatal(err)
	}
	ix, err = scanInstalled(context.Background(), f.Env)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.owns("com.example.bar") {
		t.Fatal("符号链接的沿途目录也要跟随，找到里面的 app")
	}
}

func TestReadBundleIDHandlesDataAndDate(t *testing.T) {
	f := newFakeEnv(t)
	app := filepath.Join(t.TempDir(), "Weird.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.example.weird</string>
<key>SomeData</key><data>AQID</data>
<key>SomeDate</key><date>2020-01-01T00:00:00Z</date>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	f.AppRoots = []string{filepath.Dir(app)}
	ix, err := scanInstalled(context.Background(), f.Env)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.owns("com.example.weird") {
		t.Fatal("Info.plist 含 data/date 也要能读出 bundle id")
	}
}

func TestScanInstalledUnreadableSubdirFailsClosed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Foo.app", "com.example.foo")
	hidden := filepath.Join(f.AppRoots[0], "Hidden")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(hidden, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0o755) })
	if _, err := scanInstalled(context.Background(), f.Env); err == nil {
		t.Fatal("AppRoots 下读不了的子目录应让整个扫描报错")
	}
}

func TestResidueProtectedNamesKeepCase(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	paths := []string{
		"Library/Preferences/com.panic.Nova.plist",
		"Library/Preferences/ByHost/com.panic.Nova.12345678-1234-1234-1234-123456789ABC.plist",
		"Library/Group Containers/group.com.perplexity.Perplexity/x",
		"Library/Saved Application State/com.macromates.TextMate.savedState/x",
		"Library/Cookies/com.panic.Nova.binarycookies",
		"Library/LaunchAgents/com.panic.Nova.plist",
	}
	for _, rel := range paths {
		if strings.Contains(rel, ".plist") || strings.Contains(rel, ".binarycookies") {
			if !strings.Contains(rel, "/x") {
				f.file(t, rel, 1000)
				continue
			}
		}
		f.file(t, rel+"/blob", 1000)
	}
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		t.Fatalf("受保护的大小写敏感项不该列出：%s", it.ID)
	}
}

func TestResidueCommsContainersNotDuplicated(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.file(t, "Library/Containers/com.tencent.xinWeChat/Data/Documents/app_data/log/a.log", 1000)
	f.file(t, "Library/Containers/com.tencent.WeWorkMac/Data/x", 1000)
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		if strings.Contains(it.Path, "com.tencent.xinWeChat") || strings.Contains(it.Path, "com.tencent.WeWorkMac") {
			t.Fatalf("通讯工具已覆盖的容器不该在卸载残留重复列出：%s", it.ID)
		}
	}
}

func TestResidueGroupTeamPrefix(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.file(t, "Library/Group Containers/ABCDE12345.com.gone.team/x", 1000)
	res := scanAll(t, f)
	it := mustFind(t, res, "residue.bundles:~/Library/Group Containers/ABCDE12345.com.gone.team")
	if it.Group != "com.gone.team" {
		t.Fatalf("团队 ID 前缀应还原：%q", it.Group)
	}
}

func TestResidueReinstalledMidBatchSkipped(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.file(t, "Library/Preferences/com.gone.one.plist", 2000)
	two := f.file(t, "Library/Preferences/com.gone.two.plist", 1000)
	res := scanAll(t, f)
	one := mustFind(t, res, "residue.bundles:~/Library/Preferences/com.gone.one.plist")
	second := mustFind(t, res, "residue.bundles:~/Library/Preferences/com.gone.two.plist")
	rep := Run(context.Background(), f.Env, []Item{one, second}, RunOptions{Progress: func(done, total int, o Outcome) {
		if done == 1 {
			writeApp(t, f.AppRoots[0], "Returned.app", "com.gone.two")
		}
	}})
	if len(rep.Outcomes) != 2 || rep.Outcomes[0].Status != StatusDone || rep.Outcomes[1].Status != StatusSkipped {
		t.Fatalf("批量清理中重装 app 后，后续项应跳过：%+v", rep.Outcomes)
	}
	if !exists(two) {
		t.Fatal("重装后数据应保留")
	}
}

func TestResidueSkipsPackageBackupsAndCacheFiles(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.file(t, "Library/Application Support/PicGo-3.0.3-backup.app/Contents/Info.plist", 1000)
	f.file(t, "Library/Application Support/com.foo.app.bundle/Info.plist", 1000)
	f.file(t, ".cache/p10k-dump-xian.zsh.zwc", 1000)
	f.file(t, ".config/com.gone.config-file/x", 1000)
	f.file(t, ".config/com.gone.configfile", 1000)
	f.file(t, ".cache/com.gone.cache-dir/blob", 1000)
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	got := map[string]Item{}
	for _, it := range cat.Items {
		got[it.ID] = it
	}
	for _, bad := range []string{
		"residue.bundles:~/Library/Application Support/PicGo-3.0.3-backup.app",
		"residue.bundles:~/Library/Application Support/com.foo.app.bundle",
		"residue.bundles:~/.cache/p10k-dump-xian.zsh.zwc",
		"residue.bundles:~/.config/com.gone.configfile",
	} {
		if _, ok := got[bad]; ok {
			t.Fatalf("不该列出 %s", bad)
		}
	}
	for _, want := range []string{"residue.bundles:~/.cache/com.gone.cache-dir", "residue.bundles:~/.config/com.gone.config-file"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("应列出 %s", want)
		}
	}
}

func TestResidueSkipsInstalledVendorComponents(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Chrome.app", "com.google.Chrome")
	f.file(t, "Library/HTTPStorages/com.google.GoogleUpdater/x", 1000)
	f.file(t, "Library/Preferences/com.google.helper.plist", 1000)
	f.file(t, "Library/Application Support/com.other.service/x", 1000)
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		if strings.Contains(it.Group, "com.google.") {
			t.Fatalf("已装 app 同厂商组件不该列出：%s", it.ID)
		}
	}
	if mustFind(t, res, "residue.bundles:~/Library/Application Support/com.other.service").Group != "com.other.service" {
		t.Fatal("其他厂商的残留应保留")
	}
}

func TestResidueSkipsAppleSystemIDs(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	paths := []string{
		"Library/Preferences/group.com.apple.mail.plist",
		"Library/Preferences/systemgroup.com.apple.icloud.searchpartyd.sharedsettings.plist",
		"Library/Group Containers/group.is.workflow.my.app/blob",
		"Library/Group Containers/group.is.workflow.shortcuts/blob",
		"Library/Group Containers/243LU875E5.groups.com.apple.podcasts/blob",
	}
	for _, p := range paths {
		f.file(t, p, 1000)
	}
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	if len(cat.Items) != 0 {
		for _, it := range cat.Items {
			t.Fatalf("Apple 系统项不该列出：%s", it.ID)
		}
	}
}

func TestResidueTeamAndGroupPrefix(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.file(t, "Library/Group Containers/ABCDE12345.group.com.gone.team/blob", 1000)
	res := scanAll(t, f)
	it := mustFind(t, res, "residue.bundles:~/Library/Group Containers/ABCDE12345.group.com.gone.team")
	if it.Group != "com.gone.team" {
		t.Fatalf("团队 ID + group. 前缀应还原：%q", it.Group)
	}
}

func TestResidueSkipsNestedInstalledApps(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Main.app", "com.acme.main")
	writeApp(t, filepath.Join(f.AppRoots[0], "Main.app", "Contents", "Frameworks"), "Old Cleaner.app", "com.legacy.cleaner")
	f.file(t, "Library/Application Support/com.legacy.cleaner/x", 1000)
	f.file(t, "Library/Application Support/com.other.uninstalled/x", 1000)
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		if it.Group == "com.legacy.cleaner" {
			t.Fatalf("已装 app 内嵌的辅助 app 数据不该列出：%s", it.ID)
		}
	}
	mustFind(t, res, "residue.bundles:~/Library/Application Support/com.other.uninstalled")
}

func TestResidueSkipsActiveLaunchAgents(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	exe := f.file(t, "bin/helper", 100)
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	// 活跃 agent：Program 存在
	active := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>com.gone.active</string><key>Program</key><string>%s</string></dict></plist>`, exe)
	f.file(t, "Library/LaunchAgents/com.gone.active.plist", 100)
	if err := os.WriteFile(filepath.Join(f.Home, "Library/LaunchAgents/com.gone.active.plist"), []byte(active), 0o644); err != nil {
		t.Fatal(err)
	}
	// Program 指向已装 app 内的组件，同时把组件 id 加入已安装集合
	upd := writeApp(t, f.AppRoots[0], "Upd.app", "com.updater.app")
	updex := filepath.Join(upd, "Contents", "MacOS", "Upd")
	if err := os.MkdirAll(filepath.Dir(updex), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(updex, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	agent2 := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>com.gone.updater.wake</string><key>ProgramArguments</key><array><string>%s</string><string>--wake</string></array></dict></plist>`, updex)
	if err := os.WriteFile(filepath.Join(f.Home, "Library/LaunchAgents/com.gone.updater.wake.plist"), []byte(agent2), 0o644); err != nil {
		t.Fatal(err)
	}
	f.file(t, "Library/HTTPStorages/com.updater.app/x", 1000)
	// 死掉的 agent 仍是候选
	dead := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>com.gone.dead</string><key>Program</key><string>/nonexistent/bin/dead</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(f.Home, "Library/LaunchAgents/com.gone.dead.plist"), []byte(dead), 0o644); err != nil {
		t.Fatal(err)
	}
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		if it.ID == "residue.bundles:~/Library/LaunchAgents/com.gone.active.plist" ||
			it.ID == "residue.bundles:~/Library/LaunchAgents/com.gone.updater.wake.plist" ||
			strings.Contains(it.ID, "com.updater.app") {
			t.Fatalf("活跃 LaunchAgent 或其 app 数据不该列出：%s", it.ID)
		}
	}
	mustFind(t, res, "residue.bundles:~/Library/LaunchAgents/com.gone.dead.plist")
}

func TestResidueSkipsKnownNonAppIDs(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	for _, p := range []string{
		"Library/Preferences/com.firebase.FIRInstallations.plist",
		"Library/Preferences/com.segment.storage.oai.plist",
		"Library/Preferences/org.webkit.Playwright.plist",
		"Library/Preferences/com.github.Electron.plist",
		"Library/Preferences/jetbrains.jetprofile.asset.plist",
		"Library/HTTPStorages/org.sparkle-project.DownloaderService/x",
	} {
		f.file(t, p, 1000)
	}
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	if len(cat.Items) != 0 {
		for _, it := range cat.Items {
			t.Fatalf("已知非 app / SDK 项不该列出：%s", it.ID)
		}
	}
}

func TestResidueTempLeftovers(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	f.procs.BundleIDs["com.running.app"] = "/Applications/Running.app"
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.DarwinCache = filepath.Join(base, "C")
	f.DarwinTemp = filepath.Join(base, "T")
	for _, d := range []string{f.DarwinCache, f.DarwinTemp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeAt := func(p string, size int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{
		filepath.Join(f.DarwinTemp, "com.gone.temp"):                                "com.gone.temp",
		filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+com.gone.webkit"):         "com.gone.webkit",
		filepath.Join(f.DarwinCache, "com.gone.cache"):                              "com.gone.cache",
		filepath.Join(f.DarwinCache, "com.apple.WebKit.Networking+com.gone.webkit"): "com.gone.webkit",
		filepath.Join(f.DarwinTemp, "com.apple.WebKit.WebContent+com.gone.webkit"):  "com.gone.webkit",
	}
	for p := range want {
		writeAt(filepath.Join(p, "blob"), 1000)
	}
	// 不该列出：已装 / 运行中 app、系统项、不是 bundle id 的 WebKit 临时目录、别的普通名字
	for _, p := range []string{
		filepath.Join(f.DarwinTemp, "com.installed.app"),
		filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+com.installed.app"),
		filepath.Join(f.DarwinTemp, "com.running.app"),
		filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+com.apple.foo"),
		filepath.Join(f.DarwinTemp, "com.apple.SafariAgent"),
		filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+Echo-123abc"),
		filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU"),
		filepath.Join(f.DarwinTemp, "plain"),
	} {
		writeAt(filepath.Join(p, "blob"), 1000)
	}
	res := scanAll(t, f)
	for p, group := range want {
		it := mustFind(t, res, "residue.bundles:"+p)
		if it.Group != group {
			t.Errorf("%s 的 Group = %q，应为 %q", p, it.Group, group)
		}
	}
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		if _, ok := want[it.Path]; !ok {
			t.Errorf("不该列出 %s", it.ID)
		}
	}
	// 清理这些临时残留也要能通过复核并移到废纸篓
	it := mustFind(t, res, "residue.bundles:"+filepath.Join(f.DarwinTemp, "com.gone.temp"))
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("临时残留应移到废纸篓：%+v", rep.Outcomes)
	}
	if exists(it.Path) || !exists(filepath.Join(f.Home, ".Trash", "com.gone.temp")) {
		t.Fatal("应移到废纸篓")
	}
}

func TestResidueActiveLaunchAgentWithNonJSONPlist(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	exe := f.file(t, "bin/helper", 100)
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>com.gone.active.data</string>
<key>Program</key><string>%s</string>
<key>SomeData</key><data>AQID</data>
<key>SomeDate</key><date>2026-12-16T00:00:00Z</date>
</dict></plist>`, exe)
	dir := filepath.Join(f.Home, "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "com.gone.active.data.plist"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res := scanAll(t, f)
	cat, _ := categoryOf(res, CatResidue)
	for _, it := range cat.Items {
		if it.ID == "residue.bundles:~/Library/LaunchAgents/com.gone.active.data.plist" {
			t.Fatalf("含 data/date 的活跃 LaunchAgent 不该列出：%s", it.ID)
		}
	}
}

func TestResidueReceiptSiblingRemovedByForgetCountsDone(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	rtemp := func(name string) string {
		d := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if real, err := filepath.EvalSymlinks(d); err == nil {
			d = real
		}
		return d
	}
	roots := leftovers.Roots{Library: rtemp("Library"), LocalBin: rtemp("bin"), Receipts: rtemp("receipts")}
	f.LeftoverRoots = &roots
	pkg := "com.gone.leftover"
	bom := filepath.Join(roots.Receipts, pkg+".bom")
	plist := filepath.Join(roots.Receipts, pkg+".plist")
	for _, p := range []string{bom, plist} {
		if err := os.WriteFile(p, make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := scanAll(t, f)
	bomItem := mustFind(t, res, "residue.bundles:"+bom)
	plistItem := mustFind(t, res, "residue.bundles:"+plist)

	var calls int
	f.RunAdmin = func(_ context.Context, script string) ([]byte, error) {
		calls++
		if !strings.Contains(script, "pkgutil --forget '"+pkg+"'") {
			t.Fatalf("应先注销包记录：\n%s", script)
		}
		// pkgutil --forget 会同时删掉同包的 .bom 和 .plist，脚本里的 mv 找不到文件
		for _, p := range []string{bom, plist} {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}
		return []byte("VOLE:0:GONE\n"), nil
	}
	rep := Run(context.Background(), f.Env, []Item{bomItem, plistItem}, RunOptions{})
	if calls != 1 {
		t.Fatalf("admin calls = %d", calls)
	}
	if len(rep.Outcomes) != 2 || rep.Outcomes[0].Status != StatusDone || rep.Outcomes[1].Status != StatusDone {
		t.Fatalf("同包另一个 receipt 已被 pkgutil --forget 删掉，应算已清理而不是跳过：%+v", rep.Outcomes)
	}
}

func TestResidueScansSystemLeftoversAndMicrosoftTemp(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	writeApp(t, f.AppRoots[0], "Microsoft Edge.app", "com.microsoft.edgemac") // 同厂商已装 app 不应挡掉已知卸载残留
	rtemp := func(name string) string {
		d := filepath.Join(t.TempDir(), name)
		_ = os.MkdirAll(d, 0o755)
		if real, err := filepath.EvalSymlinks(d); err == nil {
			d = real
		}
		return d
	}
	f.DarwinTemp = rtemp("T")
	f.DarwinCache = rtemp("C")
	_ = os.MkdirAll(f.DarwinTemp, 0o755)
	_ = os.MkdirAll(f.DarwinCache, 0o755)
	roots := leftovers.Roots{
		Library:  rtemp("Library"),
		LocalBin: rtemp("bin"),
		Receipts: rtemp("receipts"),
	}
	f.LeftoverRoots = &roots
	writeRoot := func(p string, size int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rewards := filepath.Join(roots.Library, "Application Support/Microsoft/Rewards")
	writeRoot(filepath.Join(rewards, "data"), 8000)
	receipt := filepath.Join(roots.Receipts, "com.microsoft.rewards.desktop.plist")
	writeRoot(receipt, 1000)
	writeRoot(filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+com.microsoft.rewards.desktop/x"), 4000)

	res := scanAll(t, f)
	for _, p := range []string{rewards, receipt} {
		it := mustFind(t, res, "residue.bundles:"+p)
		if !it.NeedsAdmin {
			t.Fatalf("%s 应标记 NeedsAdmin", p)
		}
		if p == receipt && it.PackageID != "com.microsoft.rewards.desktop" {
			t.Fatalf("receipt 应带 PackageID：%q", it.PackageID)
		}
		if it.Group != "com.microsoft.rewards.desktop" {
			t.Fatalf("%s Group = %q", p, it.Group)
		}
	}
	if _, ok := find(res, "residue.bundles:"+filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+com.microsoft.rewards.desktop")); !ok {
		t.Fatal("Microsoft Rewards 的 WebKit 临时目录应能扫描到（保护前缀例外）")
	}

	// 清理系统级项：一次管理员调用，删除后标为已清理
	it := mustFind(t, res, "residue.bundles:"+rewards)
	var adminCalls int
	f.RunAdmin = func(_ context.Context, script string) ([]byte, error) {
		adminCalls++
		if !strings.Contains(script, "/bin/mv ") {
			t.Fatalf("脚本应移动残留：\n%s", script)
		}
		if err := os.RemoveAll(rewards); err != nil {
			t.Fatal(err)
		}
		return []byte("VOLE:0:OK\n"), nil
	}
	rep := Run(context.Background(), f.Env, []Item{it}, RunOptions{})
	if adminCalls != 1 || len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusDone {
		t.Fatalf("系统残留清理结果：%d %#v", adminCalls, rep.Outcomes)
	}
	if exists(rewards) {
		t.Fatal("系统残留应被删除")
	}
}

// 卸载残留里的 WebKit 临时目录可能带 sunlnk，删不掉也不该列表：不然清理时会交给 Finder 弹系统警告。
func TestResidueSkipsUndeletableTempDir(t *testing.T) {
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.DarwinCache = filepath.Join(base, "C")
	f.DarwinTemp = filepath.Join(base, "T")
	for _, d := range []string{f.DarwinCache, f.DarwinTemp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	locked := filepath.Join(f.DarwinTemp, "com.apple.WebKit.GPU+com.gone.webkit")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "blob"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/chflags", "uchg", locked).CombinedOutput(); err != nil {
		t.Fatalf("设置 uchg：%v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("/usr/bin/chflags", "-R", "nouchg", base).Run() })

	res := scanAll(t, f)
	if it, ok := find(res, "residue.bundles:"+locked); ok {
		t.Fatalf("被标记为不能删除的目录不该列出：%+v", it)
	}
}

// 系统级残留的属主常是 root、权限 0700（如 /Library/Application Support 下的 helper 数据目录）：
// 普通用户读不了不是缺完全磁盘访问（FDA 也不给 root 权限），清理本来就走管理员授权，
// 应该保留可勾选、大小标未知，而不是被 BlockFDA 拦住。
func TestResidueAdminLeftoverUnreadableNotFDA(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	f := newFakeEnv(t)
	writeApp(t, f.AppRoots[0], "Installed.app", "com.installed.app")
	rtemp := func(name string) string {
		d := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if real, err := filepath.EvalSymlinks(d); err == nil {
			d = real
		}
		return d
	}
	roots := leftovers.Roots{Library: rtemp("Library"), LocalBin: rtemp("bin"), Receipts: rtemp("receipts")}
	f.LeftoverRoots = &roots
	dir := filepath.Join(roots.Library, "Application Support", "dev.linker.helper")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	it := mustFind(t, scanAll(t, f), "residue.bundles:"+dir)
	if it.Block == BlockFDA || it.Blocked != "" {
		t.Fatalf("读不了是因为属主是 root，不该标成需要完全磁盘访问：%+v", it)
	}
	if !it.NeedsAdmin {
		t.Fatalf("系统级残留应标 NeedsAdmin：%+v", it)
	}
	if !it.SizeUnknown {
		t.Fatalf("大小读不到应标 SizeUnknown（界面显示「—」）：%+v", it)
	}
}

// 用户目录里读不了的项（如 TCC 保护的容器）仍然按缺完全磁盘访问拦住。
func TestUserItemUnreadableStillNeedsFDA(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	f := newFakeEnv(t)
	dir := filepath.Join(f.Home, "Library", "Logs", "Unreadable")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "log"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	it := mustFind(t, scanAll(t, f), "logs.user:~/Library/Logs/Unreadable")
	if it.Block != BlockFDA || !it.SizeUnknown {
		t.Fatalf("用户目录读不了应标 BlockFDA + SizeUnknown：%+v", it)
	}
}
