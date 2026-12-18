// SPDX-License-Identifier: GPL-3.0-only

package fsops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestMoveToTrashProtectedContainerNeedsFullDiskAccess(t *testing.T) {
	home := t.TempDir()
	containers := filepath.Join(home, "Library", "Containers")
	target := filepath.Join(containers, "com.test.app")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".Trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(containers, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(containers, 0o700) })

	finderCalls := 0
	finder := func(context.Context, string) error {
		finderCalls++
		return nil
	}
	err := moveToTrash(context.Background(), TrashEnv{Home: home, Now: time.Now, Finder: true}, target, finder)
	if !errors.Is(err, ErrFullDiskAccess) {
		t.Fatalf("受保护的容器没有权限时应提示完全磁盘访问：%v", err)
	}
	if finderCalls != 0 {
		t.Fatal("不应再用 Finder 兜底（会等 30 秒并弹 Finder 权限框）")
	}
}

func TestMoveToTrashOtherPermissionStillFallsBackToFinder(t *testing.T) {
	home := t.TempDir()
	parent := filepath.Join(home, "Library", "Caches")
	target := filepath.Join(parent, "cache-dir")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".Trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })

	want := errors.New("finder fallback")
	finderCalls := 0
	finder := func(context.Context, string) error {
		finderCalls++
		return want
	}
	err := moveToTrash(context.Background(), TrashEnv{Home: home, Now: time.Now, Finder: true}, target, finder)
	if !errors.Is(err, want) {
		t.Fatalf("普通权限错误应继续走 Finder 兜底：%v", err)
	}
	if finderCalls != 1 {
		t.Fatalf("Finder 兜底应调用一次，实际 %d 次", finderCalls)
	}
}

// flagInfo 只用来验证「按文件标志判断能不能删」，Flags 由用例直接给。
type flagInfo struct{ flags uint32 }

func (f flagInfo) Name() string       { return "x" }
func (f flagInfo) Size() int64        { return 0 }
func (f flagInfo) Mode() os.FileMode  { return os.ModeDir | 0o700 }
func (f flagInfo) ModTime() time.Time { return time.Time{} }
func (f flagInfo) IsDir() bool        { return true }
func (f flagInfo) Sys() any           { return &syscall.Stat_t{Flags: f.flags} }

func TestUndeletableInfoFlags(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags uint32
		want  bool
	}{
		{"普通目录", 0, false},
		{"WebKit 临时目录（sunlnk）", unix.SF_NOUNLINK, true},
		{"系统锁定（schg）", unix.SF_IMMUTABLE, true},
		{"用户锁定（uchg）", unix.UF_IMMUTABLE, true},
	} {
		if got := UndeletableInfo(flagInfo{flags: tc.flags}); got != tc.want {
			t.Errorf("%s: UndeletableInfo = %v，应为 %v", tc.name, got, tc.want)
		}
	}
}

// 带 uchg 的目录 rename 会 EPERM，但不能像普通权限错误那样交给 Finder：
// Finder 会弹「macOS 需要它」并卡住 30 秒，后面的项还会连续报 -15260。
func TestMoveToTrashUndeletableDoesNotUseFinder(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".Trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "locked")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/chflags", "uchg", target).CombinedOutput(); err != nil {
		t.Fatalf("设置 uchg：%v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("/usr/bin/chflags", "nouchg", target).Run() })

	finderCalls := 0
	finder := func(context.Context, string) error {
		finderCalls++
		return nil
	}
	err := moveToTrash(context.Background(), TrashEnv{Home: home, Now: time.Now, Finder: true}, target, finder)
	if !errors.Is(err, ErrUndeletable) {
		t.Fatalf("应返回 ErrUndeletable：%v", err)
	}
	if finderCalls != 0 {
		t.Fatal("标了不能删的项不应交给 Finder")
	}
	if _, statErr := os.Lstat(target); statErr != nil {
		t.Fatalf("移不走时不能动它：%v", statErr)
	}
}
