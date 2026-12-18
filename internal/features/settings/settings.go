// SPDX-License-Identifier: GPL-3.0-only

// Package settings 是设置面板：在主窗口里弹出（应用菜单「设置… ⌘,」或菜单栏面板进入），布局参照 Mole app 的设置面板，
// 只有「通用」一页，只放 Vole 现在真正支持的：完全磁盘访问、界面语言、开机自动启动。
// 语言写进 core/settings，下次启动由 i18n 读取，所以要重启才生效。状态只在主线程读写。
package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	corefan "vole/internal/core/fan"
	store "vole/internal/core/settings"
	"vole/internal/core/sysenv"
	"vole/internal/i18n"
	"vole/internal/kit"
)

// Login 是「开机自动启动」的后端（和菜单栏面板用同一套：mygo.App.OpenAtLogin / SetOpenAtLogin）。
type Login struct {
	Enabled  func() bool
	Set      func(bool) error
	Disabled string // 非空：开关置灰，写原因（如开发版不是 .app，系统不让注册）
}

// FanHelper 是「风扇助手」行的后端：查询状态、安装/移除；Run 默认在后台 goroutine 执行（测试里可同步）。
type FanHelper struct {
	Status  func() corefan.HelperStatus
	Install func(ctx context.Context) error
	Remove  func(ctx context.Context) error
	Run     func(func())
}

// Options 是面板的依赖。
type Options struct {
	Path     string               // 设置文件（core/settings.DefaultPath()）
	FDA      func() sysenv.Access // 完全磁盘访问的当前状态
	OpenFDA  func()               // 打开「系统设置 › 隐私与安全性 › 完全磁盘访问」
	Login    Login
	Relaunch func() // 重启 Vole（mygo.App.Relaunch）
	// Resolve 是选了某个语言后下次启动会用的语言（默认 i18n.Resolve，测试里换成固定的）。
	Resolve func(choice string) i18n.Lang
	// Alerts 打开 / 关闭失控进程提醒（外壳开始 / 停止巡检）；nil 时不显示这一项。
	Alerts func(on bool)
	// FanHelper 是风扇助手管理；nil 时不显示这一项。
	FanHelper *FanHelper
	// MenuBar 更新菜单栏常驻读数的段位（外壳立即启停）。
	MenuBar func(items []string)
}

// Panel 是设置面板。
type Panel struct {
	o     Options
	theme kit.Theme

	lang     string // 设置里选的语言；空 = 跟随系统
	fda      sysenv.Access
	loginOn  bool
	loginErr string
	saveErr  string
	alertsOn bool            // 失控进程提醒开着
	ignored  []store.Command // 已忽略的命令

	menuBar    []string // 菜单栏常驻读数段位
	menuBarErr string

	fanMu     sync.Mutex
	fanStatus corefan.HelperStatus
	fanBusy   string // "install" / "remove" / ""
	fanErr    string
}

// New 创建设置面板。
func New(o Options) *Panel {
	if o.Resolve == nil {
		o.Resolve = i18n.Resolve
	}
	return &Panel{o: o, theme: kit.Graphite()}
}

// Open 每次打开前重新读一遍：设置文件、完全磁盘访问、开机启动（可能在系统设置里改过）。
func (p *Panel) Open() {
	s, err := store.Load(p.o.Path)
	p.lang, p.saveErr, p.loginErr = s.Lang, "", ""
	p.alertsOn, p.ignored = !s.RunawayOff, s.Ignored
	p.menuBar, p.menuBarErr = store.NormalizeMenuBar(s.MenuBar), ""
	if err != nil {
		p.saveErr = i18n.T("设置文件读不了，已按默认设置显示：") + err.Error()
	}
	if p.o.FDA != nil {
		p.fda = p.o.FDA()
	}
	if p.o.Login.Enabled != nil && p.o.Login.Disabled == "" {
		p.loginOn = p.o.Login.Enabled()
	}
	if p.o.FanHelper != nil && p.o.FanHelper.Status != nil {
		p.fanMu.Lock()
		p.fanStatus = p.o.FanHelper.Status()
		p.fanErr = ""
		p.fanMu.Unlock()
	}
}

// 语言选项：语言名用各自的写法，不翻译（找自己能看懂的那一个）；只有「跟随系统」随界面语言。
var langs = []struct{ code, name string }{{"", ""}, {"zh", "中文"}, {"ko", "한국어"}, {"en", "English"}}

var (
	closeIcon  = kit.LineIcon(`<path d="M6 6l12 12M18 6 6 18"/>`)
	green      = ui.Hex("#3fae8a")
	red        = ui.Hex("#f08a7a")
	warn       = ui.Hex("#e8a44a")
	panelBG    = ui.LinearGradient{From: ui.Hex("#3b3833"), To: ui.Hex("#2a2927"), Angle: 180, Oklab: true}
	lineColor  = ui.RGBA(255, 255, 255, 0.08)
	panelWidth = float32(600)
)

// View 画设置面板（打开时）：半透明遮罩 + 居中面板。点遮罩、按 Esc、点右上角关闭。
func (p *Panel) View(c *ui.Context, open *bool) {
	t := p.theme
	ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.42))
		panel.Width(panelWidth).Padding(28, 32, 20, 32).Radius(20).LinearGradient(panelBG).
			Border(1, ui.RGBA(255, 255, 255, 0.10)).TextColor(t.Text).FontSize(kit.TextBody)
		ui.Column(c).FillWidth().Children(func() {
			ui.Row(c).FillWidth().Margin(0, 0, 12, 0).Children(func() {
				ui.Text(c, i18n.T("设置")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
				ui.Spacer(c)
				kit.IconButton(c.Key("close"), t, i18n.T("关闭设置"), closeIcon, 32).Background(t.Surface).OnClick(func() { *open = false })
			})
			p.fdaRow(c, t)
			p.langRow(c, t)
			p.menuBarRow(c, t)
			if p.o.FanHelper != nil {
				p.fanHelperRow(c, t)
			}
			p.loginRow(c, t)
			if p.o.Alerts != nil {
				p.alertsRow(c, t)
			}
		})
	})
}

// row 是一行设置：左边标题和说明（extra 画在说明下面），右边控件；除最后一行都有分隔线。
func row(c *ui.Context, t kit.Theme, key, title, desc string, last bool, extra, right func()) {
	r := ui.Row(c.Key(key)).FillWidth().Padding(16, 0).Gap(16)
	if !last {
		r.Border(1, lineColor).BorderWidth(0, 0, 1, 0)
	}
	r.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(kit.TextHeadline).FontWeight(kit.WeightSemibold).SingleLine()
			if desc != "" {
				ui.Text(c, desc).FontSize(kit.TextBody).TextColor(t.Muted).MaxLines(3).FillWidth()
			}
			if extra != nil {
				extra()
			}
		})
		ui.Box(c).Shrink(0).Children(right)
	})
}

// badge 是绿底状态标签（如「已授权」）。
func badge(c *ui.Context, text string, color ui.Color) {
	ui.Text(c, text).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).TextColor(color).
		Padding(6, 14).Radius(kit.RadiusM).Background(color.Alpha(0.16)).SingleLine()
}

// button 是浅色描边的小按钮（「去设置」「立即重启」）。
func button(c *ui.Context, t kit.Theme, key, text string, onClick func()) {
	buttonColor(c, t, key, text, green, onClick)
}

func buttonColor(c *ui.Context, t kit.Theme, key, text string, col ui.Color, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).Label(text).Height(kit.ControlL+4).Padding(0, 14).Radius(kit.RadiusM).Background(col.Alpha(0.16))
	if b.Hovered() {
		b.Background(col.Alpha(0.26))
	}
	b.Children(func() { ui.Text(c, text).FontWeight(kit.WeightSemibold).TextColor(col).SingleLine() })
	b.OnClick(onClick)
}

func (p *Panel) fdaRow(c *ui.Context, t kit.Theme) {
	row(c, t, "fda", i18n.T("完全磁盘访问"), i18n.T("扫描、清理时才能读到受系统保护的目录（如 Mail、Safari、信息）"), false, nil, func() {
		if p.fda == sysenv.AccessGranted {
			badge(c, i18n.T("已授权"), green)
			return
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, p.fda.String()).FontSize(kit.TextBody).TextColor(t.Muted).SingleLine()
			button(c, t, "open-fda", i18n.T("去设置"), func() {
				if p.o.OpenFDA != nil {
					p.o.OpenFDA()
				}
			})
		})
	})
}

func (p *Panel) langRow(c *ui.Context, t kit.Theme) {
	pending := p.o.Resolve(p.lang) != i18n.Current() // 选的语言和正在用的不一样：要重启才生效
	desc := i18n.T("重启 Vole 后生效")
	if os.Getenv("VOLE_LANG") != "" {
		desc = i18n.T("现在由环境变量 VOLE_LANG 决定，它优先于这里的选择")
	}
	row(c, t, "lang", i18n.T("语言"), desc, false, func() {
		if p.saveErr != "" {
			ui.Text(c, p.saveErr).FontSize(kit.TextSecondary).TextColor(red).MaxLines(2).FillWidth()
		}
		if pending && p.o.Relaunch != nil {
			ui.Row(c).Margin(6, 0, 0, 0).Children(func() { button(c, t, "relaunch", i18n.T("立即重启"), p.o.Relaunch) })
		}
	}, func() {
		ui.Row(c.Key("langs")).Padding(3).Gap(2).Radius(kit.RadiusL).Background(t.Surface).Children(func() {
			for _, l := range langs {
				name := l.name
				if l.code == "" {
					name = i18n.T("跟随系统")
				}
				b := ui.ButtonBase(c.Key("lang-"+l.code)).Label(name).Height(kit.ControlL+2).Padding(0, 12).Radius(kit.RadiusM + 2).TextColor(t.Muted)
				switch {
				case l.code == p.lang:
					b.Background(green.Alpha(0.22)).TextColor(green)
				case b.Hovered():
					b.TextColor(t.Text)
				}
				b.Children(func() { ui.Text(c, name).FontWeight(kit.WeightSemibold).SingleLine() })
				code := l.code
				b.OnClick(func() { p.setLang(code) })
			}
		})
	})
}

// setLang 选语言：马上写进设置文件（失败时保留原来的选择并显示原因）。
func (p *Panel) setLang(code string) {
	if code == p.lang {
		return
	}
	if _, err := store.Update(p.o.Path, func(s *store.Settings) { s.Lang = code }); err != nil {
		p.saveErr = i18n.T("保存设置失败：") + err.Error()
		return
	}
	p.lang, p.saveErr = code, ""
}

// menuBarRow：「菜单栏显示」——四个胶囊开关：网速（固定显示上下行）、CPU 占用、CPU 温度、内存占用。
func (p *Panel) menuBarRow(c *ui.Context, t kit.Theme) {
	row(c, t, "menubar", i18n.T("菜单栏显示"),
		i18n.T("在菜单栏图标右侧常驻显示实时读数；每个指标为上下两行的小块，块间以竖线分隔，选得越多占用宽度越大"), false, func() {
			if p.menuBarErr != "" {
				ui.Text(c, p.menuBarErr).FontSize(kit.TextSecondary).TextColor(red).MaxLines(2).FillWidth()
			}
			has := map[string]bool{}
			for _, id := range p.menuBar {
				has[id] = true
			}
			ui.Row(c.Key("menubar-switches")).Wrap().Margin(8, 0, 0, 0).Gap(16).AlignItems(ui.Center).Children(func() {
				for _, opt := range []struct{ id, label, switchLabel string }{
					{store.MenuBarNetBoth, i18n.T("网速"), i18n.T("网速开关")},
					{store.MenuBarCPUUsage, i18n.T("CPU 占用"), i18n.T("CPU 占用开关")},
					{store.MenuBarCPUTemp, i18n.T("CPU 温度"), i18n.T("CPU 温度开关")},
					{store.MenuBarMem, i18n.T("内存占用"), i18n.T("内存占用开关")},
				} {
					on := has[opt.id]
					ui.Row(c.Key("menubar-opt-" + opt.id)).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, opt.label).FontSize(kit.TextBody).TextColor(t.Muted).SingleLine()
						b := ui.ButtonBase(c.Key("menubar-switch-" + opt.id)).Label(opt.switchLabel)
						b.Children(func() { switchView(c, on, false) })
						id := opt.id
						b.OnClick(func() { p.toggleMenuBar(id) })
					})
				}
			})
		}, func() {})
}

func (p *Panel) toggleMenuBar(id string) {
	items := slices.Clone(p.menuBar)
	if slices.Contains(items, id) {
		items = slices.DeleteFunc(items, func(x string) bool { return x == id })
	} else {
		items = append(items, id)
	}
	p.saveMenuBar(store.NormalizeMenuBar(items))
}

func (p *Panel) saveMenuBar(items []string) {
	if _, err := store.Update(p.o.Path, func(s *store.Settings) { s.MenuBar = items }); err != nil {
		p.menuBarErr = i18n.T("保存设置失败：") + err.Error()
		return
	}
	p.menuBar, p.menuBarErr = items, ""
	if p.o.MenuBar != nil {
		p.o.MenuBar(items)
	}
}

func (p *Panel) fanHelperRow(c *ui.Context, t kit.Theme) {
	p.fanMu.Lock()
	st, busy, errText := p.fanStatus, p.fanBusy, p.fanErr
	p.fanMu.Unlock()
	row(c, t, "fan-helper", i18n.T("风扇助手"),
		i18n.T("调节风扇转速需要管理员授权安装后台助手，安装一次后切换模式不再询问。"), false, func() {
			if errText != "" {
				ui.Text(c, errText).FontSize(kit.TextSecondary).TextColor(red).MaxLines(2).FillWidth()
			}
		}, func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				switch {
				case busy == "install":
					ui.Text(c, i18n.T("正在安装…")).FontSize(kit.TextBody).TextColor(t.Muted).SingleLine()
				case busy == "remove":
					ui.Text(c, i18n.T("正在移除…")).FontSize(kit.TextBody).TextColor(t.Muted).SingleLine()
				case st.State == corefan.StateRunning:
					badge(c, i18n.T("已安装"), green)
					buttonColor(c, t, "fan-helper-remove", i18n.T("移除"), red, func() { p.runFanHelper(c, "remove") })
				case st.State == corefan.StateOutdated:
					badge(c, i18n.T("需要更新"), warn)
					button(c, t, "fan-helper-install", i18n.T("重新安装"), func() { p.runFanHelper(c, "install") })
					buttonColor(c, t, "fan-helper-remove", i18n.T("移除"), red, func() { p.runFanHelper(c, "remove") })
				case st.State == corefan.StateStopped:
					badge(c, i18n.T("未运行"), red)
					button(c, t, "fan-helper-install", i18n.T("重新安装"), func() { p.runFanHelper(c, "install") })
					buttonColor(c, t, "fan-helper-remove", i18n.T("移除"), red, func() { p.runFanHelper(c, "remove") })
				default:
					badge(c, i18n.T("未安装"), t.Muted)
					button(c, t, "fan-helper-install", i18n.T("安装"), func() { p.runFanHelper(c, "install") })
				}
			})
		})
}

func (p *Panel) runFanHelper(c *ui.Context, action string) {
	fh := p.o.FanHelper
	if fh == nil {
		return
	}
	p.fanMu.Lock()
	if p.fanBusy != "" {
		p.fanMu.Unlock()
		return
	}
	p.fanBusy = action
	p.fanErr = ""
	p.fanMu.Unlock()
	svc := c.Services()
	svc.Invalidate()
	run := fh.Run
	if run == nil {
		run = func(fn func()) { go fn() }
	}
	run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var err error
		if action == "remove" {
			err = fh.Remove(ctx)
		} else {
			err = fh.Install(ctx)
		}
		var st corefan.HelperStatus
		if fh.Status != nil {
			st = fh.Status()
		}
		p.fanMu.Lock()
		p.fanBusy = ""
		p.fanStatus = st
		if err != nil && !errors.Is(err, corefan.ErrCanceled) {
			p.fanErr = i18n.T("操作失败：") + err.Error()
		} else {
			p.fanErr = ""
		}
		p.fanMu.Unlock()
		svc.Invalidate()
	})
}

func (p *Panel) loginRow(c *ui.Context, t kit.Theme) {
	disabled := p.o.Login.Disabled != "" || p.o.Login.Set == nil
	desc := i18n.T("登录 Mac 时自动打开 Vole，只在菜单栏显示图标")
	if p.o.Login.Disabled != "" {
		desc = p.o.Login.Disabled
	}
	row(c, t, "login", i18n.T("开机自动启动"), desc, p.o.Alerts == nil, func() {
		if p.loginErr != "" {
			ui.Text(c, p.loginErr).FontSize(kit.TextSecondary).TextColor(red).MaxLines(2).FillWidth()
		}
	}, func() {
		on := p.loginOn && !disabled
		b := ui.ButtonBase(c.Key("login-switch")).Label(i18n.T("开机自动启动开关")).Disabled(disabled)
		b.Children(func() { switchView(c, on, disabled) })
		b.OnClick(func() {
			if disabled {
				return
			}
			want := !p.loginOn
			if err := p.o.Login.Set(want); err != nil {
				p.loginErr = i18n.T("设置失败：") + err.Error()
				return
			}
			p.loginErr, p.loginOn = "", want
			if p.o.Login.Enabled != nil {
				p.loginOn = p.o.Login.Enabled()
			}
		})
	})
}

// switchView 画一个开关（只画，点击由外面的按钮处理）。
func switchView(c *ui.Context, on, disabled bool) {
	w, h := float32(46), float32(26)
	bg := ui.RGBA(255, 255, 255, 0.14)
	if on {
		bg = green
	}
	el := ui.Box(c).Size(w, h).Shrink(0).Radius(h / 2).Background(bg).Children(func() {
		knob := ui.Box(c).Size(h-6, h-6).Radius((h - 6) / 2).Background(ui.Hex("#f5f1ec")).Absolute().Top(3)
		if on {
			knob.Right(3)
		} else {
			knob.Left(3)
		}
	})
	if disabled {
		el.Opacity(0.4)
	}
}

// alertsRow：「失控进程提醒」开关，下面列出已忽略的命令，每个可以取消忽略。
func (p *Panel) alertsRow(c *ui.Context, t kit.Theme) {
	desc := i18n.T("持续 5 分钟占满一个核左右或更多、或父进程已退出还在高占用的进程：菜单栏图标变橙，并发一条通知")
	row(c, t, "alerts", i18n.T("失控进程提醒"), desc, true, func() {
		if len(p.ignored) == 0 {
			return
		}
		ui.Text(c, i18n.T("已忽略的命令")).FontSize(kit.TextSecondary).FontWeight(kit.WeightSemibold).TextColor(t.Muted).Margin(6, 0, 0, 0).SingleLine()
		for _, cmd := range p.ignored {
			ui.Row(c.Key("ignored-" + cmd.Path + "\x00" + cmd.Script)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, commandText(cmd)).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).
					SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Tooltip(cmd.Path + " " + cmd.Script)
				b := ui.ButtonBase(c.Key("unignore")).Label(i18n.T("取消忽略")+" "+commandText(cmd)).Padding(2, 8).Radius(kit.RadiusS)
				if b.Hovered() {
					b.Background(t.Hover)
				}
				b.Children(func() { ui.Text(c, i18n.T("取消忽略")).FontSize(kit.TextSecondary).TextColor(green).SingleLine() })
				b.OnClick(func() { p.unignore(cmd) })
			})
		}
	}, func() {
		b := ui.ButtonBase(c.Key("alerts-switch")).Label(i18n.T("失控进程提醒开关"))
		b.Children(func() { switchView(c, p.alertsOn, false) })
		b.OnClick(func() {
			on := !p.alertsOn
			if _, err := store.Update(p.o.Path, func(s *store.Settings) { s.RunawayOff = !on }); err != nil {
				p.saveErr = i18n.T("保存设置失败：") + err.Error()
				return
			}
			p.alertsOn = on
			p.o.Alerts(on)
		})
	})
}

// unignore 把命令从忽略列表里去掉。
func (p *Panel) unignore(cmd store.Command) {
	s, err := store.Update(p.o.Path, func(s *store.Settings) {
		s.Ignored = slices.DeleteFunc(s.Ignored, func(x store.Command) bool { return x == cmd })
	})
	if err != nil {
		p.saveErr = i18n.T("保存设置失败：") + err.Error()
		return
	}
	p.ignored = s.Ignored // 巡检每轮都读设置，下一轮起这个命令又会被提醒
}

// commandText 是忽略列表里一个命令的写法：「python3 · train.py」。
func commandText(c store.Command) string {
	name := filepath.Base(c.Path)
	switch {
	case c.Script == "":
		return name
	case strings.HasPrefix(c.Script, "-"):
		return name + " " + c.Script
	}
	return name + " · " + filepath.Base(c.Script)
}
