// SPDX-License-Identifier: GPL-3.0-only

package tools

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"vole/internal/core/doctor"
	"vole/internal/core/fan"
	"vole/internal/core/keepawake"
	"vole/internal/features/statusui"
	"vole/internal/i18n"
	"vole/internal/kit"
)

var (
	KeepIcon            = kit.LineIcon(`<path d="M4 9h12v6a4 4 0 0 1-4 4H8a4 4 0 0 1-4-4V9Z"/><path d="M16 10h1.5a2.5 2.5 0 0 1 0 5H16"/><path d="M7 3v2M11 3v2"/>`)
	CleanScreenIcon     = kit.LineIcon(`<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8M12 17v4"/><path d="m9 8 6 5M15 8l-6 5"/>`)
	ExternalDisplayIcon = kit.LineIcon(`<rect x="2" y="4" width="13" height="10" rx="2"/><path d="M6 18h5M8.5 14v4"/><rect x="17" y="7" width="5" height="7" rx="1"/>`)
	FanIcon             = kit.LineIcon(`<circle cx="12" cy="12" r="2"/><path d="M12 10c0-3 1-6 4-6 2 0 3 2 2 4-1 1.5-3 2-6 2ZM14 12c3 0 6 1 6 4 0 2-2 3-4 2-1.5-1-2-3-2-6ZM12 14c0 3-1 6-4 6-2 0-3-2-2-4 1-1.5 3-2 6-2ZM10 12c-3 0-6-1-6-4 0-2 2-3 4-2 1.5 1 2 3 2 6Z"/>`)
	DesktopIcon         = kit.LineIcon(`<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 10h18"/><path d="M7 14h.01M11 14h.01M15 14h.01"/>`)
	NetworkIcon         = kit.LineIcon(`<path d="M3 12h3l2-6 4 12 2-8 2 4h5"/>`)
	AIIcon              = kit.LineIcon(`<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8Z"/><path d="M19 16v4M17 18h4"/>`)
	DoctorIcon          = kit.LineIcon(`<path d="M6 3v5a4 4 0 0 0 8 0V3"/><path d="M10 12v3a5 5 0 0 0 10 0v-2"/><circle cx="20" cy="11" r="2"/>`)
	SettingsIcon        = kit.LineIcon(`<circle cx="12" cy="12" r="3"/><path d="M12 2.5v3M12 18.5v3M2.5 12h3M18.5 12h3M5.3 5.3l2.1 2.1M16.6 16.6l2.1 2.1M5.3 18.7l2.1-2.1M16.6 7.4l2.1-2.1"/>`)
	AboutIcon           = kit.LineIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>`)
)

var (
	closeIcon = kit.LineIcon(`<path d="M6 6l12 12M18 6 6 18"/>`)
	green     = ui.Hex("#3fae8a")
	red       = ui.Hex("#f08a7a")
	panelBG   = ui.LinearGradient{From: ui.Hex("#3b3833"), To: ui.Hex("#2a2927"), Angle: 180, Oklab: true}
	lineColor = ui.RGBA(255, 255, 255, 0.08)
)

// View 画下拉菜单和各工具面板；anchor 是顶栏 Logo 按钮。
func (t *Tools) View(c *ui.Context, anchor ui.Element) {
	if t.open {
		t.menu(c, anchor)
	}
	if t.cleanAsk {
		t.cleanAskDialog(c)
	}
	if t.netOpen {
		t.networkDialog(c)
	}
	if !t.netOpen {
		t.cleanupNetwork()
	}
	if t.docOpen {
		t.doctorDialog(c)
	}
	if !t.docOpen {
		t.cleanupDoctor()
	}
}

func (t *Tools) menu(c *ui.Context, anchor ui.Element) {
	ui.PopoverBase(c, anchor, &t.open, func(panel ui.Element) {
		panel.Width(300).Padding(8).Radius(16).LinearGradient(panelBG).
			Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(t.theme.Text).FontSize(kit.TextBody).Gap(2).
			Shadow(0, 8, 28, 0, ui.RGBA(0, 0, 0, 0.35))
		panel.Children(func() {
			awake := keepawake.State{}
			if t.o.KeepAwake != nil {
				awake = t.o.KeepAwake.State()
			}
			keepStatus := ""
			if awake.Active {
				keepStatus = i18n.T("常亮已开启") + " · " + t.keepRemaining(awake)
			}
			t.keepRow = t.menuRow(c, "keep", i18n.T("保持常亮"), KeepIcon, awake.Active, false, keepStatus, func() { t.toggleSubmenu("keep") })
			t.cleanRow = t.menuRow(c, "clean", i18n.T("清洁屏幕"), CleanScreenIcon, t.submenu == "clean", false, "", func() { t.toggleSubmenu("clean") })

			extDisabled := !t.extAvailable && !t.extOff
			extStatus := ""
			switch {
			case t.extOff:
				extStatus = i18n.T("外屏已关闭")
			case extDisabled:
				extStatus = i18n.T("没有连接外接显示器")
			case t.extBusy:
				extStatus = i18n.T("切换中…")
			}
			t.menuRow(c, "external", i18n.T("关闭外屏"), ExternalDisplayIcon, t.extOff, extDisabled || t.extBusy, extStatus, t.toggleExternal)

			fanActive := t.fanMode == fan.ModeCool || t.fanMode == fan.ModeMax
			fanStatus := ""
			switch {
			case t.fanBusy:
				fanStatus = i18n.T("切换中…")
			case fanActive:
				fanStatus = i18n.T("正在降温")
			}
			t.menuRow(c, "fan", i18n.T("风扇降温"), FanIcon, fanActive, t.o.Fan == nil || t.fanBusy, fanStatus, t.toggleFan)

			deskStatus := ""
			switch {
			case t.desktopBusy:
				deskStatus = i18n.T("切换中…")
			case t.desktopHidden:
				deskStatus = i18n.T("桌面已隐藏")
			}
			t.menuRow(c, "desktop", i18n.T("隐藏桌面"), DesktopIcon, t.desktopHidden, t.o.DesktopIcons == nil || t.desktopBusy, deskStatus, t.toggleDesktop)

			menuDivider(c)
			t.menuRow(c, "network", i18n.T("网络与测速"), NetworkIcon, false, false, "", t.OpenNetwork)
			t.menuRow(c, "ai", i18n.T("AI 工具清理"), AIIcon, false, false, "", t.openAI)
			t.menuRow(c, "doctor", i18n.T("运行诊断"), DoctorIcon, false, false, "", t.OpenDoctor)
			menuDivider(c)
			t.menuRow(c, "settings", i18n.T("设置"), SettingsIcon, false, false, "", t.openSettings)
			t.menuRow(c, "about", i18n.T("关于 Vole"), AboutIcon, false, false, "", t.openAbout)

			switch t.submenu {
			case "keep":
				t.keepSubmenu(c, awake.Active)
			case "clean":
				t.cleanSubmenu(c)
			}
		})
	})
}

func (t *Tools) toggleSubmenu(name string) {
	if t.submenu == name {
		t.submenu = ""
		return
	}
	t.submenu = name
}

func menuDivider(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Shrink(0).Margin(4, 0, 4, 0).Background(lineColor)
}

func (t *Tools) menuRow(c *ui.Context, key, title string, icon *ui.SVG, active, disabled bool, status string, onClick func()) ui.Element {
	b := ui.ButtonBase(c.Key("menu-"+key)).Label(title).FillWidth().Height(38).Shrink(0).Padding(0, 12).Gap(10).Radius(10).Justify(ui.Start)
	switch {
	case active:
		b.Background(t.theme.Accent.Alpha(0.14))
	case !disabled && b.Hovered():
		b.Background(ui.RGBA(255, 255, 255, 0.08))
	}
	if disabled {
		b.Disabled(true).Opacity(0.4)
	}
	b.Children(func() {
		col := t.theme.Text
		switch {
		case active:
			col = t.theme.Accent
		case disabled:
			col = t.theme.Muted
		}
		if icon != nil {
			ui.Icon(c, icon).Size(16, 16).Shrink(0).TextColor(col)
		}
		ui.Text(c, title).FontSize(kit.TextBody).TextColor(col).SingleLine()
		ui.Spacer(c)
		if status != "" {
			scol := t.theme.Muted
			if active {
				scol = t.theme.Accent
			}
			ui.Text(c, status).FontSize(kit.TextCaption).TextColor(scol).SingleLine().Shrink(0)
		}
	})
	b.OnClick(func() {
		if !disabled {
			onClick()
		}
	})
	return b
}

func durationKey(d time.Duration) string {
	switch d {
	case 30 * time.Minute:
		return "30m"
	case time.Hour:
		return "1h"
	case 2 * time.Hour:
		return "2h"
	case 4 * time.Hour:
		return "4h"
	case time.Minute:
		return "1m"
	case 2 * time.Minute:
		return "2m"
	case 5 * time.Minute:
		return "5m"
	}
	return "manual"
}

func (t *Tools) keepSubmenu(c *ui.Context, active bool) {
	ui.Column(c.Key("sub-keep")).AttachTo(t.keepRow, ui.AnchorTopRight, ui.AnchorTopLeft).MarginStart(6).
		Width(220).Padding(8).Radius(14).LinearGradient(panelBG).
		Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(t.theme.Text).FontSize(kit.TextBody).Gap(2).
		Children(func() {
			ui.Text(c, i18n.T("模式")).FontSize(kit.TextCaption).TextColor(t.theme.Muted).Padding(4, 8).SingleLine()
			t.modeRow(c, "display", i18n.T("仅保持屏幕"), i18n.T("屏幕保持点亮，任务继续运行"), keepawake.ModeDisplay)
			t.modeRow(c, "task", i18n.T("仅保持任务"), i18n.T("屏幕可以睡眠，任务继续运行"), keepawake.ModeTask)
			menuDivider(c)
			for _, d := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 0} {
				d := d
				t.menuRow(c, "keep-d-"+durationKey(d), keepDurationLabel(d), nil, false, false, "", func() { t.startKeep(d) })
			}
			if active {
				menuDivider(c)
				t.menuRow(c, "keep-stop", i18n.T("停止常亮"), nil, false, false, "", t.stopKeep)
			}
		})
}

func (t *Tools) modeRow(c *ui.Context, key, title, desc string, mode keepawake.Mode) {
	selected := t.keepMode == mode
	b := ui.ButtonBase(c.Key("keep-mode-"+key)).Label(title).FillWidth().Shrink(0).Padding(8, 10).Gap(8).Radius(10).Justify(ui.Start)
	if selected {
		b.Background(t.theme.Accent.Alpha(0.14))
	} else if b.Hovered() {
		b.Background(ui.RGBA(255, 255, 255, 0.08))
	}
	b.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).TextColor(t.theme.Text).SingleLine()
			ui.Text(c, desc).FontSize(kit.TextCaption).TextColor(t.theme.Muted).SingleLine()
		})
		if selected {
			ui.Text(c, "✓").FontSize(kit.TextBody).TextColor(t.theme.Accent).Shrink(0)
		}
	})
	b.OnClick(func() { t.keepMode = mode })
}

func (t *Tools) cleanSubmenu(c *ui.Context) {
	ui.Column(c.Key("sub-clean")).AttachTo(t.cleanRow, ui.AnchorTopRight, ui.AnchorTopLeft).MarginStart(6).
		Width(220).Padding(8).Radius(14).LinearGradient(panelBG).
		Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(t.theme.Text).FontSize(kit.TextBody).Gap(2).
		Children(func() {
			for _, d := range []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 0} {
				d := d
				t.menuRow(c, "clean-d-"+durationKey(d), cleanDurationLabel(d), nil, false, false, "", func() { t.startClean(d) })
			}
		})
}

// ── 弹层 ──

func (t *Tools) dialogButton(c *ui.Context, key, text string, primary bool, onClick func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Label(text).Height(kit.ControlL+8).Padding(0, 16).Radius(kit.RadiusM).Background(t.theme.Surface)
	if primary {
		b.Background(green.Alpha(0.20))
	}
	if b.Hovered() {
		if primary {
			b.Background(green.Alpha(0.30))
		} else {
			b.Background(t.theme.Selected)
		}
	}
	col := t.theme.Text
	if primary {
		col = green
	}
	b.Children(func() { ui.Text(c, text).FontWeight(kit.WeightSemibold).TextColor(col).SingleLine() })
	b.OnClick(onClick)
	return b
}

func (t *Tools) cleanAskDialog(c *ui.Context) {
	tt := t.theme
	ui.DialogBase(c, &t.cleanAsk, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.42))
		panel.Width(480).Padding(28, 32, 20, 32).Radius(20).LinearGradient(panelBG).
			Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(tt.Text).FontSize(kit.TextBody)
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			ui.Text(c, i18n.T("清洁屏幕需要辅助功能权限")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).FillWidth()
			ui.Text(c, i18n.T("清洁屏幕时，Vole 会拦截亮度、音量、听写等功能键，退出后恢复；需要先在系统设置里允许辅助功能。")).
				FontSize(kit.TextBody).TextColor(tt.Muted).FillWidth()
			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Margin(8, 0, 0, 0).Children(func() {
				t.dialogButton(c, "clean-skip", i18n.T("暂时跳过"), false, t.skipCleanAsk)
				t.dialogButton(c, "clean-open-settings", i18n.T("打开系统设置"), true, t.openAccessibility)
			})
		})
	})
}

func (t *Tools) panelHeader(c *ui.Context, title, closeLabel, key string, onClose func()) {
	ui.Row(c).FillWidth().Margin(0, 0, 12, 0).Children(func() {
		ui.Text(c, title).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
		ui.Spacer(c)
		kit.IconButton(c.Key(key), t.theme, closeLabel, closeIcon, 32).Background(t.theme.Surface).OnClick(onClose)
	})
}

func sectionTitle(c *ui.Context, t kit.Theme, s string) {
	ui.Text(c, s).FontSize(kit.TextSecondary).FontWeight(kit.WeightSemibold).LetterSpacing(1).TextColor(t.Muted).SingleLine()
}

func smallButton(c *ui.Context, t kit.Theme, key, text string, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).Label(text).Height(kit.ControlL+4).Padding(0, 14).Radius(kit.RadiusM).Background(t.Surface)
	if b.Hovered() {
		b.Background(t.Selected)
	}
	b.Children(func() {
		ui.Text(c, text).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).TextColor(t.Text).SingleLine()
	})
	b.OnClick(onClick)
}

func (t *Tools) networkDialog(c *ui.Context) {
	tt := t.theme
	ui.DialogBase(c, &t.netOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.42))
		panel.Width(580).Padding(28, 32, 20, 32).Radius(20).LinearGradient(panelBG).
			Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(tt.Text).FontSize(kit.TextBody)
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			t.panelHeader(c, i18n.T("网络与测速"), i18n.T("关闭网络与测速"), "net-close", t.closeNetwork)

			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				sectionTitle(c, tt, i18n.T("网络"))
				ui.Spacer(c)
				smallButton(c, tt, "net-refresh", i18n.T("刷新"), t.loadSnapshot)
			})
			t.networkBody(c, tt)

			ui.Box(c).FillWidth().Height(1).Margin(8, 0, 8, 0).Background(lineColor)
			sectionTitle(c, tt, i18n.T("测速"))
			t.speedBody(c, tt)
		})
	})
}

func (t *Tools) networkBody(c *ui.Context, tt kit.Theme) {
	if t.netLoading {
		ui.Text(c, i18n.T("正在读取网络信息…")).FontSize(kit.TextBody).TextColor(tt.Muted).Padding(4, 0).SingleLine()
		return
	}
	if t.netSnap == nil {
		ui.Text(c, i18n.T("暂无网络数据")).FontSize(kit.TextBody).TextColor(tt.Muted).Padding(4, 0).SingleLine()
		return
	}
	snap := t.netSnap
	if len(snap.Net) == 0 {
		ui.Text(c, i18n.T("暂无网络数据")).FontSize(kit.TextBody).TextColor(tt.Muted).Padding(4, 0).SingleLine()
	} else {
		ui.Column(c.Key("net-list")).FillWidth().Gap(6).Children(func() {
			for _, n := range snap.Net {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, n.Name).Font(kit.Mono).FontSize(kit.TextBody).TextColor(tt.Text).Width(52).SingleLine()
					ui.Text(c, ifaceKind(n.Name, t.ports)).FontSize(kit.TextCaption).TextColor(tt.Muted).Padding(2, 6).Radius(kit.RadiusS).Background(tt.Surface).SingleLine()
					ip := n.IP
					if ip == "" {
						ip = "—"
					}
					ui.Text(c, ip).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(tt.Muted).Grow(1).MinWidth(0).SingleLine()
					ui.Text(c, "↓ "+statusui.RateText(n.Rate.In)+"  ↑ "+statusui.RateText(n.Rate.Out)).Font(kit.Mono).FontSize(kit.TextCaption).TextColor(tt.Muted).SingleLine()
				})
			}
		})
	}
	proxy := i18n.T("未启用")
	if snap.Proxy.Enabled {
		proxy = snap.Proxy.Type
		if snap.Proxy.Host != "" {
			if proxy != "" {
				proxy += " · "
			}
			proxy += snap.Proxy.Host
		}
		if proxy == "" {
			proxy = i18n.T("已启用")
		}
	}
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
		ui.Text(c, i18n.T("系统代理")).FontSize(kit.TextBody).TextColor(tt.Muted).Width(120).SingleLine()
		ui.Text(c, proxy).FontSize(kit.TextBody).TextColor(tt.Text).Grow(1).MinWidth(0).SingleLine()
	})
}

func (t *Tools) speedBody(c *ui.Context, tt kit.Theme) {
	switch t.speedState {
	case speedRunning:
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, i18n.T("测速中…")).FontSize(kit.TextBody).TextColor(tt.Muted).SingleLine()
			ui.Spacer(c)
			smallButton(c, tt, "speed-cancel", i18n.T("取消"), t.cancelSpeed)
		})
	case speedDone:
		ui.Row(c).FillWidth().Gap(10).Children(func() {
			t.statCell(c, tt, i18n.T("下载"), formatMbps(t.speedRes.DownloadMbps))
			t.statCell(c, tt, i18n.T("上传"), formatMbps(t.speedRes.UploadMbps))
			t.statCell(c, tt, i18n.T("延迟"), formatMs(t.speedRes.LatencyMs))
			t.statCell(c, tt, i18n.T("负载延迟"), formatMs(t.speedRes.LoadedLatencyMs))
		})
	case speedFailed:
		errText := ""
		if t.speedErr != nil {
			errText = t.speedErr.Error()
		}
		ui.Text(c, i18n.T("测速失败：")+errText).FontSize(kit.TextBody).TextColor(red).FillWidth()
		ui.Row(c).Children(func() { smallButton(c, tt, "speed-retry", i18n.T("重试"), t.startSpeed) })
	default:
		ui.Row(c).Children(func() { smallButton(c, tt, "speed-start", i18n.T("开始测速"), t.startSpeed) })
	}
}

func (t *Tools) statCell(c *ui.Context, tt kit.Theme, label, value string) {
	ui.Column(c).Grow(1).MinWidth(0).Padding(10, 10).Radius(kit.RadiusM).Background(tt.Surface).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(kit.TextCaption).TextColor(tt.Muted).SingleLine()
		ui.Text(c, value).Font(kit.Mono).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).TextColor(tt.Text).SingleLine()
	})
}

func (t *Tools) doctorDialog(c *ui.Context) {
	tt := t.theme
	ui.DialogBase(c, &t.docOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.42))
		panel.Width(600).Padding(28, 32, 20, 32).Radius(20).LinearGradient(panelBG).
			Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(tt.Text).FontSize(kit.TextBody)
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			t.panelHeader(c, i18n.T("系统诊断"), i18n.T("关闭系统诊断"), "doc-close", t.closeDoctor)
			switch {
			case t.docLoading:
				ui.Text(c, i18n.T("正在检查…")).FontSize(kit.TextBody).TextColor(tt.Muted).Padding(16, 0).SingleLine()
			case t.docErr != nil:
				ui.Text(c, i18n.T("诊断失败：")+t.docErr.Error()).FontSize(kit.TextBody).TextColor(red).FillWidth()
				ui.Row(c).Children(func() { smallButton(c, tt, "doc-retry", i18n.T("重试"), t.loadDoctor) })
			case t.docReport != nil:
				ui.Scroll(c.Key("doc-scroll")).FillWidth().MaxHeight(420).MinHeight(0).Children(func() {
					t.doctorReportBody(c, tt, t.docReport)
				})
				ui.Row(c).FillWidth().Gap(8).Margin(8, 0, 0, 0).Children(func() {
					smallButton(c, tt, "doc-rescan", i18n.T("重新扫描"), t.loadDoctor)
					copyLabel := i18n.T("复制报告")
					if t.docCopied {
						copyLabel = i18n.T("已复制")
					}
					smallButton(c, tt, "doc-copy", copyLabel, t.copyReport)
					ui.Spacer(c)
					smallButton(c, tt, "doc-log", i18n.T("显示操作日志"), func() {
						if t.o.OpenLog != nil {
							t.o.OpenLog()
						}
					})
				})
			}
		})
	})
}

func (t *Tools) doctorReportBody(c *ui.Context, tt kit.Theme, rep *doctor.Report) {
	sectionTitle(c, tt, i18n.T("待处理项"))
	if len(rep.Issues) == 0 {
		ui.Text(c, i18n.T("没有发现问题")).FontSize(kit.TextBody).TextColor(tt.Muted).Padding(4, 0).SingleLine()
	} else {
		ui.Column(c.Key("doc-issues")).FillWidth().Gap(8).Children(func() {
			for i, is := range rep.Issues {
				ui.Column(c.Key(fmt.Sprintf("issue-%d", i))).FillWidth().Padding(10, 12).Radius(kit.RadiusM).Background(tt.Surface).Gap(4).Children(func() {
					ui.Text(c, is.Title).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).TextColor(tt.Text).FillWidth()
					ui.Text(c, is.Detail).FontSize(kit.TextSecondary).TextColor(tt.Muted).FillWidth()
					if is.Target != "" {
						label := i18n.T("前往")
						switch is.Target {
						case "clean":
							label = i18n.T("前往清理")
						case "status":
							label = i18n.T("前往状态")
						case "settings":
							label = i18n.T("前往设置")
						}
						ui.Row(c).Margin(4, 0, 0, 0).Children(func() {
							smallButton(c, tt, fmt.Sprintf("issue-go-%d", i), label, func() { t.gotoIssue(is.Target) })
						})
					}
				})
			}
		})
	}
	for _, sec := range rep.Sections {
		ui.Box(c).FillWidth().Height(1).Margin(8, 0, 4, 0).Background(lineColor)
		sectionTitle(c, tt, sec.Title)
		for _, r := range sec.Rows {
			ui.Row(c).FillWidth().Padding(4, 0).Gap(12).Children(func() {
				ui.Text(c, r.Label).FontSize(kit.TextBody).TextColor(tt.Muted).Width(140).SingleLine()
				ui.Text(c, r.Value).FontSize(kit.TextBody).TextColor(tt.Text).Grow(1).MinWidth(0).SingleLine()
			})
		}
	}
}
