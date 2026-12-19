// SPDX-License-Identifier: GPL-3.0-only

// Package desktopicons 开关 macOS 桌面上的文件和小组件（com.apple.WindowManager 偏好 + 重启 WindowManager）。
package desktopicons

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Runner 执行外部命令；测试里替换。
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

const (
	defaultsBin = "/usr/bin/defaults"
	killallBin  = "/usr/bin/killall"
	domain      = "com.apple.WindowManager"
)

var keys = []string{"StandardHideDesktopIcons", "StandardHideWidgets", "StageManagerHideWidgets"}

// Controller 读写桌面图标隐藏状态。
type Controller struct{ run Runner }

// New 创建 Controller；run 为 nil 时用 exec.CommandContext。
func New(run Runner) *Controller {
	if run == nil {
		run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
	}
	return &Controller{run: run}
}

// Hidden 报告桌面图标/小组件当前是否隐藏；键不存在（defaults 非 0 退出）视为未隐藏。
func (c *Controller) Hidden(ctx context.Context) (bool, error) {
	out, err := c.run(ctx, defaultsBin, "read", domain, "StandardHideDesktopIcons")
	if err != nil {
		return false, nil
	}
	switch strings.TrimSpace(string(out)) {
	case "1", "true", "TRUE", "YES":
		return true, nil
	}
	return false, nil
}

// SetHidden 写三个 WindowManager 键并重启 WindowManager；写失败返回错误，killall 失败忽略。
func (c *Controller) SetHidden(ctx context.Context, hidden bool) error {
	v := "false"
	if hidden {
		v = "true"
	}
	for _, k := range keys {
		if _, err := c.run(ctx, defaultsBin, "write", domain, k, "-bool", v); err != nil {
			return fmt.Errorf("defaults write %s: %w", k, err)
		}
	}
	_, _ = c.run(ctx, killallBin, "WindowManager")
	return nil
}
