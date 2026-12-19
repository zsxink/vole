// SPDX-License-Identifier: GPL-3.0-only

package tools

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vole/internal/core/desktopicons"
	"vole/internal/core/doctor"
	"vole/internal/core/externaldisplay"
	"vole/internal/core/fan"
	"vole/internal/core/keepawake"
	"vole/internal/core/speedtest"
	corestatus "vole/internal/core/status"
	"vole/internal/core/sysenv"
	"vole/internal/i18n"
	"vole/internal/shell"
)

func skipUnlessChinese(t *testing.T) {
	if i18n.Current() != i18n.ZH {
		t.Skip("断言用中文原文")
	}
}

var _ shell.Controller = (*fakeController)(nil)

type fakeController struct {
	mu       sync.Mutex
	shows    []string
	settings int
	redraws  int
	quits    int
}

func (f *fakeController) ShowMain(tab string) {
	f.mu.Lock()
	f.shows = append(f.shows, tab)
	f.mu.Unlock()
}
func (f *fakeController) OpenSettings() {
	f.mu.Lock()
	f.settings++
	f.mu.Unlock()
}
func (f *fakeController) SetAlerts(bool)      {}
func (f *fakeController) SetMenuBar([]string) {}
func (f *fakeController) Redraw()             { f.mu.Lock(); f.redraws++; f.mu.Unlock() }
func (f *fakeController) Quit()               { f.mu.Lock(); f.quits++; f.mu.Unlock() }
func (f *fakeController) showCount() int      { f.mu.Lock(); defer f.mu.Unlock(); return len(f.shows) }
func (f *fakeController) lastShow() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.shows) == 0 {
		return "", false
	}
	return f.shows[len(f.shows)-1], true
}
func (f *fakeController) settingsCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.settings }

type fakeDesktop struct {
	mu       sync.Mutex
	hidden   bool
	writeErr error
	sets     []bool
}

func (f *fakeDesktop) runner() desktopicons.Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(args) >= 2 && args[0] == "read" {
			if f.hidden {
				return []byte("1\n"), nil
			}
			return nil, errors.New("not found")
		}
		if len(args) >= 3 && args[0] == "write" {
			if f.writeErr != nil {
				return nil, f.writeErr
			}
			v := args[len(args)-1] == "true"
			if args[2] == "StandardHideDesktopIcons" {
				f.hidden = v
				f.sets = append(f.sets, v)
			}
			return nil, nil
		}
		return nil, nil
	}
}
func (f *fakeDesktop) snapshot() (bool, []bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hidden, append([]bool(nil), f.sets...)
}
func (f *fakeDesktop) setErr(err error) { f.mu.Lock(); f.writeErr = err; f.mu.Unlock() }

type fakeFan struct {
	mu       sync.Mutex
	mode     fan.Mode
	err      error
	setCalls []fan.Mode
}

func (f *fakeFan) Status(context.Context) fan.HelperStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fan.HelperStatus{State: fan.StateRunning, Mode: f.mode}
}
func (f *fakeFan) SetMode(_ context.Context, m fan.Mode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setCalls = append(f.setCalls, m)
	if f.err != nil {
		return f.err
	}
	f.mode = m
	return nil
}
func (f *fakeFan) NeedsInstall() bool { return false }
func (f *fakeFan) calls() []fan.Mode {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fan.Mode(nil), f.setCalls...)
}
func (f *fakeFan) setErr(err error) { f.mu.Lock(); f.err = err; f.mu.Unlock() }

type extCall struct {
	id      uint32
	enabled bool
}

type fakeExt struct {
	mu       sync.Mutex
	displays []externaldisplay.Display
	err      error
	calls    []extCall
}

func (f *fakeExt) configure(id uint32, enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, extCall{id, enabled})
	return nil
}
func (f *fakeExt) list() []externaldisplay.Display {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]externaldisplay.Display(nil), f.displays...)
}
func (f *fakeExt) snapshot() []extCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]extCall(nil), f.calls...)
}

type fakeSpeed struct {
	mu  sync.Mutex
	fn  func(ctx context.Context) ([]byte, error)
	err error
}

func (f *fakeSpeed) runner() speedtest.Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		f.mu.Lock()
		fn := f.fn
		err := f.err
		f.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if fn != nil {
			return fn(ctx)
		}
		return []byte(`{"dl_throughput":100000000,"ul_throughput":50000000,"base_rtt":12,"dl_responsiveness":200,"ul_responsiveness":100}`), nil
	}
}
func (f *fakeSpeed) setErr(err error) { f.mu.Lock(); f.err = err; f.mu.Unlock() }
func (f *fakeSpeed) setFn(fn func(ctx context.Context) ([]byte, error)) {
	f.mu.Lock()
	f.fn = fn
	f.mu.Unlock()
}

type cleanEnter struct {
	autoExit  time.Duration
	blockKeys bool
	onExit    func()
}

type fakeClean struct {
	mu       sync.Mutex
	trusted  bool
	active   bool
	enters   []cleanEnter
	exits    int
	openSets int
	enterErr error
}

func (f *fakeClean) Trusted() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.trusted }
func (f *fakeClean) OpenAccessibilitySettings() {
	f.mu.Lock()
	f.openSets++
	f.mu.Unlock()
}
func (f *fakeClean) Enter(d time.Duration, blockKeys bool, onExit func()) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enters = append(f.enters, cleanEnter{d, blockKeys, onExit})
	if f.enterErr != nil {
		return false, f.enterErr
	}
	f.active = true
	return blockKeys, nil
}
func (f *fakeClean) Exit()             { f.mu.Lock(); f.active = false; f.exits++; f.mu.Unlock() }
func (f *fakeClean) Active() bool      { f.mu.Lock(); defer f.mu.Unlock(); return f.active }
func (f *fakeClean) setTrusted(v bool) { f.mu.Lock(); f.trusted = v; f.mu.Unlock() }
func (f *fakeClean) setActive(v bool)  { f.mu.Lock(); f.active = v; f.mu.Unlock() }
func (f *fakeClean) enterCalls() []cleanEnter {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cleanEnter(nil), f.enters...)
}
func (f *fakeClean) exitCount() int    { f.mu.Lock(); defer f.mu.Unlock(); return f.exits }
func (f *fakeClean) openSetCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.openSets }

type fakeSnapshot struct {
	mu    sync.Mutex
	fn    func(ctx context.Context) (corestatus.Snapshot, error)
	calls int
}

func defaultSnap() corestatus.Snapshot {
	return corestatus.Snapshot{
		Net: []corestatus.Iface{{Name: "en0", IP: "192.168.1.2", Rate: corestatus.Rate{In: 1024 * 1024, Out: 512 * 1024}}},
	}
}
func (f *fakeSnapshot) get(ctx context.Context) (corestatus.Snapshot, error) {
	f.mu.Lock()
	fn := f.fn
	f.calls++
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return defaultSnap(), nil
}
func (f *fakeSnapshot) setFn(fn func(ctx context.Context) (corestatus.Snapshot, error)) {
	f.mu.Lock()
	f.fn = fn
	f.mu.Unlock()
}

type fakeDoctor struct {
	mu    sync.Mutex
	fn    func(ctx context.Context) doctor.Input
	calls int
}

func defaultDoctorInput() doctor.Input {
	return doctor.Input{
		Version: "0.3.0",
		Now:     time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
		Snapshot: corestatus.Snapshot{
			Host: "test-mac", OS: "macOS 15", Model: "MacBook Pro", Chip: "Apple M5",
			Disks: []corestatus.Disk{{Mount: "/", Used: 95, Total: 100, UsedPercent: 95}},
		},
		HasSnapshot: true,
		FDA:         sysenv.AccessGranted,
		LogDir:      "/tmp/logs",
		LogWritable: true,
		Language:    "zh",
		SIP:         "已启用",
		FileVault:   "已关闭",
	}
}
func (f *fakeDoctor) get(ctx context.Context) doctor.Input {
	f.mu.Lock()
	fn := f.fn
	f.calls++
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return defaultDoctorInput()
}
func (f *fakeDoctor) setFn(fn func(ctx context.Context) doctor.Input) {
	f.mu.Lock()
	f.fn = fn
	f.mu.Unlock()
}
func (f *fakeDoctor) callCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

type env struct {
	t       *testing.T
	tools   *Tools
	ctl     *fakeController
	now     time.Time
	keep    *keepawake.Controller
	desktop *fakeDesktop
	fan     *fakeFan
	ext     *fakeExt
	speed   *fakeSpeed
	clean   *fakeClean
	snap    *fakeSnapshot
	doc     *fakeDoctor

	mu      sync.Mutex
	queue   []func()
	notifs  []notif
	notifCh chan struct{}
	copied  string
	openLog int
	openAI  int
	openFDA int
	about   int

	tt *ui.Tester
}

type notif struct{ id, title, body string }

func newEnv(t *testing.T) *env {
	t.Helper()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	e := &env{
		t: t, now: now, ctl: &fakeController{}, desktop: &fakeDesktop{}, fan: &fakeFan{mode: fan.ModeAuto},
		speed: &fakeSpeed{}, clean: &fakeClean{}, snap: &fakeSnapshot{}, doc: &fakeDoctor{},
		notifCh: make(chan struct{}, 16),
	}
	e.ext = &fakeExt{displays: []externaldisplay.Display{{ID: 7, Internal: false}}}
	ext := externaldisplay.New(externaldisplay.Options{
		Configure: e.ext.configure, List: e.ext.list,
		StatePath: filepath.Join(t.TempDir(), "ext.json"),
	})
	dc := desktopicons.New(e.desktop.runner())
	sp := speedtest.New(e.speed.runner())
	ka := keepawake.New(keepawake.Options{
		Keep:      func(display bool, reason string) func() { return func() {} },
		Now:       func() time.Time { return e.now },
		AfterFunc: func(d time.Duration, fn func()) func() { return func() {} },
	})
	e.keep = ka
	e.tools = New(Options{
		Version:         "0.3.0",
		Controller:      e.ctl,
		KeepAwake:       ka,
		DesktopIcons:    dc,
		ExternalDisplay: ext,
		SpeedTest:       sp,
		Fan:             e.fan,
		Snapshot:        e.snap.get,
		DoctorInput:     e.doc.get,
		OpenAI:          func() { e.mu.Lock(); e.openAI++; e.mu.Unlock() },
		OpenLog:         func() { e.mu.Lock(); e.openLog++; e.mu.Unlock() },
		OpenFDA:         func() { e.mu.Lock(); e.openFDA++; e.mu.Unlock() },
		Notify: func(id, title, body string) {
			e.mu.Lock()
			e.notifs = append(e.notifs, notif{id, title, body})
			e.mu.Unlock()
			select {
			case e.notifCh <- struct{}{}:
			default:
			}
		},
		CleanScreen: e.clean,
		RunOnMain:   e.enqueue,
		Copy: func(s string) {
			e.mu.Lock()
			e.copied = s
			e.mu.Unlock()
		},
		About: func() { e.mu.Lock(); e.about++; e.mu.Unlock() },
	})
	e.tt = ui.NewTester(e.view, 1200, 780)
	e.tt.Frame()
	return e
}

func (e *env) view(c *ui.Context) {
	anchor := ui.ButtonBase(c.Key("logo")).Label(i18n.T("菜单")).Size(40, 40).OnClick(e.tools.Toggle)
	anchor.Children(func() { ui.Text(c, "L") })
	e.tools.View(c, anchor)
}

func (e *env) enqueue(fn func()) {
	e.mu.Lock()
	e.queue = append(e.queue, fn)
	e.mu.Unlock()
}

func (e *env) drain() int {
	n := 0
	for {
		e.mu.Lock()
		if len(e.queue) == 0 {
			e.mu.Unlock()
			return n
		}
		fn := e.queue[0]
		e.queue = e.queue[1:]
		e.mu.Unlock()
		fn()
		n++
	}
}

func (e *env) settle() {
	e.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	idle := 0
	for time.Now().Before(deadline) {
		n := e.drain()
		e.tt.Frame()
		if n == 0 {
			idle++
			if idle >= 4 {
				return
			}
		} else {
			idle = 0
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (e *env) waitFor(desc string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.drain()
		e.tt.Frame()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("等待超时：%s；texts=%q", desc, e.tt.Texts())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (e *env) click(label string) {
	e.t.Helper()
	e.tt.Frame()
	if err := e.tt.Click(label); err != nil {
		e.t.Fatalf("点击 %q 失败：%v；texts=%q", label, err, e.tt.Texts())
	}
	e.tt.Frame()
}

func (e *env) openMenu() {
	e.t.Helper()
	e.tt.Frame()
	e.click(i18n.T("菜单"))
	e.settle()
}

func (e *env) notifBodies() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, n := range e.notifs {
		out = append(out, n.body)
	}
	return out
}

func (e *env) lastNotif() (notif, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.notifs) == 0 {
		return notif{}, false
	}
	return e.notifs[len(e.notifs)-1], true
}

func (e *env) notifCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.notifs)
}

func (e *env) waitNotif(desc string) notif {
	e.t.Helper()
	before := e.notifCount()
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.drain()
		e.tt.Frame()
		if e.notifCount() > before {
			n, _ := e.lastNotif()
			return n
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("等待通知超时：%s；texts=%q", desc, e.tt.Texts())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestMenuItems(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	if e.tt.HasText("保持常亮") {
		t.Fatal("菜单没打开时不该显示菜单项")
	}
	e.openMenu()
	for _, item := range []string{"保持常亮", "清洁屏幕", "关闭外屏", "风扇降温", "隐藏桌面", "网络与测速", "AI 工具清理", "运行诊断", "设置", "关于 Vole"} {
		if !e.tt.HasText(item) {
			t.Fatalf("菜单缺少 %q；texts=%q", item, e.tt.Texts())
		}
	}
	if e.tt.HasText("检查更新") {
		t.Fatal("不应出现「检查更新」")
	}
	// 点菜单外区域关闭
	e.tt.ClickAt(1100, 700)
	e.tt.Frame()
	if e.tools.open {
		t.Fatal("点菜单外应关闭菜单")
	}
	if e.tt.HasText("保持常亮") {
		t.Fatal("关闭后不该再画菜单")
	}
}

func TestKeepAwakeSubmenu(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.click("保持常亮")
	e.settle()
	if !e.tt.HasText("仅保持屏幕") || !e.tt.HasText("仅保持任务") || !e.tt.HasText("直到手动关闭") {
		t.Fatalf("保持常亮二级菜单没出来：%q", e.tt.Texts())
	}
	e.click("1 小时")
	e.settle()
	st := e.keep.State()
	if !st.Active || st.Mode != keepawake.ModeDisplay {
		t.Fatalf("选 1 小时后应激活仅保持屏幕：%+v", st)
	}
	if !st.Until.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("Until 应为 now+1h，得到 %v", st.Until)
	}
	// 重开菜单应显示「常亮已开启」
	e.openMenu()
	if !e.tt.HasText("常亮已开启") {
		t.Fatalf("菜单应显示常亮已开启：%q", e.tt.Texts())
	}
	e.click("保持常亮")
	e.settle()
	e.click("停止常亮")
	e.settle()
	if e.keep.State().Active {
		t.Fatal("点停止常亮后应停止")
	}
	// 选仅保持任务 + 30 分钟
	e.openMenu()
	e.click("保持常亮")
	e.settle()
	e.click("仅保持任务")
	e.tt.Frame()
	e.click("30 分钟")
	e.settle()
	st = e.keep.State()
	if !st.Active || st.Mode != keepawake.ModeTask {
		t.Fatalf("应激活仅保持任务：%+v", st)
	}
	if !st.Until.Equal(e.now.Add(30 * time.Minute)) {
		t.Fatalf("Until 应为 now+30m，得到 %v", st.Until)
	}
}

func TestDesktopToggle(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.click("隐藏桌面")
	n := e.waitNotif("隐藏桌面")
	if n.body != "桌面已隐藏，文件都还在" {
		t.Fatalf("通知文案不对：%+v", n)
	}
	hidden, sets := e.desktop.snapshot()
	if !hidden || len(sets) == 0 || !sets[len(sets)-1] {
		t.Fatalf("应写入隐藏：hidden=%v sets=%v", hidden, sets)
	}
	e.settle()
	if !e.tt.HasText("桌面已隐藏") {
		t.Fatalf("菜单行应显示桌面已隐藏：%q", e.tt.Texts())
	}
	e.click("隐藏桌面")
	n = e.waitNotif("显示桌面")
	if n.body != "桌面已重新显示" {
		t.Fatalf("通知文案不对：%+v", n)
	}
	hidden, sets = e.desktop.snapshot()
	if hidden || sets[len(sets)-1] {
		t.Fatalf("应写入显示：hidden=%v sets=%v", hidden, sets)
	}
	// 失败通知
	e.desktop.setErr(errors.New("defaults failed"))
	e.settle()
	e.click("隐藏桌面")
	n = e.waitNotif("隐藏桌面失败")
	if n.body != "没能切换桌面显示，可以到系统设置的桌面与程序坞里切换" {
		t.Fatalf("失败通知文案不对：%+v", n)
	}
}

func TestFanToggle(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.settle()
	e.click("风扇降温")
	e.waitFor("风扇切到降温", func() bool { return len(e.fan.calls()) == 1 })
	if got := e.fan.calls(); got[0] != fan.ModeCool {
		t.Fatalf("应切到降温，得到 %v", got)
	}
	e.settle()
	if !e.tt.HasText("正在降温") {
		t.Fatalf("菜单行应显示正在降温：%q", e.tt.Texts())
	}
	e.click("风扇降温")
	e.waitFor("风扇切回自动", func() bool { return len(e.fan.calls()) == 2 })
	if got := e.fan.calls(); got[1] != fan.ModeAuto {
		t.Fatalf("应切回自动，得到 %v", got)
	}
	e.settle()
	if e.tt.HasText("正在降温") {
		t.Fatalf("切回自动后不该显示正在降温：%q", e.tt.Texts())
	}
	// 失败通知
	e.fan.setErr(fan.ErrSMC)
	e.click("风扇降温")
	n := e.waitNotif("风扇失败")
	if n.body != "写入风扇控制失败" {
		t.Fatalf("失败通知不对：%+v", n)
	}
}

func TestExternalDisplayToggle(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.click("关闭外屏")
	e.waitFor("外屏关闭", func() bool { return len(e.ext.snapshot()) == 1 })
	if c := e.ext.snapshot()[0]; c.id != 7 || c.enabled {
		t.Fatalf("应关闭外屏 7：%+v", c)
	}
	e.settle()
	if !e.tt.HasText("外屏已关闭") {
		t.Fatalf("菜单行应显示外屏已关闭：%q", e.tt.Texts())
	}
	e.click("关闭外屏")
	e.waitFor("外屏恢复", func() bool { return len(e.ext.snapshot()) == 2 })
	if c := e.ext.snapshot()[1]; c.id != 7 || !c.enabled {
		t.Fatalf("应恢复外屏 7：%+v", c)
	}
	e.settle()
	if e.tt.HasText("外屏已关闭") {
		t.Fatalf("恢复后不该显示外屏已关闭：%q", e.tt.Texts())
	}

	// 没有外接显示器：置灰，点击不调用
	e2 := newEnv(t)
	e2.ext.mu.Lock()
	e2.ext.displays = []externaldisplay.Display{{ID: 1, Internal: true}}
	e2.ext.mu.Unlock()
	e2.openMenu()
	if !e2.tt.HasText("没有连接外接显示器") {
		t.Fatalf("无外屏应显示提示：%q", e2.tt.Texts())
	}
	_ = e2.tt.Click("关闭外屏")
	e2.tt.Frame()
	e2.settle()
	if len(e2.ext.snapshot()) != 0 {
		t.Fatalf("无外屏时不该调用 Configure：%+v", e2.ext.snapshot())
	}
}

func TestCleanScreenFlow(t *testing.T) {
	skipUnlessChinese(t)
	// 未授权：弹说明，点暂时跳过以不拦键进入
	e := newEnv(t)
	e.clean.setTrusted(false)
	e.openMenu()
	e.click("清洁屏幕")
	e.settle()
	for _, item := range []string{"1 分钟", "2 分钟", "5 分钟", "手动退出"} {
		if !e.tt.HasText(item) {
			t.Fatalf("清洁屏幕二级菜单缺少 %q：%q", item, e.tt.Texts())
		}
	}
	e.click("1 分钟")
	e.settle()
	if e.ctl.showCount() == 0 {
		t.Fatal("未授权时应打开主窗口显示说明")
	}
	if !e.tt.HasText("清洁屏幕需要辅助功能权限") || !e.tt.HasText("暂时跳过") || !e.tt.HasText("打开系统设置") {
		t.Fatalf("应显示辅助功能说明弹层：%q", e.tt.Texts())
	}
	if len(e.clean.enterCalls()) != 0 {
		t.Fatal("未授权时不应直接进入")
	}
	e.click("暂时跳过")
	e.settle()
	calls := e.clean.enterCalls()
	if len(calls) != 1 || calls[0].autoExit != time.Minute || calls[0].blockKeys {
		t.Fatalf("暂时跳过应以不拦键进入 1 分钟：%+v", calls)
	}
	// 打开系统设置
	e2 := newEnv(t)
	e2.clean.setTrusted(false)
	e2.openMenu()
	e2.click("清洁屏幕")
	e2.settle()
	e2.click("2 分钟")
	e2.settle()
	e2.click("打开系统设置")
	e2.settle()
	if e2.clean.openSetCount() != 1 {
		t.Fatal("应打开辅助功能设置")
	}
	if len(e2.clean.enterCalls()) != 0 {
		t.Fatal("打开系统设置不应进入清洁屏幕")
	}

	// 已授权：直接以拦键进入
	e3 := newEnv(t)
	e3.clean.setTrusted(true)
	e3.openMenu()
	e3.click("清洁屏幕")
	e3.settle()
	e3.click("2 分钟")
	e3.settle()
	calls = e3.clean.enterCalls()
	if len(calls) != 1 || calls[0].autoExit != 2*time.Minute || !calls[0].blockKeys {
		t.Fatalf("已授权应直接拦键进入 2 分钟：%+v", calls)
	}
	// Close 退出激活中的清洁屏幕
	e3.tools.Close()
	if e3.clean.exitCount() != 1 || e3.clean.Active() {
		t.Fatalf("Close 应退出清洁屏幕：exits=%d active=%v", e3.clean.exitCount(), e3.clean.Active())
	}
}

func TestIfaceKind(t *testing.T) {
	skipUnlessChinese(t)
	ports := map[string]string{
		"en0": "Wi-Fi",
		"en4": "Ethernet Adapter (en4)",
		"en1": "Thunderbolt 1",
		"en9": "Bluetooth PAN",
	}
	cases := []struct {
		name  string
		ports map[string]string
		want  string
	}{
		{"en0", ports, "Wi-Fi"},
		{"en4", ports, "以太网"},
		{"en1", ports, "以太网"},
		{"en9", ports, "其他"},
		{"en0", nil, "Wi-Fi"},
		{"en5", nil, "以太网"},
		{"utun3", nil, "VPN"},
		{"bridge0", nil, "以太网"},
		{"foo0", nil, "其他"},
	}
	for _, c := range cases {
		if got := ifaceKind(c.name, c.ports); got != c.want {
			t.Errorf("ifaceKind(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNetworkSpeedPanel(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.click("网络与测速")
	e.waitFor("网络快照加载", func() bool { return e.tt.HasText("192.168.1.2") })
	for _, item := range []string{"网络与测速", "网络", "en0", "Wi-Fi", "系统代理", "未启用", "开始测速"} {
		if !e.tt.HasText(item) {
			t.Fatalf("网络面板缺少 %q：%q", item, e.tt.Texts())
		}
	}
	e.click("开始测速")
	e.waitFor("测速完成", func() bool { return e.tt.HasText("800.0 Mbps") })
	for _, item := range []string{"下载", "上传", "延迟", "负载延迟", "800.0 Mbps", "400.0 Mbps", "12 ms", "450 ms"} {
		if !e.tt.HasText(item) {
			t.Fatalf("测速结果缺少 %q：%q", item, e.tt.Texts())
		}
	}

	// 失败
	e2 := newEnv(t)
	e2.speed.setErr(errors.New("network down"))
	e2.openMenu()
	e2.click("网络与测速")
	e2.waitFor("网络快照加载", func() bool { return e2.tt.HasText("开始测速") })
	e2.click("开始测速")
	e2.waitFor("测速失败", func() bool { return e2.tt.HasText("测速失败：") })
	if !e2.tt.HasText("network down") || !e2.tt.HasText("重试") {
		t.Fatalf("失败应显示错误和重试：%q", e2.tt.Texts())
	}

	// 关闭面板取消快照 context
	e3 := newEnv(t)
	started := make(chan struct{})
	canceled := make(chan struct{})
	e3.snap.setFn(func(ctx context.Context) (corestatus.Snapshot, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return corestatus.Snapshot{}, ctx.Err()
	})
	e3.openMenu()
	e3.click("网络与测速")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("快照请求没开始")
	}
	e3.tools.Close()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("关闭面板应取消快照 context")
	}
}

func TestDoctorPanel(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.click("运行诊断")
	e.waitFor("诊断加载", func() bool { return e.tt.HasText("启动磁盘空间不足") })
	for _, item := range []string{"系统诊断", "待处理项", "启动磁盘空间不足", "前往清理", "系统状态", "Vole 运行状态", "重新扫描", "复制报告", "显示操作日志"} {
		if !e.tt.HasText(item) {
			t.Fatalf("诊断面板缺少 %q：%q", item, e.tt.Texts())
		}
	}
	// 复制报告
	e.click("复制报告")
	e.settle()
	e.mu.Lock()
	copied := e.copied
	e.mu.Unlock()
	if !strings.Contains(copied, "# Vole Doctor Report") || !strings.Contains(copied, "启动磁盘空间不足") {
		t.Fatalf("复制的报告不对：%q", copied)
	}
	if !e.tt.HasText("已复制") {
		t.Fatalf("复制后应显示已复制：%q", e.tt.Texts())
	}
	// 显示操作日志
	e.click("显示操作日志")
	e.mu.Lock()
	logs := e.openLog
	e.mu.Unlock()
	if logs != 1 {
		t.Fatalf("应打开操作日志一次：%d", logs)
	}
	// 重新扫描
	before := e.doc.callCount()
	e.click("重新扫描")
	e.waitFor("重新扫描完成", func() bool { return e.doc.callCount() == before+1 && e.tt.HasText("启动磁盘空间不足") })
	// 前往清理
	e.click("前往清理")
	e.settle()
	tab, ok := e.ctl.lastShow()
	if !ok || tab != "clean" {
		t.Fatalf("前往清理应 ShowMain(\"clean\")：%v %v", ok, e.ctl.shows)
	}
}

func TestOtherMenuEntries(t *testing.T) {
	skipUnlessChinese(t)
	e := newEnv(t)
	e.openMenu()
	e.click("AI 工具清理")
	e.settle()
	if e.openAI != 1 || e.tools.open {
		t.Fatalf("AI 工具清理应回调并关菜单：openAI=%d open=%v", e.openAI, e.tools.open)
	}
	e.openMenu()
	e.click("设置")
	e.settle()
	if e.ctl.settingsCount() != 1 {
		t.Fatalf("设置应调 OpenSettings：%d", e.ctl.settingsCount())
	}
	e.openMenu()
	e.click("关于 Vole")
	e.settle()
	if e.about != 1 {
		t.Fatalf("关于应回调：%d", e.about)
	}
}
