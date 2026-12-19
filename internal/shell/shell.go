// Package shell 是窗口外壳：背景、顶部居中胶囊 tab、右上角版本标签、模块切换。
// 它只认 module.Module，不知道任何具体功能。
package shell

import (
	_ "embed"
	"fmt"
	"os"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	// 应用菜单（顶部菜单栏）的标签由 mygo 按它自己的语言显示；这里带进 mygo 自带的简体中文译文。
	_ "github.com/egoist/mygo/locales/zh-Hans"

	"vole/internal/i18n"
	"vole/internal/kit"
	"vole/internal/module"
	"vole/internal/task"
)

// mainWindowStateKey 让主窗口的位置和大小跨销毁重建保持（mygo 的 WindowOptions.StateKey 按它存盘）。
const mainWindowStateKey = "vole-main"

// Options 配置外壳。
type Options struct {
	Name, Version string
	Modules       []module.Module // 顺序 = tab 顺序
	DefaultID     string          // 启动时停在哪个 tab
	MenuBar       *MenuBar        // 非空：常驻菜单栏，关主窗口不退出
	// Settings 非空时：应用菜单里加「设置… ⌘,」，在主窗口里弹出设置面板。
	Settings func(ctl Controller) Settings
	// Alerts 非空时（且有菜单栏）：后台巡检失控进程，提醒见 alerts.go。
	Alerts *Alerts
	// Tools 非空时：顶栏 Logo 变成菜单按钮，菜单内容由 Tools 画。
	Tools func(ctl Controller) Tools
}

// Tools 是 Logo 下拉菜单（保持常亮、清洁屏幕、工具面板等）。
type Tools interface {
	Toggle()                               // 点 Logo：开/关菜单
	Close()                                // 关菜单和弹层（切 tab、打开设置、隐藏主窗口时）
	View(c *ui.Context, anchor ui.Element) // 在主窗口上画菜单/弹层；anchor 是 Logo 按钮
	OnQuit()                               // 退出前收尾（退出清洁屏幕、恢复外显等）
}

// Settings 是设置面板：Open 在每次打开前重新读状态，View 在打开时画遮罩和面板（open 置 false 即关闭）。
type Settings interface {
	Open()
	View(c *ui.Context, open *bool)
}

// MenuBar 是菜单栏图标和它弹出的面板。
type MenuBar struct {
	Icon  []byte // template 图标（黑色 + 透明，32px = 16pt @2x）
	Width int    // 面板宽度（pt）；高度由 Panel.Height 决定
	// Panel 用外壳给的 Controller 建面板（面板里的「打开 Vole」「退出」要回调外壳）。
	Panel func(ctl Controller) Panel
	// Readout 非空时：菜单栏常驻读数。setIcon(nil) 清空读数恢复原图标。
	Readout func(setIcon func([]byte) error) Readout
	// ReadoutItems 启动时读取已保存的段位。
	ReadoutItems func() []string
}

// Readout 是菜单栏常驻读数：Init 给它后台任务 Runner，SetItems 更新段位。
type Readout interface {
	Init(tasks *task.Runner)
	SetItems(items []string)
}

// Panel 是菜单栏面板：弹出时 Show（开始采集），收起时 Hide（停掉）。
type Panel interface {
	Init(tasks *task.Runner)
	Show()
	Hide()
	View(c *ui.Context)
	Height() int // 面板现在该有的高度（pt），随内容变；外壳每次更新后按它调大小
}

// Controller 是面板能让外壳做的事。
type Controller interface {
	ShowMain(tab string)       // 打开（必要时重新显示）主窗口；tab 非空时切过去
	OpenSettings()             // 打开主窗口并弹出设置面板
	SetAlerts(on bool)         // 打开 / 关闭失控进程提醒
	SetMenuBar(items []string) // 更新菜单栏常驻读数段位
	Redraw()                   // 请求重画主窗口与菜单栏面板
	Quit()
}

// host 为单个模块提供能力。
type host struct{ tasks *task.Runner }

func (h host) Tasks() *task.Runner { return h.tasks }

// Shell 持有外壳自己的状态（当前 tab），只在主线程读写。
type Shell struct {
	opts    Options
	active  int
	runners []*task.Runner

	win       *mygo.Window // 主窗口；关窗即销毁，没有窗口时为 nil
	visible   bool         // 主窗口显示着
	fly       *mygo.Window // 菜单栏面板
	tray      *mygo.Tray
	noMenuBar bool // 菜单栏图标没建成，退回「关窗即退出」
	quitting  bool // 正在退出（OnBeforeQuit 之后），关窗时不再做隐藏处理

	// mainThread 把后台结果排到主线程；只有在还没有任何窗口时才用（默认 mygo.RunOnMain，测试可替换）。
	mainThread func(func())

	// dispatch 把后台结果异步排到主线程并触发重画。它指向当前主窗口的 Update；
	// 窗口销毁后换成菜单栏面板的（没有面板就沿用它——Update 对已销毁窗口只是排队，不碰原生窗口）。
	// 后台 goroutine 会读，主线程会换，所以用锁保护。
	dispMu   sync.Mutex
	dispatch func(func())

	settings     Settings
	settingsOpen bool
	tools        Tools
	logoEl       ui.Element

	// 失控进程提醒（alerts.go）
	alertTasks   *task.Runner
	alertsWanted bool // 设置里开着
	alertsOn     bool // 正在巡检
	alerting     bool // 菜单栏图标是提醒样式
	notified     map[alertKey]bool
	notify       func(id, title, body string) // 发系统通知；测试里替换

	readout     Readout
	readoutIcon []byte // 当前菜单栏读数图片；nil = 没有读数
}

// newShell 创建外壳并初始化所有模块；post 把函数排到主线程（窗口里是 win.Update，测试里是队列）。
func newShell(opts Options, post func(func())) *Shell {
	s := &Shell{opts: opts, mainThread: mygo.RunOnMain}
	for i, m := range opts.Modules {
		r := task.NewRunner(post)
		s.runners = append(s.runners, r)
		m.Init(host{tasks: r})
		if m.ID() == opts.DefaultID {
			s.active = i
		}
	}
	if len(opts.Modules) > 0 {
		opts.Modules[s.active].OnActivate()
	}
	if opts.Settings != nil {
		s.settings = opts.Settings(s)
	}
	if opts.Tools != nil {
		s.tools = opts.Tools(s)
	}
	return s
}

// switchTo 切 tab：先让旧模块停下只在可见时才跑的东西，再激活新模块。
func (s *Shell) switchTo(i int, m module.Module) {
	s.closeTools()
	s.opts.Modules[s.active].OnDeactivate()
	s.active = i
	m.OnActivate()
}

// close 取消所有模块的后台任务（会杀掉还在跑的扫描进程）。
func (s *Shell) close() {
	for _, r := range s.runners {
		r.Close()
	}
}

// Run 运行 Vole，阻塞到应用退出。
// 有菜单栏时：关主窗口即销毁窗口，只留菜单栏图标和面板，Dock 图标同时隐藏（切成 accessory）；
// ⌘Q 或面板里的「退出」才真正退出；开机自启时不创建主窗口，只留菜单栏图标。
func Run(opts Options) error {
	var s *Shell
	mygo.App.SetName(opts.Name)
	// 顶部菜单栏（关于 Vole、隐藏 Vole、退出 Vole、文件/编辑/显示/窗口）由 mygo 按它的语言显示，
	// 所以把 mygo 的语言设成和 Vole 界面一致（见 mygoLanguages、mygoLocale）。
	mygo.App.SetLanguages(mygoLanguages...)
	mygo.App.SetLocale(mygoLocale(i18n.Current()))
	if opts.Settings != nil {
		mygo.App.SetMenu(appMenu(func() {
			if s != nil {
				s.OpenSettings()
			}
		}))
	}
	mygo.App.WhenReady(func() {
		post := func(fn func()) {
			if s == nil {
				mygo.RunOnMain(fn) // 外壳还没建好（模块 Init 期间）：直接排到主线程
				return
			}
			s.post(fn)
		}
		s = newShell(opts, post)
		atLogin := opts.MenuBar != nil && mygo.App.WasOpenedAtLogin()
		if atLogin {
			s.opts.Modules[s.active].OnDeactivate() // 不显示主窗口时，只在可见时才跑的东西不跑
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		} else {
			s.visible = true
			if win := s.ensureWindow(); win != nil {
				win.Invalidate()
			}
		}
		if opts.MenuBar == nil {
			return
		}
		// 没有主窗口时再打开 app（Finder 里双击、Spotlight 打开）：按需重建
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !s.visible {
				s.ShowMain("")
			}
		})
		if err := s.startMenuBar(); err != nil {
			// 菜单栏起不来时退回普通窗口 app：关窗就退出
			fmt.Fprintln(os.Stderr, i18n.T("菜单栏图标创建失败："), err)
			s.noMenuBar = true
		}
		if a := opts.Alerts; a != nil {
			s.alertTasks = task.NewRunner(post)
			s.runners = append(s.runners, s.alertTasks)
			s.notify = showNotification
			a.Board.OnChange(func() { post(s.refreshAlerts) }) // 用户忽略了某个命令：图标马上跟着变
			s.SetAlerts(a.Enabled)
		}
	})
	// 点失控进程的通知（包括上次运行留下的）：打开状态 tab 并定位
	mygo.App.OnNotificationClick(func(id string) {
		if pid, ok := notificationPID(id); ok && s != nil {
			s.openSuspect(pid)
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		if s != nil {
			s.quitting = true
			s.quitTools()
			s.close()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		if opts.MenuBar == nil || (s != nil && s.noMenuBar) {
			mygo.App.Quit()
		}
	})
	return mygo.App.Run()
}

// startMenuBar 建菜单栏图标和面板（面板一开始隐藏，点图标弹出 / 收起）。
func (s *Shell) startMenuBar() error {
	mb := s.opts.MenuBar
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "vole", Icon: mb.Icon, IconIsTemplate: true, ToolTip: s.opts.Name})
	if err != nil {
		return err
	}
	s.tray = tray
	panel := mb.Panel(s)
	height := panel.Height()
	var fly *mygo.Window
	fly = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: tray, Placement: mygo.PlacementBottom, Gap: 4,
		Width: mb.Width, Height: height, Focusable: true, Shadow: true, CornerRadius: 14, Hidden: true,
		Content: ui.View(func(c *ui.Context) {
			panel.View(c)
			// 内容变了（比如确认没有电池、读到了清理记录）就跟着改高度。不在绘制中途改窗口，排到下一轮；
			// 只在高度不一致时才排，改完就一致了，不会反复触发。SetSize 会按图标位置重新摆。
			if panel.Height() != height {
				fly.Update(func() {
					if h := panel.Height(); h != height {
						height = h
						fly.SetSize(mb.Width, h)
					}
				})
			}
		}),
	})
	r := task.NewRunner(func(fn func()) { fly.Update(fn) })
	s.runners = append(s.runners, r)
	panel.Init(r)
	s.fly = fly
	s.useDispatchIfEmpty(fly.Update) // 开机自启时没有主窗口，后台结果借面板排到主线程
	fly.OnShow(panel.Show)
	fly.OnHide(panel.Hide)
	// 点面板外面、按 Esc 时系统会关面板：改成隐藏，下次点图标还用同一个
	fly.OnClose(func(e *mygo.CloseEvent) {
		if s.quitting {
			return
		}
		e.PreventDefault()
		fly.Hide()
	})
	tray.OnClick(func() {
		if fly.IsVisible() {
			fly.Hide()
		} else {
			s.showPanel()
		}
	})
	if mb.Readout != nil {
		r := task.NewRunner(s.post)
		s.runners = append(s.runners, r)
		s.readout = mb.Readout(s.setReadoutIcon)
		s.readout.Init(r)
		items := []string(nil)
		if mb.ReadoutItems != nil {
			items = mb.ReadoutItems()
		}
		s.readout.SetItems(items)
	}
	return nil
}

// setReadoutIcon 收下读数图片并更新菜单栏图标；png 为空表示清空读数。
func (s *Shell) setReadoutIcon(png []byte) error {
	s.readoutIcon = png
	if !s.alerting {
		s.applyIcon()
	}
	return nil
}

// SetMenuBar 更新菜单栏常驻读数段位（设置面板回调）。
func (s *Shell) SetMenuBar(items []string) {
	if s.readout != nil {
		s.readout.SetItems(items)
	}
}

// trayIcon 按优先级选菜单栏图标：失控提醒 > 读数图片 > 基础图标。
func trayIcon(alerting bool, alertIcon, readoutIcon, base []byte) ([]byte, bool) {
	if alerting && len(alertIcon) > 0 {
		return alertIcon, false
	}
	if len(readoutIcon) > 0 {
		return readoutIcon, true
	}
	return base, true
}

// applyIcon 把当前该显示的图标设到 tray 上。
func (s *Shell) applyIcon() {
	if s.tray == nil || s.opts.MenuBar == nil {
		return
	}
	var alertIcon []byte
	if s.opts.Alerts != nil {
		alertIcon = s.opts.Alerts.Icon
	}
	png, template := trayIcon(s.alerting, alertIcon, s.readoutIcon, s.opts.MenuBar.Icon)
	_ = s.tray.SetIcon(png, template)
}

// showPanel 弹出面板。弹出前先按菜单栏图标「现在」的位置重新摆一次：
// mygo 的面板只在创建时按 tray.Bounds() 定一次位置，Show 不会重新定位，没有父窗口也不会因为父窗口移动而重排
// （mygo internal/darwin/window.go 的 PlaceFlyout 只在创建、SetAnchor、SetSize 时调）。Vole 启动时就建好面板，
// 那时图标可能被刘海挡住（Bounds 不对），用户之后按住 ⌘ 拖动图标换位置也一样，面板就会弹在别处（作者实测在左下角）。
// SetAnchor 对挂在图标上的面板会忽略传入的矩形、重新取 tray.Bounds()，这里只借它触发重新定位。
// 图标真被刘海完全挡住时 Bounds 宽高为 0，mygo 会把面板放到主屏中央。以后可以给 mygo 报：Show 时应重新定位。
func (s *Shell) showPanel() {
	s.fly.SetAnchor(mygo.Rectangle{})
	s.fly.Show()
}

// post 把后台结果异步排到主线程：交给当前主窗口（顺带重画）；窗口关了就交给菜单栏面板。
// 绝不能阻塞调用它的后台 goroutine：退出时 Runner.Close 正在主线程等这些 goroutine，阻塞会互锁。
func (s *Shell) post(fn func()) {
	s.dispMu.Lock()
	d := s.dispatch
	s.dispMu.Unlock()
	if d != nil {
		d(fn)
		return
	}
	s.mainThread(fn) // 还没有任何窗口（启动瞬间；此时主线程不在等 Runner）
}

// setDispatch 换后台结果的派发目标（窗口的 Update 不会阻塞，销毁后调用也安全）。
func (s *Shell) setDispatch(fn func(func())) {
	s.dispMu.Lock()
	s.dispatch = fn
	s.dispMu.Unlock()
}

// useDispatchIfEmpty 只在还没有派发目标时设置（启动时先建好的是哪个窗口就用哪个）。
func (s *Shell) useDispatchIfEmpty(fn func(func())) {
	s.dispMu.Lock()
	if s.dispatch == nil {
		s.dispatch = fn
	}
	s.dispMu.Unlock()
}

// markHidden 记录主窗口已关闭：当前模块停掉只在可见时才跑的东西，设置面板一并关掉。
// 窗口本身的销毁由关闭流程完成（OnClose 不拦默认行为）。
func (s *Shell) markHidden() {
	if !s.visible {
		return
	}
	s.visible = false
	s.settingsOpen = false
	s.closeTools()
	s.opts.Modules[s.active].OnDeactivate()
}

// ensureWindow 返回主窗口，没有就按上次的位置和大小重建。
// 应用没起来（测试里用 NewShell 只画界面）时没有原生窗口，返回 nil。
func (s *Shell) ensureWindow() *mygo.Window {
	if !mygo.App.IsReady() {
		return nil
	}
	if s.win != nil && !s.win.IsDestroyed() {
		return s.win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: s.opts.Name, Width: 1200, Height: 780, MinWidth: 900, MinHeight: 600,
		StateKey:             mainWindowStateKey,
		Content:              ui.View(func(c *ui.Context) { s.View(c) }),
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 20},
		BackgroundColor:      "#2a1e1a",
	})
	if s.opts.MenuBar != nil {
		win.OnClose(func(e *mygo.CloseEvent) {
			if s.quitting || s.noMenuBar {
				return // 退出中、或没有菜单栏可以退：让窗口照常关闭，由 OnWindowAllClosed 退出
			}
			s.markHidden()
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		})
	}
	win.OnClosed(func() {
		s.win = nil
		if s.fly != nil {
			s.setDispatch(s.fly.Update)
		}
		// 没有面板时沿用这个已销毁窗口的 Update：它只把函数排到主线程，不碰原生窗口。
	})
	s.win = win
	s.setDispatch(win.Update) // 新窗口在，后台结果随它重画
	return win
}

// ShowMain 显示主窗口（关了就重新建出来，恢复 Dock 图标），tab 非空时切过去。面板会先收起。
func (s *Shell) ShowMain(tab string) {
	s.closeTools()
	if s.quitting || !mygo.App.IsReady() {
		return // 退出中不再建窗；测试里没有原生窗口，只画界面
	}
	if s.fly != nil && s.fly.IsVisible() {
		s.fly.Hide()
	}
	target := s.active
	for i, m := range s.opts.Modules {
		if m.ID() == tab {
			target = i
		}
	}
	if !s.visible {
		s.visible = true
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		s.active = target
		s.opts.Modules[s.active].OnActivate()
	} else if target != s.active {
		s.switchTo(target, s.opts.Modules[target])
	}
	win := s.ensureWindow()
	win.Show()
	mygo.App.Focus()
	win.Invalidate()
}

// OpenSettings 打开设置面板：主窗口关了就重新建出来（面板画在主窗口里）。
func (s *Shell) OpenSettings() {
	s.closeTools()
	if s.settings == nil || s.quitting {
		return
	}
	s.ShowMain("")
	s.settings.Open()
	s.settingsOpen = true
	if s.win != nil {
		s.win.Invalidate()
	}
}

// mygoLanguages 是 mygo 自己的文字（菜单栏的菜单项、原生控件）可用的语言，第一个是回退语言。
// mygo 只带简体中文译文（见上面的 locales/zh-Hans 导入），没有韩语译文。
var mygoLanguages = []string{"en", "zh-Hans"}

// mygoLocale 把 Vole 的界面语言换成 mygo 的语言标记；韩语没有译文，用英文。
func mygoLocale(l i18n.Lang) string {
	if l == i18n.ZH {
		return "zh-Hans"
	}
	return "en"
}

// appMenu 是应用菜单：在系统默认的「关于、服务、隐藏、退出」之间加「设置… ⌘,」；其余菜单照 mygo 的默认。
func appMenu(openSettings func()) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			mygo.Separator(),
			{Label: i18n.T("设置…"), Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) { openSettings() }},
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	})
}

// Quit 退出 Vole（面板里的「退出」）。
func (s *Shell) Quit() { mygo.App.Quit() }

// Redraw 请求重画主窗口和菜单栏面板（Tools 后台任务完成后调用）。
func (s *Shell) Redraw() { s.post(func() { s.redraw() }) }

// closeTools 关掉 Logo 菜单和弹层（没装 Tools 时无操作）。
func (s *Shell) closeTools() {
	if s.tools != nil {
		s.tools.Close()
	}
}

// quitTools 退出前让 Tools 收尾。
func (s *Shell) quitTools() {
	if s.tools != nil {
		s.tools.OnQuit()
	}
}

// View 画整个窗口：主题背景 + 顶栏 + 当前模块。
func (s *Shell) View(c *ui.Context) {
	if s == nil || len(s.opts.Modules) == 0 {
		return
	}
	m := s.opts.Modules[s.active]
	t := m.Theme()
	theme := *c.Theme()
	theme.Dark, theme.Text, theme.TextMuted, theme.Accent = true, t.Text, t.Muted, t.Accent
	// 提示框（Tooltip）用 Inverse 做底、InverseText 做字；不设时分别取 Text 和 Background。
	// 只改 Text 不改 Background 时，系统浅色外观下就成了浅底白字，所以这里成套设成深色主题。
	theme.Background = t.BgBottom
	theme.Inverse, theme.InverseText = ui.Hex("#2b2724"), t.Text
	c.SetTheme(&theme)

	ui.Column(c).Fill().TextColor(t.Text).FontSize(kit.TextBody).
		LinearGradient(ui.LinearGradient{From: t.BgTop, To: t.BgBottom, Angle: 180, End: 0.7, Oklab: true}).
		Children(func() {
			// 模块要求整页显示时（如清理的结果页）不画顶栏，整个窗口交给模块
			if fp, ok := m.(module.FullPage); !ok || !fp.FullPage() {
				s.topBar(c, t)
			}
			// 每个模块用自己的 key，切 tab 时各自的控件状态（滚动位置等）互不干扰
			ui.Box(c.Key("module-" + m.ID())).Grow(1).FillWidth().MinHeight(0).Children(func() { m.View(c) })
			if s.tools != nil {
				s.tools.View(c, s.logoEl) // 打开时盖在整个窗口上
			}
			if s.settings != nil {
				s.settings.View(c, &s.settingsOpen) // 打开时盖在整个窗口上
			}
		})
}

// topBar 是可拖动窗口的顶栏：居中胶囊 tab 条 + 右上版本标签。
func (s *Shell) topBar(c *ui.Context, t kit.Theme) {
	// 拖动区铺满顶栏；tab 条和版本标签用 Attach/Absolute 叠在它上面，才能接到点击
	ui.Box(c.Key("topbar")).FillWidth().Height(kit.TopBarH).Shrink(0).Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).DragWindow()
		ui.Row(c.Key("tabs")).Attach(ui.AnchorTop, ui.AnchorTop).Top(35).Height(kit.TabH + 8).Padding(4).Gap(2).Radius(kit.TabH/2 + 4).Background(t.TabBar).Children(func() {
			if s.tools != nil {
				s.logoEl = logoButton(c, s.tools.Toggle)
			} else {
				logo(c)
			}
			for i, m := range s.opts.Modules {
				tab := ui.ButtonBase(c.Key("tab-"+m.ID())).Label(m.Title()).Height(kit.TabH).Padding(0, 18).Radius(kit.TabH / 2).FontSize(kit.TextBody).TextColor(t.Muted)
				if i == s.active {
					tab.Background(ui.Hex("#ffffff")).TextColor(ui.Hex("#111111"))
				} else if tab.Hovered() {
					tab.TextColor(t.Text)
				}
				tab.Children(func() { ui.Text(c, m.Title()).FontWeight(kit.WeightSemibold).SingleLine() })
				if i != s.active {
					idx, mod := i, m
					tab.OnClick(func() { s.switchTo(idx, mod) })
				}
			}
		})
		ui.Row(c.Key("version")).Absolute().Top(41).Right(kit.Gutter).Height(26).Padding(0, 10).Gap(6).Radius(13).Background(t.Surface).Children(func() {
			kit.Dot(c, t.OK, 6)
			ui.Text(c, s.opts.Name+" "+s.opts.Version).Font(kit.Mono).FontSize(kit.TextCaption).TextColor(t.Muted).SingleLine()
		})
	})
}

// logoPNG 是从 app 图标（resources/icon.png）裁出的圆形田鼠头像，160px，透明圆外。
//
//go:embed logo.png
var logoPNG []byte

// logoBitmap 启动时解码一次；图是编译期嵌入的，解码失败只可能是文件坏了，直接 panic 暴露。
var logoBitmap = func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(logoPNG)
	if err != nil {
		panic(i18n.T("shell: logo.png 解码失败: ") + err.Error())
	}
	return b
}()

// logo 是 tab 条最左侧的圆：和 app 图标同一只田鼠。
func logo(c *ui.Context) {
	// 右侧留白：选中态的白色胶囊紧贴第一个 tab 时，不至于和 logo 挤在一起
	ui.Image(c, logoBitmap).Size(kit.TabH, kit.TabH).Shrink(0).Radius(kit.TabH / 2).MarginEnd(10)
}

// logoButton 是可点击的 Logo：有 Tools 时用它打开 Logo 菜单。
func logoButton(c *ui.Context, onClick func()) ui.Element {
	b := ui.ButtonBase(c.Key("logo")).Label(i18n.T("菜单")).Size(kit.TabH, kit.TabH).Shrink(0).Radius(kit.TabH / 2).MarginEnd(10).OnClick(onClick)
	if b.Hovered() {
		b.Background(ui.RGBA(255, 255, 255, 0.10))
	}
	b.Children(func() { ui.Image(c, logoBitmap).Size(kit.TabH, kit.TabH).Radius(kit.TabH / 2) })
	return b
}
