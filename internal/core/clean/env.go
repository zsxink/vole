// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"vole/internal/core/leftovers"
	"vole/internal/i18n"
)

// Env 是清理用到的全部外部环境。测试里每一项都指向临时目录或假实现，绝不碰本机真实目录。
type Env struct {
	Home         string   // 家目录的真实路径（已解析 symlink）；所有规则路径都必须在它下面
	DarwinCache  string   // getconf DARWIN_USER_CACHE_DIR（/var/folders/.../C）；空 = 不扫
	DarwinTemp   string   // getconf DARWIN_USER_TEMP_DIR（/var/folders/.../T）；空 = 不扫
	AppRoots     []string // 找已安装 .app 的根目录（卸载残留判断用）
	ProjectRoots []string // 找 git 仓库 / Worktree 的项目根目录（AI 工具清理用）
	LogDir       string   // 操作日志目录
	// LeftoverRoots/RunAdmin：清理系统级卸载残留时用；LeftoverRoots nil 时用真实系统路径
	LeftoverRoots *leftovers.Roots
	RunAdmin      func(ctx context.Context, script string) ([]byte, error)

	Now       func() time.Time
	LookPath  func(name string) (string, error)                                      // 查工具
	Run       func(ctx context.Context, name string, args ...string) ([]byte, error) // 跑外部命令（工具查询与清理）
	Processes func(ctx context.Context) (*ProcSnapshot, error)                       // 进程快照
	PidAlive  func(pid int) bool                                                     // 判断 PID 是否存活；nil = syscall.Kill(pid, 0)
	Finder    bool                                                                   // 允许用 Finder 兜底移到废纸篓

	ScanBudget time.Duration // 每个类别的扫描时间预算，0 = 3 分钟

	Getenv func(key string) string // 读环境变量（如 UV_LINK_MODE）；nil = 一律当没设
	EtcDir string                  // 系统配置目录（/etc）；空 = 不读
}

// DefaultEnv 是本机的真实环境。
func DefaultEnv() (*Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("解析家目录失败：%w"), err)
	}
	env := &Env{
		Home: home,
		// 和 apps.DefaultEnv 相同的扫描根目录；找已安装 app 的 bundle id 用
		AppRoots: []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications",
			"/System/Library/CoreServices", "/Library/Input Methods", filepath.Join(home, "Library", "Input Methods")},
		ProjectRoots: existingProjectRoots(home),
		LogDir:       filepath.Join(home, "Library", "Logs", "Vole"),
		Now:          time.Now,
		LookPath:     lookPathIn(toolDirs(home)),
		Run:          runCommand,
		Finder:       true,
		Getenv:       os.Getenv,
		EtcDir:       "/etc",
	}
	roots := leftovers.DefaultRoots()
	env.LeftoverRoots = &roots
	env.RunAdmin = leftovers.RunAdminScript
	env.Processes = func(ctx context.Context) (*ProcSnapshot, error) { return snapshotProcesses(ctx, env.Run) }
	for _, key := range []string{"DARWIN_USER_CACHE_DIR", "DARWIN_USER_TEMP_DIR"} {
		out, err := env.Run(context.Background(), "/usr/bin/getconf", key)
		if err != nil {
			continue
		}
		d, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
		if err != nil {
			continue
		}
		if key == "DARWIN_USER_CACHE_DIR" {
			env.DarwinCache = d
		} else {
			env.DarwinTemp = d
		}
	}
	return env, nil
}

// existingProjectRoots 按固定顺序返回家目录下存在的常见项目目录。
func existingProjectRoots(home string) []string {
	var out []string
	for _, name := range []string{"Project", "Projects", "Developer", "code", "src", "work"} {
		p := filepath.Join(home, name)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// expand 把 ~/ 开头的规则路径换成家目录下的绝对路径。
func (e *Env) expand(p string) string {
	if p == "~" {
		return e.Home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(e.Home, rest)
	}
	return p
}

// pretty 把家目录写成 ~，用于显示和 ID。
func (e *Env) pretty(p string) string {
	if p == e.Home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, e.Home+"/"); ok {
		return "~/" + rest
	}
	return p
}

// toolDirs 是查找工具的目录。GUI app 从 Finder 启动时 PATH 很短，所以补上常见的安装位置。
func toolDirs(home string) []string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin",
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".cargo", "bin"), filepath.Join(home, "go", "bin"))
}

func lookPathIn(dirs []string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, d := range dirs {
			if d == "" {
				continue
			}
			p := filepath.Join(d, name)
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
				return p, nil
			}
		}
		return "", exec.ErrNotFound
	}
}

// runCommand 跑外部命令：独立进程组，ctx 取消时连同子进程一起杀掉；失败时带上 stderr 的最后几行。
func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	msg := strings.TrimSpace(stderr.String())
	if len(msg) > 300 {
		msg = "…" + msg[len(msg)-300:]
	}
	if ctx.Err() != nil {
		err = ctx.Err() // 超时 / 取消也带上 stderr 的末尾（如 uv 的「Waiting to acquire lock」）
	}
	if err != nil {
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf(i18n.T("%w：%s"), err, msg)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}
