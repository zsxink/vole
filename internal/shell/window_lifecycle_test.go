package shell

import "testing"

func TestPostWithoutWindowRunsOnMainThread(t *testing.T) {
	calls := 0
	s := &Shell{mainThread: func(fn func()) { calls++; fn() }}
	ran := false
	s.post(func() { ran = true })
	if calls != 1 || !ran {
		t.Fatalf("没有主窗口时应交给 mainThread 执行：calls=%d ran=%v", calls, ran)
	}
}