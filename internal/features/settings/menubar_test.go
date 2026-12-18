package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	store "vole/internal/core/settings"
)

func TestMenuBarRow(t *testing.T) {
	skipUnlessChinese(t)
	h := newHarness(t, Login{})
	h.want("菜单栏显示", "网速", "CPU 占用", "CPU 温度", "内存占用")
	h.wantNot("仅下行", "仅上行", "↓↑")
	if s, _ := store.Load(h.path); len(s.MenuBar) != 0 {
		t.Fatalf("默认应全关：%v", s.MenuBar)
	}
	h.click("CPU 占用开关")
	h.click("内存占用开关")
	h.click("网速开关")
	s, _ := store.Load(h.path)
	want := []string{store.MenuBarNetBoth, store.MenuBarCPUUsage, store.MenuBarMem}
	if !reflect.DeepEqual(s.MenuBar, want) {
		t.Fatalf("saved=%v, want %v", s.MenuBar, want)
	}
	if len(h.menuBarCalls) != 3 || !reflect.DeepEqual(h.menuBarCalls[2], want) {
		t.Fatalf("calls=%v", h.menuBarCalls)
	}
	// 网速只有一个开关：再点关闭
	h.click("网速开关")
	s, _ = store.Load(h.path)
	if !reflect.DeepEqual(s.MenuBar, []string{store.MenuBarCPUUsage, store.MenuBarMem}) {
		t.Fatalf("after net off: %v", s.MenuBar)
	}
	// 取消 CPU 占用
	h.click("CPU 占用开关")
	s, _ = store.Load(h.path)
	if !reflect.DeepEqual(s.MenuBar, []string{store.MenuBarMem}) {
		t.Fatalf("after cpu off: %v", s.MenuBar)
	}
	// 重新打开设置：从文件读回
	h.p.Open()
	h.tt.Frame()
	h.click("内存占用开关")
	s, _ = store.Load(h.path)
	if len(s.MenuBar) != 0 {
		t.Fatalf("reopen should read saved mem and toggle off: %v", s.MenuBar)
	}
}

func TestMenuBarLegacyNetMode(t *testing.T) {
	skipUnlessChinese(t)
	h := newHarness(t, Login{})
	if err := store.Save(h.path, store.Settings{MenuBar: []string{"net-down"}}); err != nil {
		t.Fatal(err)
	}
	h.p.Open()
	h.tt.Frame()
	// 旧设置里的仅下行按双向显示；点开关应关闭网速
	h.click("网速开关")
	s, _ := store.Load(h.path)
	if len(s.MenuBar) != 0 {
		t.Fatalf("legacy net-down should toggle off: %v", s.MenuBar)
	}
}

func TestMenuBarSaveError(t *testing.T) {
	skipUnlessChinese(t)
	h := newHarness(t, Login{})
	// 用普通文件占住设置目录，写不进去
	dir := filepath.Dir(h.path)
	_ = os.MkdirAll(filepath.Dir(dir), 0o755)
	_ = os.WriteFile(dir, []byte("x"), 0o600)
	h.click("CPU 占用开关")
	h.want("保存设置失败：")
	if len(h.menuBarCalls) != 0 {
		t.Fatalf("保存失败不应触发回调：%v", h.menuBarCalls)
	}
}
