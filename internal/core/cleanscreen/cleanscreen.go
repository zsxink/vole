// SPDX-License-Identifier: GPL-3.0-only

// Package cleanscreen 提供清洁屏幕需要的原生能力：辅助功能信任检查、拦截键盘/功能键、隐藏系统 UI、抬高窗口层级。
package cleanscreen

import (
	"errors"
	"time"
)

// ErrNotTrusted 表示没有辅助功能权限，无法创建事件 tap。
var ErrNotTrusted = errors.New("accessibility not trusted")

// HoldDetector 判断一次按键是否按够了时长。
type HoldDetector struct {
	hold time.Duration
	now  func() time.Time
	at   time.Time
	down bool
}

// NewHoldDetector 创建 HoldDetector。
func NewHoldDetector(hold time.Duration, now func() time.Time) *HoldDetector {
	if now == nil {
		now = time.Now
	}
	return &HoldDetector{hold: hold, now: now}
}

// Down 记录按下时刻；重复按下不重置。
func (h *HoldDetector) Down() {
	if h.down {
		return
	}
	h.down = true
	h.at = h.now()
}

// Up 返回这次按下是否已经达到时长，并复位。
func (h *HoldDetector) Up() bool {
	if !h.down {
		return false
	}
	h.down = false
	return h.now().Sub(h.at) >= h.hold
}
