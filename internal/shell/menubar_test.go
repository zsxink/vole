package shell

import (
	"testing"

	"vole/internal/task"
)

type stubReadout struct{ items []string }

func (s *stubReadout) Init(*task.Runner)       {}
func (s *stubReadout) SetItems(items []string) { s.items = items }

func TestTrayIcon(t *testing.T) {
	base, alert, readout := []byte("base"), []byte("alert"), []byte("readout")
	if got, tmpl := trayIcon(true, alert, readout, base); string(got) != "alert" || tmpl {
		t.Fatalf("alerting: %q template=%v", got, tmpl)
	}
	if got, tmpl := trayIcon(false, alert, readout, base); string(got) != "readout" || !tmpl {
		t.Fatalf("readout: %q template=%v", got, tmpl)
	}
	if got, tmpl := trayIcon(false, alert, nil, base); string(got) != "base" || !tmpl {
		t.Fatalf("base: %q template=%v", got, tmpl)
	}
}

func TestSetMenuBarForwards(t *testing.T) {
	r := &stubReadout{}
	s := &Shell{readout: r}
	s.SetMenuBar([]string{"cpu-usage"})
	if len(r.items) != 1 || r.items[0] != "cpu-usage" {
		t.Fatalf("items=%v", r.items)
	}
	// 没有 readout 时不应 panic
	(&Shell{}).SetMenuBar([]string{"mem"})
}
