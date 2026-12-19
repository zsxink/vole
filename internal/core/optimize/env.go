// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"vole/internal/core/leftovers"
	"vole/internal/i18n"
)

// Env 是优化任务用到的全部外部环境。测试里每一项都指向临时目录或假实现，绝不碰本机真实目录。
type Env struct {
	Home            string   // 家目录
	LogDir          string   // 操作日志目录
	UID             int      // 当前用户 uid（管理员脚本与通知中心用）
	DailyLogPath    string   // periodic 的 daily 日志（判断定期维护是否过期）
	AppRoots        []string // 找已安装 app 的根目录（Spotlight / 登录项判断用）
	ApplicationsDir string   // 系统应用程序目录（系统 app 相关任务用）
	CommandDirs     []string // 命令行工具安装目录（第三方工具检查用）
	Now             func() time.Time
	LookPath        func(name string) (string, error)
	Run             func(ctx context.Context, name string, args ...string) (stdout []byte, exit int, err error)
	RunAdmin        func(ctx context.Context, script string) ([]byte, error)
	Sleep           func(ctx context.Context, d time.Duration)
}

// DefaultEnv 是本机的真实环境。
func DefaultEnv() (*Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Env{
		Home:            home,
		LogDir:          filepath.Join(home, "Library", "Logs", "Vole"),
		UID:             os.Getuid(),
		DailyLogPath:    "/var/log/daily.out",
		AppRoots:        []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications"},
		ApplicationsDir: "/Applications",
		CommandDirs:     []string{"/usr/local/bin", "/usr/local/sbin", "/opt/homebrew/bin", "/opt/homebrew/sbin"},
		Now:             time.Now,
		LookPath:        lookPath,
		Run:             runCmd,
		RunAdmin:        leftovers.RunAdminScript,
		Sleep:           sleepCtx,
	}, nil
}

// expand 把 ~/ 开头的路径换成家目录下的绝对路径。
func (e *Env) expand(p string) string {
	if p == "~" {
		return e.Home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(e.Home, rest)
	}
	return p
}

// pretty 把家目录写成 ~，用于显示和日志。
func (e *Env) pretty(p string) string {
	if p == e.Home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, e.Home+"/"); ok {
		return "~/" + rest
	}
	return p
}

// runTimeout 给命令套一个超时再执行。
func (e *Env) runTimeout(ctx context.Context, d time.Duration, name string, args ...string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return e.Run(ctx, name, args...)
}

// sleep 等 d，或 ctx 先取消时提前返回。
func (e *Env) sleep(ctx context.Context, d time.Duration) {
	if e.Sleep != nil {
		e.Sleep(ctx, d)
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// lookPath 在固定的系统目录里找可执行普通文件，避免受 PATH 影响。
func lookPath(name string) (string, error) {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin", "/usr/libexec"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fs.ErrNotExist
}

// runCmd 跑外部命令并合并 stdout/stderr；非 0 退出不算执行 error，由调用方看 exit。
func runCmd(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err == nil {
		return out, 0, nil
	}
	if ctx.Err() != nil {
		return out, -1, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out, ee.ExitCode(), nil
	}
	return out, -1, err
}

// sleepCtx 等 d，或 ctx 先取消时提前返回。
func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// humanSize 按 1000 进制格式化字节数，与 Finder 一致，如 "22.99 GB"。
func humanSize(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", max(n, 0))
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	v := float64(n) / 1000
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	switch {
	case v >= 100:
		return fmt.Sprintf("%.0f %s", v, units[i])
	case v >= 10:
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.2f %s", v, units[i])
}

// capDetail 截断明细列表，超过 max 条时追加「…等 N 项」。
func capDetail(list []string, max int) []string {
	if max < 0 {
		max = 0
	}
	if len(list) <= max {
		return list
	}
	out := make([]string, 0, max+1)
	out = append(out, list[:max]...)
	return append(out, i18n.Tf("…等 %d 项", len(list)))
}
