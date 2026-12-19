// SPDX-License-Identifier: GPL-3.0-only

//go:build darwin

package cleanscreen

import (
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/egoist/mygo"
)

const (
	eventKeyDown     = 10
	eventKeyUp       = 11
	eventFlagsChange = 12
	eventSystemDef   = 14
	keyEscape        = 53
	tapDisabledByTO  = 0xFFFFFFFE
	tapDisabledByUsr = 0xFFFFFFFF
)

// nsRect 与 NSRect/CGRect 内存布局一致：origin.x, origin.y, size.width, size.height。
type nsRect struct{ X, Y, Width, Height float64 }

var (
	loadOnce  sync.Once
	axTrusted func() uint8
	axErr     error

	tapCreate  func(tap, place, options uint32, mask uint64, cb, user uintptr) uintptr
	runLoopSrc func(alloc, port uintptr, order int64) uintptr
	runLoopGet func() uintptr
	addSource  func(rl, src, mode uintptr)
	tapEnable  func(tap uintptr, enable uint8)
	portInval  func(port uintptr)
	eventField func(event uintptr, field uint32) int64
	copyModes  func(rl uintptr) uintptr
	arrayCount func(arr uintptr) int64
	arrayValue func(arr uintptr, idx int64) uintptr
	cfRelease  func(p uintptr)

	msgRect        func(obj objc.ID, sel objc.SEL) nsRect
	msgSetRectBool func(obj objc.ID, sel objc.SEL, r nsRect, display bool)

	tapMu   sync.Mutex
	tapPort uintptr
	onExit  func()
	holdD   *HoldDetector
	timer   *time.Timer
)

func load() {
	loadOnce.Do(func() {
		ax, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			axErr = err
			return
		}
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			axErr = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			axErr = err
			return
		}
		bind := func(lib uintptr, name string, fn any) bool {
			addr, err := purego.Dlsym(lib, name)
			if err != nil || addr == 0 {
				return false
			}
			purego.RegisterFunc(fn, addr)
			return true
		}
		if !(bind(ax, "AXIsProcessTrusted", &axTrusted) &&
			bind(cg, "CGEventTapCreate", &tapCreate) &&
			bind(cg, "CGEventTapEnable", &tapEnable) &&
			bind(cg, "CGEventGetIntegerValueField", &eventField) &&
			bind(cf, "CFMachPortCreateRunLoopSource", &runLoopSrc) &&
			bind(cf, "CFMachPortInvalidate", &portInval) &&
			bind(cf, "CFRunLoopGetMain", &runLoopGet) &&
			bind(cf, "CFRunLoopAddSource", &addSource) &&
			bind(cf, "CFRunLoopCopyAllModes", &copyModes) &&
			bind(cf, "CFArrayGetCount", &arrayCount) &&
			bind(cf, "CFArrayGetValueAtIndex", &arrayValue) &&
			bind(cf, "CFRelease", &cfRelease)) {
			axErr = ErrNotTrusted
			return
		}
		if lib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL); err == nil {
			if addr, err := purego.Dlsym(lib, "objc_msgSend"); err == nil && addr != 0 {
				purego.RegisterFunc(&msgRect, addr)
				purego.RegisterFunc(&msgSetRectBool, addr)
			}
		}
	})
}

// Trusted 报告当前进程是否有辅助功能权限。
func Trusted() bool {
	load()
	if axErr != nil || axTrusted == nil {
		return false
	}
	return axTrusted() != 0
}

// OpenAccessibilitySettings 打开系统设置的辅助功能授权页。
func OpenAccessibilitySettings() {
	_ = mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")
}

func tapCallback(proxy, typ, event, _ uintptr) uintptr {
	t := uint32(typ)
	if t == tapDisabledByTO || t == tapDisabledByUsr {
		tapMu.Lock()
		port := tapPort
		tapMu.Unlock()
		if port != 0 && tapEnable != nil {
			tapEnable(port, 1)
		}
		return 0
	}
	if t == eventKeyDown || t == eventKeyUp {
		code := eventField(event, 9) // kCGKeyboardEventKeycode
		if code == keyEscape {
			tapMu.Lock()
			if t == eventKeyDown {
				holdD.Down()
				if timer == nil {
					fn := onExit
					timer = time.AfterFunc(holdD.hold, func() {
						if fn != nil {
							fn()
						}
					})
				}
			} else {
				held := holdD.Up()
				if timer != nil {
					timer.Stop()
					timer = nil
				}
				fn := onExit
				tapMu.Unlock()
				if held && fn != nil {
					fn()
				}
				return 0
			}
			tapMu.Unlock()
		}
	}
	return 0 // 吞掉所有键盘/系统功能键事件
}

// BlockKeyboard 拦截全部键盘与系统功能键（亮度/音量/媒体键）；按住 Esc 达到 hold 调用 onExit。
func BlockKeyboard(hold time.Duration, exit func()) (stop func(), err error) {
	load()
	if axErr != nil || !Trusted() {
		return nil, ErrNotTrusted
	}
	const mask = uint64(1<<eventKeyDown | 1<<eventKeyUp | 1<<eventFlagsChange | 1<<eventSystemDef)
	cb := purego.NewCallback(tapCallback)
	tapMu.Lock()
	holdD = NewHoldDetector(hold, nil)
	onExit = exit
	timer = nil
	tapMu.Unlock()

	port := tapCreate(0, 0, 0, mask, cb, 0) // kCGHIDEventTap, kCGHeadInsertEventTap, kCGEventTapOptionDefault
	if port == 0 {
		tapMu.Lock()
		onExit, timer = nil, nil
		tapMu.Unlock()
		return nil, ErrNotTrusted
	}
	src := runLoopSrc(0, port, 0)
	if src == 0 {
		portInval(port)
		return nil, ErrNotTrusted
	}
	rl := runLoopGet()
	// CFRunLoopAddSource 只认 kCFRunLoopCommonModes 常量本身，同内容的 CFString 会被当成
	// 普通自定义模式，源永远不会触发；改取当前所有公共模式，逐个挂上这个源。
	modes := copyModes(rl)
	if modes != 0 {
		for i, n := int64(0), arrayCount(modes); i < n; i++ {
			if m := arrayValue(modes, i); m != 0 {
				addSource(rl, src, m)
			}
		}
		cfRelease(modes)
	}
	tapEnable(port, 1)

	tapMu.Lock()
	tapPort = port
	tapMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			tapMu.Lock()
			if timer != nil {
				timer.Stop()
				timer = nil
			}
			onExit = nil
			port := tapPort
			tapPort = 0
			tapMu.Unlock()
			if port != 0 {
				tapEnable(port, 0)
				portInval(port)
			}
		})
	}, nil
}

// HideSystemUI 隐藏 Dock 和菜单栏，返回恢复函数。
func HideSystemUI() (restore func()) {
	mygo.RunOnMain(func() {
		app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
		old := objc.Send[uintptr](app, objc.RegisterName("presentationOptions"))
		const hideDock, hideMenuBar = 1 << 1, 1 << 3
		app.Send(objc.RegisterName("setPresentationOptions:"), old|hideDock|hideMenuBar)
		restore = func() {
			mygo.RunOnMain(func() {
				app.Send(objc.RegisterName("setPresentationOptions:"), old)
			})
		}
	})
	if restore == nil {
		restore = func() {}
	}
	return restore
}

// RaiseWindow 把覆盖窗口抬到屏幕保护程序层级并加入所有空间，盖住菜单栏和全屏 app。
func RaiseWindow(nsWindow uintptr) {
	if nsWindow == 0 {
		return
	}
	load()
	mygo.RunOnMain(func() {
		w := objc.ID(nsWindow)
		w.Send(objc.RegisterName("setLevel:"), uintptr(1000)) // NSScreenSaverWindowLevel
		w.Send(objc.RegisterName("setCollectionBehavior:"), uintptr(1|(1<<4)|(1<<8)))
		// mygo 的无边框窗口仍带 titled 样式，AppKit 上屏时会把它压到主屏菜单栏下方（顶部露出菜单栏高度的一条）。
		// 改成真正的 borderless 后不再被约束，再取窗口所在屏幕的整屏 frame，让黑底盖满整块屏幕。
		w.Send(objc.RegisterName("setStyleMask:"), uintptr(0)) // NSWindowStyleMaskBorderless
		if msgRect == nil || msgSetRectBool == nil {
			return
		}
		scr := w.Send(objc.RegisterName("screen"))
		if scr == 0 {
			return
		}
		fr := msgRect(scr, objc.RegisterName("frame"))
		msgSetRectBool(w, objc.RegisterName("setFrame:display:"), fr, true)
	})
}
