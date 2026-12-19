// SPDX-License-Identifier: GPL-3.0-only

package externaldisplay

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func fakeOptions(displays []Display, failOn map[uint32]bool, statePath string) (*Controller, *[]string) {
	var calls []string
	o := Options{
		Configure: func(id uint32, enabled bool) error {
			act := "off"
			if enabled {
				act = "on"
			}
			calls = append(calls, act)
			if failOn != nil && failOn[id] && !enabled {
				return errors.New("busy")
			}
			if failOn != nil && failOn[id] && enabled {
				return errors.New("busy")
			}
			return nil
		},
		List:      func() []Display { return displays },
		StatePath: statePath,
	}
	return New(o), &calls
}

func TestDisableNoExternal(t *testing.T) {
	c, _ := fakeOptions([]Display{{ID: 1, Internal: true}}, nil, "")
	if err := c.Disable(); !errors.Is(err, ErrNoExternal) {
		t.Fatalf("err = %v", err)
	}
	if c.Off() {
		t.Fatal("不应处于关闭状态")
	}
}

func TestDisableEnableRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display-power.json")
	ds := []Display{{ID: 1, Internal: true}, {ID: 2}, {ID: 3}}
	c, calls := fakeOptions(ds, nil, path)
	if got := c.External(); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("external = %v", got)
	}
	if err := c.Disable(); err != nil {
		t.Fatal(err)
	}
	if !c.Off() {
		t.Fatal("应 Off")
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %v", *calls)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("状态文件应存在：%v", err)
	}
	if err := c.Enable(); err != nil {
		t.Fatal(err)
	}
	if c.Off() {
		t.Fatal("Enable 后应 Off=false")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("状态文件应删除：%v", err)
	}
}

func TestDisableRollsBackOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display-power.json")
	ds := []Display{{ID: 2}, {ID: 3}}
	c, calls := fakeOptions(ds, map[uint32]bool{3: true}, path)
	if err := c.Disable(); err == nil {
		t.Fatal("应返回错误")
	}
	// 2 关 → 3 关失败 → 2 恢复
	want := []string{"off", "off", "on"}
	if len(*calls) != len(want) {
		t.Fatalf("calls = %v", *calls)
	}
	for i := range want {
		if (*calls)[i] != want[i] {
			t.Fatalf("calls = %v", *calls)
		}
	}
	if c.Off() {
		t.Fatal("回滚后不应 Off")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("失败不应写状态文件：%v", err)
	}
}

func TestRestoreFromStateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display-power.json")
	ds := []Display{{ID: 2}, {ID: 3}}
	c, calls := fakeOptions(ds, nil, path)
	if err := c.Restore(); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("没有状态文件时不该调用：%v", *calls)
	}
	// 模拟上次强退留下状态文件
	b, _ := json.Marshal(stateFile{IDs: []uint32{3, 2}})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	c2, calls2 := fakeOptions(ds, nil, path)
	if !c2.Off() {
		t.Fatal("有状态文件时应 Off")
	}
	if err := c2.Restore(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(*calls2)
	if len(*calls2) != 2 || (*calls2)[0] != "on" || (*calls2)[1] != "on" {
		t.Fatalf("calls = %v", *calls2)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("恢复后应删除状态文件：%v", err)
	}
}
