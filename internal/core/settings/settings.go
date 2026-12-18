// SPDX-License-Identifier: GPL-3.0-only

// Package settings 是 Vole 的用户设置，存在 ~/Library/Application Support/Vole/settings.json。
// 只用标准库、不 import i18n：i18n 启动时要读它定界面语言，反过来依赖会成环。
package settings

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Settings 是用户设置。零值就是默认设置。
type Settings struct {
	// Lang 是界面语言：zh / ko / en；空 = 跟随系统。
	Lang string `json:"lang,omitempty"`
	// RunawayOff 关掉失控进程提醒（默认开，所以存的是「关」，零值 = 开）。
	RunawayOff bool `json:"runawayOff,omitempty"`
	// Ignored 是用户选了「忽略这个命令」的命令，失控进程提醒不再报它们。
	Ignored []Command `json:"ignored,omitempty"`
	// MenuBar 是菜单栏常驻读数的段位 ID；空 = 全部关闭。
	MenuBar []string `json:"menuBar,omitempty"`
}

// 菜单栏常驻读数的段位 ID。
const (
	MenuBarNetBoth  = "net-both"
	MenuBarCPUUsage = "cpu-usage"
	MenuBarCPUTemp  = "cpu-temp"
	MenuBarMem      = "mem"
)

// NormalizeMenuBar 去重、忽略未知段位，并按显示顺序返回。
// 网速现在固定显示上下行；旧版本保存的 net-down / net-up 归一成 net-both。
func NormalizeMenuBar(items []string) []string {
	has := map[string]bool{}
	for _, id := range items {
		has[id] = true
	}
	var out []string
	if has[MenuBarNetBoth] || has["net-down"] || has["net-up"] {
		out = append(out, MenuBarNetBoth)
	}
	for _, id := range []string{MenuBarCPUUsage, MenuBarCPUTemp, MenuBarMem} {
		if has[id] {
			out = append(out, id)
		}
	}
	return out
}

// Command 识别「同一个命令」：可执行文件路径 + 在跑的脚本（procargs.Script 的 key，可为空）。不按 PID，重启后照样认得。
type Command struct {
	Path   string `json:"path"`
	Script string `json:"script,omitempty"`
}

// IsIgnored 报告这个命令是否在忽略列表里。
func (s Settings) IsIgnored(c Command) bool {
	for _, x := range s.Ignored {
		if x == c {
			return true
		}
	}
	return false
}

// Update 读出当前设置、改一处、再写回：改一项时不会把别的设置冲掉。设置文件坏了时按默认设置改。
func Update(path string, change func(*Settings)) (Settings, error) {
	s, _ := Load(path)
	change(&s)
	return s, Save(path, s)
}

// DefaultPath 是设置文件的位置；取不到家目录时为空。
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "Vole", "settings.json")
}

// Load 读设置。文件不存在时返回默认设置、不算错误；内容坏了返回默认设置和错误。
func Load(path string) (Settings, error) {
	var s Settings
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// Save 写设置：先写同目录下的临时文件再改名，写到一半退出也不会留下坏文件。
func Save(path string, s Settings) error {
	if path == "" {
		return errors.New("settings: no path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // 改名成功后它已经不在了，删除只是兜底
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
