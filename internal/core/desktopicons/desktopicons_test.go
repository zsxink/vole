// SPDX-License-Identifier: GPL-3.0-only

package desktopicons

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type call struct {
	name string
	args []string
}

func fakeRun(out string, err error, failOn string) (Runner, *[]call) {
	var calls []call
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		if failOn != "" && strings.Join(args, " ") == failOn {
			return nil, errors.New("boom")
		}
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	}, &calls
}

func TestHidden(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want bool
	}{
		{"1\n", true},
		{"true\n", true},
		{"0\n", false},
	} {
		run, _ := fakeRun(tc.out, nil, "")
		got, err := New(run).Hidden(context.Background())
		if err != nil || got != tc.want {
			t.Fatalf("out %q: got %v %v", tc.out, got, err)
		}
	}
	// 键不存在：defaults 退出非 0 → 视为未隐藏
	run, _ := fakeRun("", errors.New("exit status 1"), "")
	got, err := New(run).Hidden(context.Background())
	if err != nil || got {
		t.Fatalf("missing key: got %v %v", got, err)
	}
}

func TestSetHidden(t *testing.T) {
	run, calls := fakeRun("", nil, "")
	if err := New(run).SetHidden(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/usr/bin/defaults write com.apple.WindowManager StandardHideDesktopIcons -bool true",
		"/usr/bin/defaults write com.apple.WindowManager StandardHideWidgets -bool true",
		"/usr/bin/defaults write com.apple.WindowManager StageManagerHideWidgets -bool true",
		"/usr/bin/killall WindowManager",
	}
	if len(*calls) != len(want) {
		t.Fatalf("calls = %+v", *calls)
	}
	for i, w := range want {
		got := (*calls)[i].name + " " + strings.Join((*calls)[i].args, " ")
		if got != w {
			t.Fatalf("call %d = %q, want %q", i, got, w)
		}
	}

	run, calls = fakeRun("", nil, "")
	if err := New(run).SetHidden(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join((*calls)[0].args, " "); !strings.Contains(got, "-bool false") {
		t.Fatalf("hide false call = %q", got)
	}
}

func TestSetHiddenErrors(t *testing.T) {
	// 第二次 defaults write 失败：返回错误，且不调 killall
	run, calls := fakeRun("", nil, "write com.apple.WindowManager StandardHideWidgets -bool true")
	if err := New(run).SetHidden(context.Background(), true); err == nil {
		t.Fatal("应返回错误")
	}
	if len(*calls) != 2 {
		t.Fatalf("失败后不该继续：%+v", *calls)
	}
	// killall 失败忽略
	run, _ = fakeRun("", nil, "WindowManager")
	if err := New(run).SetHidden(context.Background(), true); err != nil {
		t.Fatalf("killall 失败应忽略：%v", err)
	}
}
