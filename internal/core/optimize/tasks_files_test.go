// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCacheRefresh(t *testing.T) {
	h := newHarness(t)
	cache := h.mkdir("Library/Caches/com.apple.QuickLook.thumbnailcache")
	h.write("Library/Caches/com.apple.QuickLook.thumbnailcache/a", strings.Repeat("x", 100))
	// 一个 symlink 目标要跳过，不跟随
	os.Symlink("/etc", filepath.Join(h.env.Home, "Library/Caches/com.apple.iconservices"))
	c := checkCacheRefresh(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != cache || c.Size <= 0 {
		t.Fatalf("check = %+v", c)
	}
	h.reply("qlmanage", "", 0)
	o := runCacheRefresh(context.Background(), h.env, c)
	if o.Status != StatusApplied || o.Freed != c.Size {
		t.Fatalf("outcome = %+v", o)
	}
	if _, err := os.Lstat(cache); !os.IsNotExist(err) {
		t.Fatalf("缓存目录应删除：%v", err)
	}
	if len(h.calls("qlmanage")) != 2 {
		t.Fatalf("qlmanage 调用 = %+v", h.calls("qlmanage"))
	}

	h2 := newHarness(t)
	if c := checkCacheRefresh(context.Background(), h2.env); c.Status != StatusUnchanged {
		t.Fatalf("空目录应 unchanged：%+v", c)
	}
}

func TestSavedStateCleanup(t *testing.T) {
	h := newHarness(t)
	old := h.mkdir("Library/Saved Application State/com.example.old.savedState")
	h.write("Library/Saved Application State/com.example.old.savedState/data", "12345")
	recent := h.mkdir("Library/Saved Application State/com.example.new.savedState")
	tOld := h.now.Add(-31 * 24 * time.Hour)
	os.Chtimes(old, tOld, tOld)
	os.Chtimes(recent, h.now.Add(-time.Hour), h.now.Add(-time.Hour))
	c := checkSavedStateCleanup(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != old || c.Size <= 0 {
		t.Fatalf("check = %+v", c)
	}
	if len(c.Detail) != 1 || !strings.HasPrefix(c.Detail[0], "~/Library/Saved Application State/") {
		t.Fatalf("detail = %v", c.Detail)
	}
	o := runSavedStateCleanup(context.Background(), h.env, c)
	if o.Status != StatusApplied || o.Freed != c.Size {
		t.Fatalf("outcome = %+v", o)
	}
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatal("旧保存状态应删除")
	}
	if _, err := os.Lstat(recent); err != nil {
		t.Fatal("新的保存状态不应删除")
	}
}

func TestSavedStateRunRejectsReplaced(t *testing.T) {
	h := newHarness(t)
	old := h.mkdir("Library/Saved Application State/com.example.old.savedState")
	tOld := h.now.Add(-31 * 24 * time.Hour)
	os.Chtimes(old, tOld, tOld)
	c := checkSavedStateCleanup(context.Background(), h.env)
	// 扫描后被刷新成新的
	os.Chtimes(old, h.now, h.now)
	o := runSavedStateCleanup(context.Background(), h.env, c)
	if o.Status != StatusSkipped {
		t.Fatalf("变新的保存状态应跳过：%+v", o)
	}
	if _, err := os.Lstat(old); err != nil {
		t.Fatal("不应删除")
	}
}

func TestFixBrokenConfigsSkipsUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 可读任意文件")
	}
	h := newHarness(t)
	good := h.write("Library/Preferences/com.example.good.plist", "good")
	bad := h.write("Library/Preferences/com.example.bad.plist", "bad")
	apple := h.write("Library/Preferences/com.apple.foo.plist", "bad")
	unreadable := h.write("Library/Preferences/com.example.secret.plist", "bad")
	os.Chmod(unreadable, 0)
	h.on("plutil", func(args []string) (string, int, error) {
		// -lint <files...>：bad 和 apple 报损坏
		for _, a := range args[1:] {
			if a == bad || a == apple {
				return "bad plist", 1, nil
			}
		}
		return "OK", 0, nil
	})
	c := checkFixBrokenConfigs(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != bad {
		t.Fatalf("check = %+v", c)
	}
	if calls := h.calls("plutil"); len(calls) == 0 || calls[0].args[0] != "-lint" {
		t.Fatalf("plutil 调用 = %+v", calls)
	}
	_ = good
	o := runFixBrokenConfigs(context.Background(), h.env, c)
	if o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
	if _, err := os.Lstat(bad); !os.IsNotExist(err) {
		t.Fatal("损坏文件应删除")
	}
	for _, p := range []string{good, apple, unreadable} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s 不应删除", p)
		}
	}
}

func TestRemoveVerifiedGuards(t *testing.T) {
	h := newHarness(t)
	p := h.write("Library/Preferences/com.example.bad.plist", "bad")
	f, ok := statFile(p)
	if !ok {
		t.Fatal("statFile")
	}
	// 身份不一致：把文件换成新 inode
	os.Remove(p)
	h.write("Library/Preferences/com.example.bad.plist", "bad")
	if removed, _, failed, _ := removeVerified(context.Background(), h.env, []fileID{f}, nil); removed != 0 || failed != 1 {
		t.Fatalf("身份变化应失败：removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal("身份不一致不应删除")
	}
	// 家目录外的路径拒绝
	out := h.write("../outside.txt", "x")
	f2, _ := statFile(out)
	if removed, _, failed, _ := removeVerified(context.Background(), h.env, []fileID{f2}, nil); removed != 0 || failed != 1 {
		t.Fatalf("家目录外应失败：removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Lstat(out); err != nil {
		t.Fatal("家目录外文件不应删除")
	}
}
