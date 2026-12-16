package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"vole/internal/kit"
	"vole/internal/module"
)

func TestPostWithoutWindowRunsOnMainThread(t *testing.T) {
	calls := 0
	s := &Shell{mainThread: func(fn func()) { calls++; fn() }}
	ran := false
	s.post(func() { ran = true })
	if calls != 1 || !ran {
		t.Fatalf("没有主窗口时应交给 mainThread 执行：calls=%d ran=%v", calls, ran)
	}
}

type spyModule struct {
	id          string
	deactivated int
}

func (m *spyModule) ID() string         { return m.id }
func (m *spyModule) Title() string      { return m.id }
func (m *spyModule) Theme() kit.Theme   { return kit.Ocean() }
func (m *spyModule) Init(module.Host)   {}
func (m *spyModule) OnActivate()        {}
func (m *spyModule) OnDeactivate()      { m.deactivated++ }
func (m *spyModule) View(c *ui.Context) {}

func TestMarkHiddenStopsModuleAndClosesSettings(t *testing.T) {
	m := &spyModule{id: "clean"}
	s := &Shell{opts: Options{Modules: []module.Module{m}, DefaultID: "clean"}, visible: true, settingsOpen: true}
	if got := s.active; got != 0 {
		t.Fatalf("active 默认应为 0，得到 %d", got)
	}
	s.markHidden()
	if s.visible || s.settingsOpen {
		t.Fatalf("关窗后应隐藏并关掉设置：visible=%v settingsOpen=%v", s.visible, s.settingsOpen)
	}
	if m.deactivated != 1 {
		t.Fatalf("应停一次当前模块，得到 %d", m.deactivated)
	}
	s.markHidden() // 已隐藏时再调不应重复停
	if m.deactivated != 1 {
		t.Fatalf("重复调用不应重复停模块，得到 %d", m.deactivated)
	}
}
