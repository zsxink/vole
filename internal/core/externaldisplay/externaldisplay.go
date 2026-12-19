// SPDX-License-Identifier: GPL-3.0-only

// Package externaldisplay 通过 SkyLight 私有 API 关闭/恢复外接显示器，并把关闭记录写到状态文件，
// 强退或崩溃后下次启动可恢复。
package externaldisplay

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Display 是一个显示器。
type Display struct {
	ID       uint32
	Internal bool
}

// Options 配置 Controller；测试里替换。
type Options struct {
	Configure func(id uint32, enabled bool) error
	List      func() []Display
	StatePath string
}

var (
	// ErrNoExternal 表示没有连接外接显示器。
	ErrNoExternal = errors.New("no external display")
	// ErrUnsupported 表示当前系统不支持调用私有显示接口。
	ErrUnsupported = errors.New("display control unsupported")
)

// Controller 管理外接显示器的开关状态。
type Controller struct {
	o Options

	mu       sync.Mutex
	disabled map[uint32]bool
}

type stateFile struct {
	IDs []uint32 `json:"ids"`
}

// New 创建 Controller。
func New(o Options) *Controller {
	if o.Configure == nil {
		o.Configure = DefaultConfigure
	}
	if o.List == nil {
		o.List = func() []Display { return nil }
	}
	return &Controller{o: o, disabled: map[uint32]bool{}}
}

// External 返回当前外接显示器的 ID（保持 List 顺序）。
func (c *Controller) External() []uint32 {
	var out []uint32
	for _, d := range c.o.List() {
		if !d.Internal {
			out = append(out, d.ID)
		}
	}
	return out
}

// Off 报告是否有被 Vole 关闭的外接显示器（内存记录或状态文件）。
func (c *Controller) Off() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.disabled) > 0 {
		return true
	}
	return len(c.readState()) > 0
}

// Disable 关闭全部外接显示器并写状态文件；中途失败会回滚已关的。
func (c *Controller) Disable() error {
	ids := c.External()
	if len(ids) == 0 {
		return ErrNoExternal
	}
	var done []uint32
	for _, id := range ids {
		if err := c.o.Configure(id, false); err != nil {
			for _, d := range done {
				_ = c.o.Configure(d, true)
			}
			return fmt.Errorf("disable display %d: %w", id, err)
		}
		done = append(done, id)
	}
	if err := c.writeState(done); err != nil {
		for _, d := range done {
			_ = c.o.Configure(d, true)
		}
		return err
	}
	c.mu.Lock()
	c.disabled = map[uint32]bool{}
	for _, id := range done {
		c.disabled[id] = true
	}
	c.mu.Unlock()
	return nil
}

// Enable 恢复被关闭的外接显示器（内存记录 ∪ 状态文件），成功后清空记录。
func (c *Controller) Enable() error {
	c.mu.Lock()
	ids := c.allLocked()
	c.mu.Unlock()
	return c.enableIDs(ids)
}

// Restore 在启动/退出时调用：状态文件里有记录就恢复它们并删除文件。
func (c *Controller) Restore() error {
	ids := c.readState()
	if len(ids) == 0 {
		return nil
	}
	return c.enableIDs(ids)
}

func (c *Controller) allLocked() []uint32 {
	seen := map[uint32]bool{}
	var ids []uint32
	for id := range c.disabled {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range c.readState() {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func (c *Controller) enableIDs(ids []uint32) error {
	if len(ids) == 0 {
		return nil
	}
	present := map[uint32]bool{}
	for _, d := range c.o.List() {
		present[d.ID] = true
	}
	var failed []uint32
	for _, id := range ids {
		// 即使当前列表里看不到也先尝试恢复：显示器被关掉后可能不再出现在枚举里。
		if err := c.o.Configure(id, true); err != nil {
			if len(present) > 0 && !present[id] {
				continue // 确实已经不在了，视为已恢复
			}
			failed = append(failed, id)
		}
	}
	c.mu.Lock()
	c.disabled = map[uint32]bool{}
	for _, id := range failed {
		c.disabled[id] = true
	}
	c.mu.Unlock()
	if len(failed) > 0 {
		_ = c.writeState(failed)
		return fmt.Errorf("enable display %d failed", failed[0])
	}
	c.removeState()
	return nil
}

func (c *Controller) readState() []uint32 {
	if c.o.StatePath == "" {
		return nil
	}
	b, err := os.ReadFile(c.o.StatePath)
	if err != nil {
		return nil
	}
	var st stateFile
	if err := json.Unmarshal(b, &st); err != nil {
		return nil
	}
	return st.IDs
}

func (c *Controller) writeState(ids []uint32) error {
	if c.o.StatePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.o.StatePath), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(stateFile{IDs: ids})
	if err != nil {
		return err
	}
	return os.WriteFile(c.o.StatePath, b, 0o600)
}

func (c *Controller) removeState() {
	if c.o.StatePath != "" {
		_ = os.Remove(c.o.StatePath)
	}
}
