// SPDX-License-Identifier: GPL-3.0-only

package fsops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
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
