// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
