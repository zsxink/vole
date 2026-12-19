// SPDX-License-Identifier: GPL-3.0-only

package cleanscreen

import (
	"testing"
	"time"
)

func TestHoldDetector(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	h := NewHoldDetector(1500*time.Millisecond, func() time.Time { return now })
	if h.Up() {
		t.Fatal("没按下时 Up 应为 false")
	}
	h.Down()
	now = now.Add(time.Second)
	if h.Up() {
		t.Fatal("按 1 秒不够")
	}
	h.Down()
	now = now.Add(1500 * time.Millisecond)
	if !h.Up() {
		t.Fatal("按满 1.5 秒应触发")
	}
	h.Down()
	h.Down() // 重复按下不重置
	now = now.Add(2 * time.Second)
	if !h.Up() {
		t.Fatal("重复 Down 不应重置计时")
	}
}

func TestTrustedDoesNotPanic(t *testing.T) {
	if ErrNotTrusted == nil {
		t.Fatal("ErrNotTrusted 不应为 nil")
	}
	_ = Trusted()
}
