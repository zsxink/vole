// Package sysenv 探测运行环境，主要用来解释扫描结果里的 partial / unavailable。
package sysenv

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"vole/internal/i18n"
)

// Access 是某项系统授权的状态。
type Access int

const (
	AccessUnknown Access = iota
	AccessGranted
	AccessDenied
)

func (a Access) String() string {
	switch a {
	case AccessGranted:
		return i18n.T("已授权")
	case AccessDenied:
		return i18n.T("未授权")
	}
	return i18n.T("未知")
}

// Info 是一次环境探测的结果。
type Info struct {
	OSVersion      string
	Arch           string
	Home           string
	FullDiskAccess Access
}

// Probe 探测当前进程的环境。不会弹任何系统授权框。
func Probe() Info {
	home, _ := os.UserHomeDir()
	ver, _ := syscall.Sysctl("kern.osproductversion")
	return Info{
		OSVersion:      ver,
		Arch:           runtime.GOARCH,
		Home:           home,
		FullDiskAccess: fullDiskAccess(home),
	}
}

// fullDiskAccess 用受 TCC 保护的路径判断是否拿到完全磁盘访问：
// 能打开 = 已授权；权限被拒 = 未授权；都不存在 = 未知。
// 用户级 TCC.db 在新版 macOS 上可能不存在（实测 macOS 27 就没有），
// 所以还要探测一定存在的系统级 TCC.db，再留几个用户目录兜底。
func fullDiskAccess(home string) Access {
	return probeAccess(fdaProbes(home))
}

func fdaProbes(home string) []string {
	var paths []string
	if home != "" {
		paths = append(paths,
			filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db"),
			filepath.Join(home, "Library", "Safari"),
			filepath.Join(home, "Library", "Mail"),
			filepath.Join(home, "Library", "Messages"),
		)
	}
	return append(paths, "/Library/Application Support/com.apple.TCC/TCC.db")
}

func probeAccess(paths []string) Access {
	for _, p := range paths {
		f, err := os.Open(p)
		if err == nil {
			f.Close()
			return AccessGranted
		}
		if errors.Is(err, fs.ErrPermission) {
			return AccessDenied
		}
	}
	return AccessUnknown
}
