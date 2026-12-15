// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
