// SPDX-License-Identifier: GPL-3.0-only

package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Vole", "settings.json")
	// 还没有文件：默认设置，不算错
	if s, err := Load(path); err != nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("%+v %v", s, err)
	}
	if err := Save(path, Settings{Lang: "ko"}); err != nil {
		t.Fatal(err)
	}
	if s, err := Load(path); err != nil || s.Lang != "ko" {
		t.Fatalf("%+v %v", s, err)
	}
	// 只留下 settings.json，没有临时文件
	if es, _ := os.ReadDir(filepath.Dir(path)); len(es) != 1 {
		t.Fatalf("目录里应只有 settings.json：%v", es)
	}
	// 改回跟随系统：字段省略
	if err := Save(path, Settings{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{}\n" {
		t.Fatalf("%q", b)
	}
	// 内容坏了：返回默认设置和错误
	_ = os.WriteFile(path, []byte("{"), 0o600)
	if s, err := Load(path); err == nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("%+v %v", s, err)
	}
	// 不认识的字段忽略
	_ = os.WriteFile(path, []byte(`{"lang":"en","future":1}`), 0o600)
	if s, err := Load(path); err != nil || s.Lang != "en" {
		t.Fatalf("%+v %v", s, err)
	}
	if Load(""); Save("", Settings{}) == nil {
		t.Fatal("没有路径时保存应报错")
	}
}

func TestNormalizeMenuBar(t *testing.T) {
	for _, tc := range []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{}, nil},
		{[]string{"mem", "unknown", "cpu-temp", "net-up", "net-both", "mem"}, []string{"net-both", "cpu-temp", "mem"}},
		{[]string{"net-down", "net-up"}, []string{"net-both"}},
		{[]string{"cpu-usage", "mem"}, []string{"cpu-usage", "mem"}},
		{[]string{"net-up"}, []string{"net-both"}},
		{[]string{"net-down", "cpu-usage"}, []string{"net-both", "cpu-usage"}},
	} {
		got := NormalizeMenuBar(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("NormalizeMenuBar(%v)=%v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMenuBarRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	want := []string{MenuBarNetBoth, MenuBarCPUUsage, MenuBarCPUTemp, MenuBarMem}
	if err := Save(path, Settings{MenuBar: want}); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil || !reflect.DeepEqual(s.MenuBar, want) {
		t.Fatalf("%+v %v", s, err)
	}
	// 空值不写进 JSON
	if err := Save(path, Settings{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{}\n" {
		t.Fatalf("空 MenuBar 应省略：%q", b)
	}
}

func TestUpdateKeepsOtherFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if _, err := Update(path, func(s *Settings) { s.Lang = "en" }); err != nil {
		t.Fatal(err)
	}
	py := Command{Path: "/opt/homebrew/bin/python3", Script: "/Users/a/train.py"}
	if _, err := Update(path, func(s *Settings) { s.Ignored = append(s.Ignored, py); s.RunawayOff = true }); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil || s.Lang != "en" || !s.RunawayOff || !s.IsIgnored(py) || s.IsIgnored(Command{Path: py.Path}) {
		t.Fatalf("%+v %v", s, err)
	}
	// 默认（零值）是开着提醒、什么都不忽略
	if d := (Settings{}); d.RunawayOff || d.IsIgnored(py) {
		t.Fatal("默认应开着提醒")
	}
}
