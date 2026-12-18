// SPDX-License-Identifier: GPL-3.0-only
// 移植自 tw93/Mole cmd/analyze/delete.go（commit 6d1af75，GPL-3.0）：
// moveToTrashViaFilesystem（:189）、trashDirectoryForPath（:219）、ensureOwnedTrashDirectory（:261）、moveToTrashViaFinder（:287）。
// 改动：去掉 bubbletea 包装和 /usr/bin/trash 那一路（macOS 15 才有）；家目录、是否允许 Finder 兜底改由 Env 传入，
// 便于在临时目录里测试；移动前先走 Vole 的 validatePath。

package fsops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"vole/internal/i18n"

	"golang.org/x/sys/unix"
)

// TrashEnv 是移到废纸篓需要的环境。
type TrashEnv struct {
	Home   string           // 家目录（判断用 ~/.Trash 还是卷上的 .Trashes）
	Now    func() time.Time // 重名时拼进新名字
	Finder bool             // 允许用 Finder 兜底
}

// ErrFullDiskAccess 是受 TCC 保护的用户数据容器没有权限移走。macOS 的「数据容器」只能靠完全磁盘访问搬动，
// 交给 Finder 兜底也只会被拒绝并弹权限框、等到超时，所以直接给可操作的提示。
var ErrFullDiskAccess = errors.New(i18n.T("这个目录受 macOS 保护，需要完全磁盘访问才能移走。到「系统设置 › 隐私与安全性 › 完全磁盘访问」里打开 Vole 后重试。"))

// ErrUndeletable 是路径被文件标志标成不能删除。内核直接 EPERM，交给 Finder 也只会弹「macOS 需要它」
// 再卡到超时，所以不兜底。
var ErrUndeletable = errors.New(i18n.T("被 macOS 标记为不能删除"))

// Undeletable 报告路径是否被文件标志标成不能删除：SF_NOUNLINK（sunlnk，WebKit 的临时目录就是这样）、
// SF_IMMUTABLE（schg）或 UF_IMMUTABLE（uchg，用户锁定的目录）。这些项 rename(2)/unlink(2) 一律 EPERM，
// 换谁都删不掉，macOS 会自己回收。
func Undeletable(p string) bool {
	info, err := os.Lstat(p)
	if err != nil {
		return false
	}
	return UndeletableInfo(info)
}

// UndeletableInfo 和 Undeletable 一样，但用调用方已经拿到的 Lstat 结果，少一次系统调用。
func UndeletableInfo(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return st.Flags&(unix.SF_NOUNLINK|unix.SF_IMMUTABLE|unix.UF_IMMUTABLE) != 0
}

// MoveToTrash 把路径移到废纸篓（用户内容用这个，删错了能找回）。调用方先校验路径；
// 同一磁盘上用 renameatx_np(RENAME_EXCL) 改名进废纸篓，绝不覆盖废纸篓里的同名项；不行再用 Finder 兜底。
func MoveToTrash(ctx context.Context, env TrashEnv, p string) error {
	return moveToTrash(ctx, env, p, MoveToTrashViaFinder)
}

func moveToTrash(ctx context.Context, env TrashEnv, p string, finder func(context.Context, string) error) error {
	err := moveToTrashViaFilesystem(env, p)
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrFullDiskAccess) || errors.Is(err, ErrUndeletable) || !env.Finder {
		return err
	}
	return finder(ctx, p)
}

func moveToTrashViaFilesystem(env TrashEnv, absPath string) error {
	trashDir, err := trashDirectoryForPath(env, absPath)
	if err != nil {
		return err
	}
	base := filepath.Base(absPath)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return errors.New(i18n.T("废纸篓里的名字不合法"))
	}
	stamp := env.Now().UnixNano()
	for attempt := range 100 {
		name := base
		if attempt > 0 {
			name = fmt.Sprintf("%s.%d.%d.%d", base, stamp, os.Getpid(), attempt)
		}
		err = unix.RenameatxNp(unix.AT_FDCWD, absPath, unix.AT_FDCWD, filepath.Join(trashDir, name), unix.RENAME_EXCL)
		if err == nil {
			return nil
		}
		if err != syscall.EEXIST {
			if Undeletable(absPath) {
				return ErrUndeletable
			}
			if protectedDataPath(env.Home, absPath) && (errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)) {
				return ErrFullDiskAccess
			}
			return fmt.Errorf(i18n.T("移到废纸篓失败：%w"), err)
		}
	}
	return errors.New(i18n.T("废纸篓里找不到不重名的名字"))
}

// protectedDataPath 报告路径是不是用户的数据容器（~/Library/Containers、~/Library/Group Containers）。
// 这些目录里的 app 数据受 TCC 保护，没有完全磁盘访问时连 Finder 也移不走。
func protectedDataPath(home, p string) bool {
	if home == "" {
		return false
	}
	home, p = filepath.Clean(home), filepath.Clean(p)
	for _, rel := range []string{"Library/Containers", "Library/Group Containers"} {
		if strings.HasPrefix(p, filepath.Join(home, rel)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// trashDirectoryForPath：和家目录同一个卷就用 ~/.Trash，否则用卷上的 .Trashes/<uid>。
func trashDirectoryForPath(env TrashEnv, absPath string) (string, error) {
	var pathFS, homeFS unix.Statfs_t
	if err := unix.Statfs(absPath, &pathFS); err != nil {
		return "", fmt.Errorf(i18n.T("读不到所在磁盘：%w"), err)
	}
	if err := unix.Statfs(env.Home, &homeFS); err != nil {
		return "", fmt.Errorf(i18n.T("读不到家目录所在磁盘：%w"), err)
	}
	if pathFS.Fsid == homeFS.Fsid {
		dir := filepath.Join(env.Home, ".Trash")
		return dir, ensureOwnedTrashDirectory(dir, true)
	}
	mount := strings.TrimRight(string(pathFS.Mntonname[:]), "\x00")
	if mount == "" {
		return "", errors.New(i18n.T("所在磁盘没有挂载点"))
	}
	root := filepath.Join(mount, ".Trashes")
	info, err := os.Lstat(root)
	if err != nil {
		return "", fmt.Errorf(i18n.T("这个磁盘的废纸篓不可用：%w"), err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New(i18n.T("这个磁盘的废纸篓不是普通目录"))
	}
	dir := filepath.Join(root, fmt.Sprint(os.Getuid()))
	return dir, ensureOwnedTrashDirectory(dir, true)
}

func ensureOwnedTrashDirectory(p string, create bool) error {
	info, err := os.Lstat(p)
	if os.IsNotExist(err) && create {
		if err := os.Mkdir(p, 0o700); err != nil {
			return fmt.Errorf(i18n.T("创建废纸篓目录失败：%w"), err)
		}
		info, err = os.Lstat(p)
	}
	if err != nil {
		return fmt.Errorf(i18n.T("读不到废纸篓目录：%w"), err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New(i18n.T("废纸篓不是普通目录"))
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) {
		return errors.New(i18n.T("废纸篓不属于当前用户"))
	}
	if info.Mode().Perm()&0o022 != 0 {
		return errors.New(i18n.T("废纸篓可被其他用户写入"))
	}
	return nil
}

// ErrFinderTimeout 是等 Finder 超时。调用方用 errors.Is 判断，不比较错误文字（文字会被翻译）。
var ErrFinderTimeout = errors.New(i18n.T("移到废纸篓超时"))

// MoveToTrashViaFinder 是少见磁盘布局下的最后兜底（最多等 30 秒）。
func MoveToTrashViaFinder(ctx context.Context, absPath string) error {
	return MoveToTrashViaFinderWithin(ctx, absPath, 30*time.Second)
}

// MoveToTrashViaFinderWithin 让 Finder 把路径移到废纸篓；root 拥有的文件 Finder 会弹系统的管理员密码框，所以等待时间由调用方定。
func MoveToTrashViaFinderWithin(ctx context.Context, absPath string, wait time.Duration) error {
	escaped := strings.ReplaceAll(absPath, "\\", "\\\\")
	escaped = strings.ReplaceAll(escaped, "\"", "\\\"")
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e",
		fmt.Sprintf(`tell application "Finder" to delete POSIX file "%s"`, escaped)).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ErrFinderTimeout
		}
		return fmt.Errorf(i18n.T("移到废纸篓失败：%s"), strings.TrimSpace(string(out)))
	}
	return nil
}
