// SPDX-License-Identifier: GPL-3.0-only

//go:build darwin

package externaldisplay

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	cfgOnce     sync.Once
	beginFn     func(*unsafe.Pointer) int32
	configureFn func(unsafe.Pointer, uint32, uint32) int32
	completeFn  func(unsafe.Pointer, int32) int32
	cancelFn    func(unsafe.Pointer) int32
	cfgErr      error
)

// kCGConfigureForSession：只在本次登录会话生效，重启后恢复。
const configureForSession = 1

// DefaultConfigure 用 SkyLight 的显示配置事务开关显示器：
// SLSBeginDisplayConfiguration → SLSConfigureDisplayEnabled → SLSCompleteDisplayConfigurationWithOption。
// 返回 0 表示成功；符号找不到返回 ErrUnsupported。
func DefaultConfigure(id uint32, enabled bool) error {
	cfgOnce.Do(loadConfigure)
	if cfgErr != nil {
		return cfgErr
	}
	var cfg unsafe.Pointer
	if code := beginFn(&cfg); code != 0 || cfg == nil {
		return fmt.Errorf("begin display config: code %d", code)
	}
	var v uint32
	if enabled {
		v = 1
	}
	if code := configureFn(cfg, id, v); code != 0 {
		cancelFn(cfg)
		return fmt.Errorf("configure display %d: code %d", id, code)
	}
	if code := completeFn(cfg, configureForSession); code != 0 {
		return fmt.Errorf("complete display config: code %d", code)
	}
	return nil
}

func loadConfigure() {
	lib, err := purego.Dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		cfgErr = ErrUnsupported
		return
	}
	var addrBegin, addrConfigure, addrComplete, addrCancel uintptr
	for _, sym := range []struct {
		name string
		dst  *uintptr
	}{
		{"SLSBeginDisplayConfiguration", &addrBegin},
		{"SLSConfigureDisplayEnabled", &addrConfigure},
		{"SLSCompleteDisplayConfigurationWithOption", &addrComplete},
		{"SLSCancelDisplayConfiguration", &addrCancel},
	} {
		addr, err := purego.Dlsym(lib, sym.name)
		if err != nil || addr == 0 {
			cfgErr = ErrUnsupported
			return
		}
		*sym.dst = addr
	}
	purego.RegisterFunc(&beginFn, addrBegin)
	purego.RegisterFunc(&configureFn, addrConfigure)
	purego.RegisterFunc(&completeFn, addrComplete)
	purego.RegisterFunc(&cancelFn, addrCancel)
}
