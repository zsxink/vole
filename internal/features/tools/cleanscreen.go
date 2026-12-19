// SPDX-License-Identifier: GPL-3.0-only

package tools

import (
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"vole/internal/core/cleanscreen"
	"vole/internal/i18n"
	"vole/internal/kit"
)

// cleanScreen 是 CleanScreen 的真实实现：每块屏幕一个全屏黑窗口，可选拦截键盘/功能键。
type cleanScreen struct {
	mu       sync.Mutex
	active   bool
	wins     []*mygo.Window
	stopKeys func()
	timer    *time.Timer
	restore  func()
}

func newCleanScreen() *cleanScreen { return &cleanScreen{} }

func (cs *cleanScreen) Trusted() bool { return cleanscreen.Trusted() }

func (cs *cleanScreen) OpenAccessibilitySettings() { cleanscreen.OpenAccessibilitySettings() }

func (cs *cleanScreen) Active() bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.active
}

func (cs *cleanScreen) Enter(autoExit time.Duration, blockKeys bool, onExit func()) (bool, error) {
	cs.Exit()

	var once sync.Once
	exit := func() {
		once.Do(func() {
			if onExit != nil {
				onExit()
			}
		})
	}

	blocked := false
	var stopKeys func()
	var err error
	if blockKeys {
		stopKeys, err = cleanscreen.BlockKeyboard(1500*time.Millisecond, exit)
		blocked = err == nil
	}
	// 没拦到键盘时提示改成「点击退出」，别骗用户键盘已锁住
	effectiveBlock := blockKeys && blocked

	displays := mygo.Screen.Displays()
	if len(displays) == 0 {
		displays = []mygo.Display{{Bounds: mygo.Rectangle{Width: 1200, Height: 800}}}
	}
	wins := make([]*mygo.Window, 0, len(displays))
	for _, d := range displays {
		pos := &mygo.Point{X: d.Bounds.X, Y: d.Bounds.Y}
		w, h := d.Bounds.Width, d.Bounds.Height
		if w <= 0 || h <= 0 {
			w, h = 1200, 800
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:             i18n.T("清洁屏幕"),
			Width:             w,
			Height:            h,
			Position:          pos,
			Hidden:            true,
			Frameless:         true,
			AlwaysOnTop:       true,
			BackgroundColor:   "#000000",
			DisableResize:     true,
			DisableMove:       true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableClose:      true,
			DisableFullScreen: true,
			DisableShadow:     true,
			Content: ui.View(func(c *ui.Context) {
				cleanOverlayView(c, autoExit, effectiveBlock, exit)
			}),
		})
		win.Show()
		cleanscreen.RaiseWindow(win.NativeHandle())
		wins = append(wins, win)
	}

	restore := cleanscreen.HideSystemUI()

	var timer *time.Timer
	if autoExit > 0 {
		timer = time.AfterFunc(autoExit, exit)
	}

	cs.mu.Lock()
	cs.active = true
	cs.wins = wins
	cs.stopKeys = stopKeys
	cs.timer = timer
	cs.restore = restore
	cs.mu.Unlock()
	return blocked, err
}

func (cs *cleanScreen) Exit() {
	cs.mu.Lock()
	if !cs.active && len(cs.wins) == 0 {
		cs.mu.Unlock()
		return
	}
	cs.active = false
	wins := cs.wins
	stopKeys := cs.stopKeys
	timer := cs.timer
	restore := cs.restore
	cs.wins, cs.stopKeys, cs.timer, cs.restore = nil, nil, nil, nil
	cs.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if stopKeys != nil {
		stopKeys()
	}
	if restore != nil {
		restore()
	}
	for _, w := range wins {
		w.Destroy()
	}
}

func cleanOverlayView(c *ui.Context, autoExit time.Duration, blockKeys bool, exit func()) {
	parts := make([]string, 0, 3)
	if blockKeys {
		parts = append(parts, i18n.T("屏幕键盘已锁住"))
	}
	if autoExit > 0 {
		parts = append(parts, i18n.Tf("%d 分钟后自动退出", int(autoExit/time.Minute)))
	}
	if blockKeys {
		parts = append(parts, i18n.T("按住 Esc 退出"))
	} else {
		parts = append(parts, i18n.T("点击退出"))
	}
	hint := strings.Join(parts, " · ")

	ui.Column(c).Fill().Background(ui.Hex("#000000")).AlignItems(ui.Center).Padding(32).Gap(18).Children(func() {
		ui.Spacer(c)
		ui.Text(c, hint).FontSize(kit.TextBody).TextColor(ui.RGBA(255, 255, 255, 0.55)).SingleLine()
		b := ui.ButtonBase(c.Key("clean-exit")).Label(i18n.T("退出")).Height(40).Padding(0, 28).Radius(20).Background(ui.Hex("#ffffff")).OnClick(exit)
		b.Children(func() {
			ui.Text(c, i18n.T("退出")).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).TextColor(ui.Hex("#111111")).SingleLine()
		})
	})
}
