// SPDX-License-Identifier: GPL-3.0-only

//go:build darwin

package externaldisplay

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

var (
	cfgOnce sync.Once
	cfgFn   func(display uint32, enabled uint8) int32
	cfgErr  error
)

// DefaultConfigure 调 SkyLight 的 SLSConfigureDisplayEnabled（没有就试 CGSConfigureDisplayEnabled）。
// 返回 0 表示成功；符号找不到返回 ErrUnsupported。
func DefaultConfigure(id uint32, enabled bool) error {
	cfgOnce.Do(loadConfigure)
	if cfgErr != nil {
		return cfgErr
	}
	var v uint8
	if enabled {
		v = 1
	}
	if code := cfgFn(id, v); code != 0 {
		return fmt.Errorf("configure display %d: code %d", id, code)
	}
	return nil
}

func loadConfigure() {
	lib, err := purego.Dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		cfgErr = ErrUnsupported
		return
	}
	var addr uintptr
	for _, name := range []string{"SLSConfigureDisplayEnabled", "CGSConfigureDisplayEnabled"} {
		addr, err = purego.Dlsym(lib, name)
		if err == nil && addr != 0 {
			break
		}
		addr = 0
	}
	if addr == 0 {
		cfgErr = ErrUnsupported
		return
	}
	purego.RegisterFunc(&cfgFn, addr)
}
