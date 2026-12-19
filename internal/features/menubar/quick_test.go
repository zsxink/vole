// SPDX-License-Identifier: GPL-3.0-only

package menubar

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"vole/internal/i18n"
	"vole/internal/kit"
)

func TestQuickButtons(t *testing.T) {
	if i18n.Current() != i18n.ZH {
		t.Skip("断言用中文原文")
	}
	icon := kit.LineIcon(`<circle cx="12" cy="12" r="9"/>`)
	clicks := map[string]int{}
	quick := []Quick{
		{Key: "keep", Tip: "常亮", Icon: icon, On: true, OnClick: func() { clicks["keep"]++ }},
		{Key: "screen", Tip: "清洁屏幕", Icon: icon, OnClick: func() { clicks["screen"]++ }},
		{Key: "desktop", Tip: "隐藏桌面", Icon: icon, OnClick: func() { clicks["desktop"]++ }},
		{Key: "speed", Tip: "测速", Icon: icon, OnClick: func() { clicks["speed"]++ }},
	}
	p := New(Options{Host: &fakeHost{}, Quick: func() []Quick { return quick }})
	tt := ui.NewTester(func(c *ui.Context) { p.View(c) }, Width, p.Height())
	tt.Frame()
	for _, q := range quick {
		if !tt.HasText(q.Tip) {
			t.Fatalf("快捷按钮缺少 %q：%q", q.Tip, tt.Texts())
		}
		if err := tt.Click(q.Tip); err != nil {
			t.Fatalf("点 %s：%v", q.Tip, err)
		}
		tt.Frame()
	}
	for _, k := range []string{"keep", "screen", "desktop", "speed"} {
		if clicks[k] != 1 {
			t.Fatalf("快捷按钮 %s 应回调一次：%v", k, clicks)
		}
	}
	// 原有按钮仍在同一排
	for _, tip := range []string{"打开 Vole", "扫描清理", "设置", "退出 Vole"} {
		if !tt.HasText(tip) {
			t.Fatalf("原有按钮 %q 丢了：%q", tip, tt.Texts())
		}
	}
}

func TestQuickDisabled(t *testing.T) {
	if i18n.Current() != i18n.ZH {
		t.Skip("断言用中文原文")
	}
	icon := kit.LineIcon(`<circle cx="12" cy="12" r="9"/>`)
	calls := 0
	p := New(Options{Host: &fakeHost{}, Quick: func() []Quick {
		return []Quick{{Key: "x", Tip: "不可用", Icon: icon, Disabled: true, OnClick: func() { calls++ }}}
	}})
	tt := ui.NewTester(func(c *ui.Context) { p.View(c) }, Width, p.Height())
	tt.Frame()
	_ = tt.Click("不可用")
	tt.Frame()
	if calls != 0 {
		t.Fatalf("置灰按钮不应回调：%d", calls)
	}
}
