// SPDX-License-Identifier: GPL-3.0-only

// Package tools 是顶栏 Logo 菜单、菜单栏快捷按钮和它们打开的工具面板：
// 保持常亮、清洁屏幕、关闭外屏、风扇降温、隐藏桌面、网络与测速、AI 工具清理、运行诊断、设置、关于。
// 状态只在主线程读写；后台结果经 RunOnMain 回到主线程再 Redraw。
package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"vole/internal/core/desktopicons"
	"vole/internal/core/doctor"
	"vole/internal/core/externaldisplay"
	"vole/internal/core/fan"
	"vole/internal/core/keepawake"
	"vole/internal/core/speedtest"
	corestatus "vole/internal/core/status"
	"vole/internal/i18n"
	"vole/internal/kit"
	"vole/internal/shell"
)

// Fan 是风扇控制后端（*fan.Manager 实现）。
type Fan interface {
	Status(ctx context.Context) fan.HelperStatus
	SetMode(ctx context.Context, mode fan.Mode) error
	NeedsInstall() bool
}

// CleanScreen 是清洁屏幕的后端；默认真实实现（cleanscreen.go），测试注入假实现。
type CleanScreen interface {
	Trusted() bool
	OpenAccessibilitySettings()
	Enter(autoExit time.Duration, blockKeys bool, onExit func()) (blocked bool, err error)
	Exit()
	Active() bool
}

// Options 是工具菜单的依赖。
type Options struct {
	Version         string
	Controller      shell.Controller
	KeepAwake       *keepawake.Controller
	DesktopIcons    *desktopicons.Controller
	ExternalDisplay *externaldisplay.Controller
	SpeedTest       *speedtest.SpeedTest
	Fan             Fan
	FanMode         func() fan.Mode
	Snapshot        func(ctx context.Context) (corestatus.Snapshot, error)
	DoctorInput     func(ctx context.Context) doctor.Input
	// Ports 读网卡对应的硬件端口名（如 en0 → "Wi-Fi"）；nil 时按网卡名猜。
	Ports       func() map[string]string
	OpenAI      func()
	OpenLog     func()
	OpenFDA     func()
	Notify      func(id, title, body string)
	CleanScreen CleanScreen
	// RunOnMain 把后台结果排到主线程；nil 时用 mygo.RunOnMain，测试里同步执行或排队。
	RunOnMain func(func())
	// Copy 复制文本；nil 时写系统剪贴板。
	Copy func(string)
	// About 显示关于面板；nil 时用 mygo 的系统关于面板。
	About func()
}

type speedState int

const (
	speedIdle speedState = iota
	speedRunning
	speedDone
	speedFailed
)

// Tools 是 Logo 菜单和工具面板的状态。
type Tools struct {
	o     Options
	theme kit.Theme

	open    bool
	submenu string // "" | "keep" | "clean"

	keepMode     keepawake.Mode
	keepDuration time.Duration // 上次选的时长；0 = 直到手动关闭

	desktopHidden bool
	desktopBusy   bool

	extAvailable bool
	extOff       bool
	extBusy      bool

	fanMode fan.Mode
	fanBusy bool

	// 清洁屏幕
	cleanAsk     bool
	cleanPending time.Duration

	// 网络与测速面板
	netOpen     bool
	netLoading  bool
	netSnap     *corestatus.Snapshot
	netErr      error
	netCancel   context.CancelFunc
	netGen      int
	ports       map[string]string // 网卡名 → 硬件端口名，进网络面板时读一次
	speedState  speedState
	speedRes    speedtest.Result
	speedErr    error
	speedCancel context.CancelFunc
	speedGen    int

	// 系统诊断面板
	docOpen    bool
	docLoading bool
	docReport  *doctor.Report
	docErr     error
	docCopied  bool
	docCancel  context.CancelFunc
	docGen     int

	keepRow  ui.Element
	cleanRow ui.Element
}

// New 创建 Tools。
func New(o Options) *Tools {
	if o.RunOnMain == nil {
		o.RunOnMain = mygo.RunOnMain
	}
	if o.CleanScreen == nil {
		o.CleanScreen = newCleanScreen()
	}
	if o.Notify == nil {
		o.Notify = showNotification
	}
	t := &Tools{o: o, theme: kit.Graphite(), keepMode: keepawake.ModeDisplay, fanMode: fan.ModeAuto}
	if o.FanMode != nil {
		if m := o.FanMode(); m.Valid() {
			t.fanMode = m
		}
	}
	return t
}

func (t *Tools) main(fn func()) { t.o.RunOnMain(fn) }

// refresh 请求重画主窗口和菜单栏面板。
func (t *Tools) Refresh() {
	if t.o.Controller != nil {
		t.o.Controller.Redraw()
	}
}

// Toggle 点 Logo：开/关下拉菜单。
func (t *Tools) Toggle() {
	if t.open {
		t.open, t.submenu = false, ""
		return
	}
	t.open, t.submenu = true, ""
	t.refreshMenu()
}

// Close 关菜单和弹层；清洁屏幕激活时退出。
func (t *Tools) Close() {
	t.open, t.submenu = false, ""
	t.cleanAsk = false
	if t.netOpen {
		t.closeNetwork()
	} else {
		t.cleanupNetwork()
	}
	if t.docOpen {
		t.closeDoctor()
	} else {
		t.cleanupDoctor()
	}
	if t.o.CleanScreen != nil && t.o.CleanScreen.Active() {
		t.o.CleanScreen.Exit()
	}
}

// OnQuit 退出前恢复系统状态：退出清洁屏幕、停止常亮、恢复外屏。
func (t *Tools) OnQuit() {
	t.Close()
	if t.o.KeepAwake != nil {
		t.o.KeepAwake.Stop()
	}
	if t.o.ExternalDisplay != nil {
		_ = t.o.ExternalDisplay.Restore()
	}
}

func (t *Tools) closeMenu() { t.open, t.submenu = false, "" }

// refreshMenu 打开菜单时异步刷新桌面图标、风扇模式和外屏状态。
func (t *Tools) refreshMenu() {
	if t.o.DesktopIcons != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			hidden, _ := t.o.DesktopIcons.Hidden(ctx)
			t.main(func() {
				t.desktopHidden = hidden
				t.Refresh()
			})
		}()
	}
	t.refreshExternal()
	if t.o.Fan != nil {
		f := t.o.Fan
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
			defer cancel()
			st := f.Status(ctx)
			if st.Err == nil && st.Mode.Valid() {
				t.main(func() {
					t.fanMode = st.Mode
					t.Refresh()
				})
			}
		}()
	}
}

func (t *Tools) refreshExternal() {
	if t.o.ExternalDisplay == nil {
		return
	}
	t.extOff = t.o.ExternalDisplay.Off()
	t.extAvailable = len(t.o.ExternalDisplay.External()) > 0 || t.extOff
}

// RefreshDesktop 异步刷新桌面图标隐藏状态（菜单栏快捷按钮显示用）。
func (t *Tools) RefreshDesktop() {
	if t.o.DesktopIcons == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		hidden, _ := t.o.DesktopIcons.Hidden(ctx)
		t.main(func() {
			t.desktopHidden = hidden
			t.Refresh()
		})
	}()
}

// KeepAwakeOn 报告保持常亮是否激活。
func (t *Tools) KeepAwakeOn() bool {
	return t.o.KeepAwake != nil && t.o.KeepAwake.State().Active
}

// DesktopHidden 报告桌面图标当前是否隐藏（缓存值）。
func (t *Tools) DesktopHidden() bool { return t.desktopHidden }

// CleanScreenActive 报告清洁屏幕是否激活。
func (t *Tools) CleanScreenActive() bool {
	return t.o.CleanScreen != nil && t.o.CleanScreen.Active()
}

// ToggleKeepAwake 菜单栏快捷按钮：开/关保持常亮（用上次选的模式与时长；默认持续到手动关闭）。
func (t *Tools) ToggleKeepAwake() {
	if t.o.KeepAwake == nil {
		return
	}
	if t.o.KeepAwake.State().Active {
		t.o.KeepAwake.Stop()
	} else {
		t.o.KeepAwake.Start(t.keepMode, t.keepDuration)
	}
	t.Refresh()
}

// ToggleDesktop 菜单栏快捷按钮：切换隐藏/显示桌面图标与小组件。
func (t *Tools) ToggleDesktop() { t.toggleDesktop() }

// StartCleanScreen 菜单栏快捷按钮：进入清洁屏幕（未授权辅助功能时打开主窗口显示说明）。
func (t *Tools) StartCleanScreen(autoExit time.Duration) { t.startClean(autoExit) }

// OpenNetwork 打开网络与测速面板（菜单栏快捷按钮先 ShowMain 再调用）。
func (t *Tools) OpenNetwork() {
	t.closeMenu()
	t.netOpen = true
	t.netSnap, t.netErr, t.netLoading = nil, nil, true
	t.speedState, t.speedRes, t.speedErr = speedIdle, speedtest.Result{}, nil
	t.loadPorts()
	t.loadSnapshot()
}

func (t *Tools) loadPorts() {
	if t.o.Ports == nil {
		return
	}
	go func() {
		m := t.o.Ports()
		t.main(func() {
			if !t.netOpen {
				return
			}
			t.ports = m
			t.Refresh()
		})
	}()
}

// OpenDoctor 打开系统诊断面板。
func (t *Tools) OpenDoctor() {
	t.closeMenu()
	t.docOpen = true
	t.docReport, t.docErr, t.docCopied = nil, nil, false
	t.loadDoctor()
}

// ── 保持常亮 ──

func (t *Tools) startKeep(d time.Duration) {
	if t.o.KeepAwake == nil {
		return
	}
	t.keepDuration = d
	t.o.KeepAwake.Start(t.keepMode, d)
	t.closeMenu()
	t.Refresh()
}

func (t *Tools) stopKeep() {
	if t.o.KeepAwake != nil {
		t.o.KeepAwake.Stop()
	}
	t.closeMenu()
	t.Refresh()
}

func (t *Tools) keepRemaining(st keepawake.State) string {
	if st.Until.IsZero() {
		return i18n.T("持续中")
	}
	if t.o.KeepAwake == nil {
		return ""
	}
	rem := t.o.KeepAwake.Remaining()
	if rem <= 0 {
		return i18n.T("持续中")
	}
	mins := int(math.Ceil(rem.Minutes()))
	if mins >= 60 {
		h, m := mins/60, mins%60
		if m == 0 {
			return i18n.Tf("%d 小时", h)
		}
		return i18n.Tf("%d 小时 %d 分钟", h, m)
	}
	return i18n.Tf("%d 分钟", mins)
}

// ── 隐藏桌面 ──

func (t *Tools) toggleDesktop() {
	if t.o.DesktopIcons == nil || t.desktopBusy {
		return
	}
	t.desktopBusy = true
	t.Refresh()
	dc := t.o.DesktopIcons
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		hidden, _ := dc.Hidden(ctx)
		target := !hidden
		err := dc.SetHidden(ctx, target)
		t.main(func() {
			t.desktopBusy = false
			switch {
			case err != nil:
				t.notify("vole-tools-desktop", i18n.T("无法切换桌面显示"), i18n.T("没能切换桌面显示，可以到系统设置的桌面与程序坞里切换"))
			case target:
				t.desktopHidden = true
				t.notify("vole-tools-desktop", i18n.T("桌面图标"), i18n.T("桌面已隐藏，文件都还在"))
			default:
				t.desktopHidden = false
				t.notify("vole-tools-desktop", i18n.T("桌面图标"), i18n.T("桌面已重新显示"))
			}
			t.Refresh()
		})
	}()
}

// ── 关闭外屏 ──

func (t *Tools) toggleExternal() {
	if t.o.ExternalDisplay == nil || t.extBusy {
		return
	}
	if !t.extAvailable && !t.extOff {
		return
	}
	t.extBusy = true
	t.Refresh()
	ed := t.o.ExternalDisplay
	off := t.extOff
	go func() {
		var err error
		if off {
			err = ed.Enable()
		} else {
			err = ed.Disable()
		}
		t.main(func() {
			t.extBusy = false
			if err != nil {
				t.notify("vole-tools-external", i18n.T("无法切换外接显示器"), err.Error())
			}
			t.refreshExternal()
			t.Refresh()
		})
	}()
}

// ── 风扇降温 ──

func (t *Tools) toggleFan() {
	if t.o.Fan == nil || t.fanBusy {
		return
	}
	next := fan.ModeCool
	if t.fanMode == fan.ModeCool || t.fanMode == fan.ModeMax {
		next = fan.ModeAuto
	}
	t.fanBusy = true
	t.Refresh()
	f := t.o.Fan
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := f.SetMode(ctx, next)
		t.main(func() {
			t.fanBusy = false
			if err != nil {
				if !errors.Is(err, fan.ErrCanceled) {
					t.notify("vole-tools-fan", i18n.T("无法切换风扇模式"), fanErrorText(err))
				}
			} else {
				t.fanMode = next
			}
			t.Refresh()
		})
	}()
}

func fanErrorText(err error) string {
	switch {
	case errors.Is(err, fan.ErrSMC):
		return i18n.T("写入风扇控制失败")
	case errors.Is(err, fan.ErrNoFans):
		return i18n.T("没有可控风扇")
	case errors.Is(err, fan.ErrHelperUnavailable):
		return i18n.T("风扇助手不可用")
	case errors.Is(err, fan.ErrBadRequest):
		return i18n.T("风扇请求无效")
	default:
		return err.Error()
	}
}

// ── 清洁屏幕 ──

func (t *Tools) startClean(d time.Duration) {
	cs := t.o.CleanScreen
	if cs == nil {
		return
	}
	t.closeMenu()
	if !cs.Trusted() {
		// ShowMain 会调 Close()，所以先打开主窗口，再置弹层状态
		if t.o.Controller != nil {
			t.o.Controller.ShowMain("")
		}
		t.cleanPending = d
		t.cleanAsk = true
		t.Refresh()
		return
	}
	t.enterClean(d, true)
}

func (t *Tools) enterClean(d time.Duration, blockKeys bool) {
	cs := t.o.CleanScreen
	if cs == nil {
		return
	}
	blocked, err := cs.Enter(d, blockKeys, func() {
		t.main(func() { t.finishCleanScreen() })
	})
	if err != nil && !blocked && !cs.Active() {
		t.notify("vole-tools-clean", i18n.T("无法进入清洁屏幕"), err.Error())
	}
	t.Refresh()
}

func (t *Tools) finishCleanScreen() {
	if t.o.CleanScreen != nil {
		t.o.CleanScreen.Exit()
	}
	t.Refresh()
}

func (t *Tools) skipCleanAsk() {
	d := t.cleanPending
	t.cleanAsk = false
	t.enterClean(d, false)
}

func (t *Tools) openAccessibility() {
	t.cleanAsk = false
	if t.o.CleanScreen != nil {
		t.o.CleanScreen.OpenAccessibilitySettings()
	}
}

// ── 网络与测速 ──

func (t *Tools) loadSnapshot() {
	if t.o.Snapshot == nil {
		t.netLoading, t.netSnap, t.netErr = false, nil, nil
		return
	}
	if t.netCancel != nil {
		t.netCancel()
	}
	t.netGen++
	gen := t.netGen
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.netCancel = cancel
	t.netLoading, t.netErr = true, nil
	fn := t.o.Snapshot
	go func() {
		snap, err := fn(ctx)
		t.main(func() {
			if !t.netOpen || gen != t.netGen {
				return
			}
			cancel()
			t.netCancel = nil
			t.netLoading = false
			if err != nil {
				t.netErr, t.netSnap = err, nil
			} else {
				s := snap
				t.netSnap, t.netErr = &s, nil
			}
			t.Refresh()
		})
	}()
}

func (t *Tools) startSpeed() {
	if t.o.SpeedTest == nil {
		t.speedState, t.speedErr = speedFailed, errors.New(i18n.T("测速不可用"))
		return
	}
	if t.speedCancel != nil {
		t.speedCancel()
	}
	t.speedGen++
	gen := t.speedGen
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.speedCancel = cancel
	t.speedState, t.speedErr = speedRunning, nil
	st := t.o.SpeedTest
	go func() {
		res, err := st.Run(ctx)
		t.main(func() {
			if !t.netOpen || gen != t.speedGen {
				return
			}
			cancel()
			t.speedCancel = nil
			if err != nil {
				t.speedState, t.speedErr = speedFailed, err
			} else {
				t.speedState, t.speedRes, t.speedErr = speedDone, res, nil
			}
			t.Refresh()
		})
	}()
}

func (t *Tools) cancelSpeed() {
	t.speedGen++
	if t.speedCancel != nil {
		t.speedCancel()
		t.speedCancel = nil
	}
	t.speedState, t.speedErr = speedIdle, nil
	t.Refresh()
}

func (t *Tools) cleanupNetwork() {
	t.netGen++
	t.speedGen++
	if t.netCancel != nil {
		t.netCancel()
		t.netCancel = nil
	}
	if t.speedCancel != nil {
		t.speedCancel()
		t.speedCancel = nil
	}
	t.netLoading = false
	if t.speedState == speedRunning {
		t.speedState = speedIdle
	}
}

func (t *Tools) closeNetwork() {
	t.netOpen = false
	t.cleanupNetwork()
	t.netSnap, t.netErr = nil, nil
	t.speedState, t.speedRes, t.speedErr = speedIdle, speedtest.Result{}, nil
}

// ── 系统诊断 ──

func (t *Tools) loadDoctor() {
	if t.o.DoctorInput == nil {
		t.docLoading, t.docErr = false, errors.New(i18n.T("诊断不可用"))
		return
	}
	if t.docCancel != nil {
		t.docCancel()
	}
	t.docGen++
	gen := t.docGen
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.docCancel = cancel
	t.docLoading, t.docErr, t.docCopied = true, nil, false
	fn := t.o.DoctorInput
	go func() {
		in := fn(ctx)
		rep := doctor.Collect(in)
		t.main(func() {
			if !t.docOpen || gen != t.docGen {
				return
			}
			cancel()
			t.docCancel = nil
			t.docLoading = false
			t.docReport = &rep
			t.Refresh()
		})
	}()
}

func (t *Tools) cleanupDoctor() {
	t.docGen++
	if t.docCancel != nil {
		t.docCancel()
		t.docCancel = nil
	}
	t.docLoading = false
}

func (t *Tools) closeDoctor() {
	t.docOpen = false
	t.cleanupDoctor()
	t.docReport, t.docErr, t.docCopied = nil, nil, false
}

func (t *Tools) copyReport() {
	if t.docReport == nil {
		return
	}
	text := t.docReport.Markdown
	if t.o.Copy != nil {
		t.o.Copy(text)
	} else {
		mygo.Clipboard.WriteText(text)
	}
	t.docCopied = true
	t.Refresh()
}

func (t *Tools) gotoIssue(target string) {
	t.closeDoctor()
	switch target {
	case "clean":
		if t.o.Controller != nil {
			t.o.Controller.ShowMain("clean")
		}
	case "status":
		if t.o.Controller != nil {
			t.o.Controller.ShowMain("status")
		}
	case "settings":
		if t.o.OpenFDA != nil {
			t.o.OpenFDA()
		}
	}
	t.Refresh()
}

// ── 其他入口 ──

func (t *Tools) openAI() {
	t.closeMenu()
	if t.o.OpenAI != nil {
		t.o.OpenAI()
	}
}

func (t *Tools) openSettings() {
	t.closeMenu()
	if t.o.Controller != nil {
		t.o.Controller.OpenSettings()
	}
}

func (t *Tools) openAbout() {
	t.closeMenu()
	if t.o.About != nil {
		t.o.About()
		return
	}
	mygo.App.ShowAboutPanel(mygo.AboutPanelOptions{
		ApplicationName:    "Vole",
		ApplicationVersion: t.o.Version,
		Credits:            i18n.T("清理与系统状态工具，基于 Mole 开源项目"),
	})
}

func (t *Tools) notify(id, title, body string) {
	if t.o.Notify != nil {
		t.o.Notify(id, title, body)
	}
}

// showNotification 发一条系统通知；开发时不是 .app，系统不支持就跳过。
func showNotification(id, title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body})
	go func() { _ = n.Show() }()
}

// keepDurationLabel 是时长选项的文字。
func keepDurationLabel(d time.Duration) string {
	switch d {
	case 30 * time.Minute:
		return i18n.T("30 分钟")
	case time.Hour:
		return i18n.T("1 小时")
	case 2 * time.Hour:
		return i18n.T("2 小时")
	case 4 * time.Hour:
		return i18n.T("4 小时")
	}
	return i18n.T("直到手动关闭")
}

// cleanDurationLabel 是清洁屏幕时长选项的文字。
func cleanDurationLabel(d time.Duration) string {
	switch d {
	case time.Minute:
		return i18n.T("1 分钟")
	case 2 * time.Minute:
		return i18n.T("2 分钟")
	case 5 * time.Minute:
		return i18n.T("5 分钟")
	}
	return i18n.T("手动退出")
}

// ifaceKind 把网卡粗分成 Wi-Fi / 以太网 / VPN / 其他。ports 是硬件端口名表（networksetup），
// 没有时按网卡名猜。
func ifaceKind(name string, ports map[string]string) string {
	switch {
	case strings.HasPrefix(name, "utun"), strings.HasPrefix(name, "ipsec"), strings.HasPrefix(name, "ppp"),
		strings.HasPrefix(name, "tun"), strings.HasPrefix(name, "tap"):
		return i18n.T("VPN")
	case strings.HasPrefix(name, "bridge"):
		return i18n.T("以太网")
	}
	if port := strings.ToLower(ports[name]); port != "" {
		switch {
		case strings.Contains(port, "wi-fi"):
			return i18n.T("Wi-Fi")
		case strings.Contains(port, "ethernet"), strings.Contains(port, "thunderbolt"):
			return i18n.T("以太网")
		case strings.Contains(port, "bluetooth"):
			return i18n.T("其他")
		}
	}
	switch {
	case name == "en0":
		return i18n.T("Wi-Fi")
	case strings.HasPrefix(name, "en"):
		return i18n.T("以太网")
	}
	return i18n.T("其他")
}

func formatMbps(v float64) string { return fmt.Sprintf("%.1f Mbps", v) }
func formatMs(v float64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f ms", v)
}
