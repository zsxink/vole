// SPDX-License-Identifier: GPL-3.0-only

// Package keepawake 管理「保持常亮」：用系统的进程活动阻止空闲睡眠，支持定时自动停止。
package keepawake

import (
	"sync"
	"time"
)

// Mode 是保持常亮的模式。
type Mode string

const (
	// ModeDisplay 仅保持屏幕：屏幕保持点亮，任务继续运行。
	ModeDisplay Mode = "display"
	// ModeTask 仅保持任务：屏幕可以睡眠，任务继续运行。
	ModeTask Mode = "task"
)

// State 是当前状态。Until 零值表示持续到手动关闭。
type State struct {
	Active bool
	Mode   Mode
	Until  time.Time
}

// Options 配置 Controller；测试里替换时钟和定时器。
type Options struct {
	Keep      func(display bool, reason string) (release func())
	Now       func() time.Time
	AfterFunc func(time.Duration, func()) (stop func())
	OnChange  func()
}

// Controller 是保持常亮的控制器。只在主线程调用（Keep 内部会切主线程）。
type Controller struct {
	o Options

	mu      sync.Mutex
	active  bool
	mode    Mode
	until   time.Time
	release func()
	stop    func()
	gen     int
}

// New 创建 Controller。
func New(o Options) *Controller {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.AfterFunc == nil {
		o.AfterFunc = func(d time.Duration, fn func()) func() {
			t := time.AfterFunc(d, fn)
			return func() { t.Stop() }
		}
	}
	if o.Keep == nil {
		o.Keep = func(bool, string) func() { return func() {} }
	}
	return &Controller{o: o}
}

// Start 开始保持常亮：d <= 0 表示持续到手动关闭；重复调用会先释放旧的再重新计时。
func (c *Controller) Start(mode Mode, d time.Duration) {
	if mode != ModeTask {
		mode = ModeDisplay
	}
	c.mu.Lock()
	c.stopLocked()
	c.gen++
	gen := c.gen
	c.release = c.o.Keep(mode != ModeTask, "Vole keep screen on")
	c.active, c.mode, c.until = true, mode, time.Time{}
	if d > 0 {
		c.until = c.o.Now().Add(d)
		c.stop = c.o.AfterFunc(d, func() {
			c.mu.Lock()
			if !c.active || c.gen != gen {
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
			c.Stop()
		})
	}
	c.mu.Unlock()
	c.changed()
}

// Stop 停止保持常亮；未激活时无操作。
func (c *Controller) Stop() {
	c.mu.Lock()
	if !c.active {
		c.mu.Unlock()
		return
	}
	c.stopLocked()
	c.gen++
	c.active, c.until = false, time.Time{}
	c.mu.Unlock()
	c.changed()
}

func (c *Controller) stopLocked() {
	if c.stop != nil {
		c.stop()
		c.stop = nil
	}
	if c.release != nil {
		r := c.release
		c.release = nil
		r()
	}
}

// State 返回当前状态。
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{Active: c.active, Mode: c.mode, Until: c.until}
}

// Remaining 返回剩余时间；未激活或持续模式返回 0。
func (c *Controller) Remaining() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.until.IsZero() {
		return 0
	}
	d := c.until.Sub(c.o.Now())
	if d < 0 {
		return 0
	}
	return d
}

func (c *Controller) changed() {
	if c.o.OnChange != nil {
		c.o.OnChange()
	}
}
