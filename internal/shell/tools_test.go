package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"vole/internal/i18n"
	"vole/internal/module"
)

type fakeTools struct {
	open    bool
	toggles int
	closes  int
	quits   int
	views   int
}

func (f *fakeTools) Toggle() { f.toggles++; f.open = !f.open }
func (f *fakeTools) Close()  { f.closes++; f.open = false }
func (f *fakeTools) OnQuit() { f.quits++ }
func (f *fakeTools) View(c *ui.Context, _ ui.Element) {
	f.views++
	if f.open {
		ui.Text(c, "假工具菜单")
	}
}

type fakeToolsSettings struct{ opens int }

func (f *fakeToolsSettings) Open() { f.opens++ }
func (f *fakeToolsSettings) View(c *ui.Context, open *bool) {
	if *open {
		ui.Text(c, "假设置面板")
	}
}

func newToolsShell(t *testing.T) (*Shell, *fakeTools, *spyModule, *spyModule) {
	t.Helper()
	ft := &fakeTools{}
	m1 := &spyModule{id: "clean"}
	m2 := &spyModule{id: "status"}
	fs := &fakeToolsSettings{}
	s := newShell(Options{
		Name: "Vole", Version: "0.1.0",
		Modules: []module.Module{m1, m2}, DefaultID: "clean",
		Settings: func(Controller) Settings { return fs },
		Tools:    func(Controller) Tools { return ft },
	}, func(fn func()) { fn() })
	s.visible = true
	return s, ft, m1, m2
}

func TestToolsLogoMenuToggle(t *testing.T) {
	if i18n.Current() != i18n.ZH {
		t.Skip("断言用中文原文")
	}
	s, ft, _, _ := newToolsShell(t)
	tt := ui.NewTester(s.View, 1200, 780)
	tt.Frame()
	if tt.HasText("假工具菜单") {
		t.Fatal("启动时不该画工具菜单")
	}
	if err := tt.Click(i18n.T("菜单")); err != nil {
		t.Fatalf("点 Logo 失败：%v", err)
	}
	if ft.toggles != 1 || !ft.open {
		t.Fatalf("点 Logo 应 Toggle 一次：toggles=%d open=%v", ft.toggles, ft.open)
	}
	tt.Frame()
	if !tt.HasText("假工具菜单") {
		t.Fatalf("打开后应画工具菜单：%q", tt.Texts())
	}
}

func TestToolsCloseOnNavigation(t *testing.T) {
	if i18n.Current() != i18n.ZH {
		t.Skip("断言用中文原文")
	}
	s, ft, _, _ := newToolsShell(t)
	tt := ui.NewTester(s.View, 1200, 780)
	tt.Frame()
	// 切 tab 关菜单
	ft.open = true
	s.switchTo(1, s.opts.Modules[1])
	if ft.closes != 1 || ft.open {
		t.Fatalf("切 tab 应关菜单：closes=%d open=%v", ft.closes, ft.open)
	}
	// OpenSettings 关菜单（ShowMain 里一次，OpenSettings 再调一次也没问题）
	ft.open = true
	before := ft.closes
	s.OpenSettings()
	if ft.closes <= before || ft.open {
		t.Fatalf("打开设置应关菜单：closes=%d open=%v", ft.closes, ft.open)
	}
	// markHidden 关菜单
	ft.open = true
	before = ft.closes
	s.markHidden()
	if ft.closes <= before || ft.open {
		t.Fatalf("隐藏主窗口应关菜单：closes=%d open=%v", ft.closes, ft.open)
	}
	// 退出前 OnQuit
	s.quitTools()
	if ft.quits != 1 {
		t.Fatalf("退出应调 OnQuit 一次：%d", ft.quits)
	}
}
