//go:build darwin && arm64

package btbattery

import (
	"bytes"
	"context"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// CoreBluetooth 状态：5 = poweredOn。
const centralStatePoweredOn = 5

var (
	btOnce sync.Once
	bt     atomic.Pointer[btCentral]
)

// keepCStrings 保存传给 ObjC runtime 的 C 字符串，防止被 GC 回收。
var keepCStrings [][]byte

func cstr(s string) *byte {
	b := append([]byte(s), 0)
	keepCStrings = append(keepCStrings, b)
	return &b[0]
}

type btCentral struct {
	objc, cb, sys uintptr

	selName           func(string) uintptr
	getClass          func(string) uintptr
	classAddMethod    func(uintptr, uintptr, uintptr, *byte) bool
	allocateClassPair func(uintptr, string, uintptr) uintptr
	registerClassPair func(uintptr)
	msg0              func(uintptr, uintptr) uintptr
	msg1              func(uintptr, uintptr, uintptr) uintptr
	msg2              func(uintptr, uintptr, uintptr, uintptr) uintptr
	msg3              func(uintptr, uintptr, uintptr, uintptr, uintptr) uintptr
	queueCreate       func(unsafe.Pointer, unsafe.Pointer) uintptr
	poolPush          func() unsafe.Pointer
	poolPop           func(unsafe.Pointer)

	selMu sync.Mutex
	sels  map[string]uintptr

	callbacks []any
	delegate  uintptr
	central   uintptr
	stateCh   chan uintptr

	readMu sync.Mutex
	mu     sync.Mutex
	cur    *readSession
}

type readSession struct {
	done chan struct{}
	mu   sync.Mutex

	results   map[string]int
	pending   map[string]struct{}
	svcLeft   map[string]int
	foundChar map[string]bool
	periphs   []uintptr
	closed    bool
}

func (s *readSession) finish(name string, pct int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if ok {
		if _, waiting := s.pending[name]; waiting {
			s.results[name] = clampPercent(pct)
		}
	}
	delete(s.pending, name)
	delete(s.svcLeft, name)
	delete(s.foundChar, name)
	if len(s.pending) == 0 {
		s.closed = true
		close(s.done)
	}
}

func (s *readSession) serviceDone(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.svcLeft[name]--
	if s.svcLeft[name] <= 0 && !s.foundChar[name] {
		delete(s.pending, name)
		delete(s.svcLeft, name)
		delete(s.foundChar, name)
		if len(s.pending) == 0 {
			s.closed = true
			close(s.done)
		}
	}
}

func loadCentral() *btCentral {
	btOnce.Do(func() {
		c := &btCentral{stateCh: make(chan uintptr, 4)}
		bt.Store(c) // 先挂上再建 central，避免漏掉初始化期间的状态回调
		if !c.init() {
			bt.Store(nil)
		}
	})
	return bt.Load()
}

func (c *btCentral) init() bool {
	var err error
	if c.objc, err = purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
		return false
	}
	if c.cb, err = purego.Dlopen("/System/Library/Frameworks/CoreBluetooth.framework/CoreBluetooth", purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
		return false
	}
	if c.sys, err = purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
		return false
	}
	bind := func(lib uintptr, name string, fn any) bool {
		addr, err := purego.Dlsym(lib, name)
		if err != nil {
			return false
		}
		purego.RegisterFunc(fn, addr)
		return true
	}
	if !(bind(c.objc, "sel_registerName", &c.selName) &&
		bind(c.objc, "objc_getClass", &c.getClass) &&
		bind(c.objc, "class_addMethod", &c.classAddMethod) &&
		bind(c.objc, "objc_allocateClassPair", &c.allocateClassPair) &&
		bind(c.objc, "objc_registerClassPair", &c.registerClassPair) &&
		bind(c.objc, "objc_autoreleasePoolPush", &c.poolPush) &&
		bind(c.objc, "objc_autoreleasePoolPop", &c.poolPop) &&
		bind(c.sys, "dispatch_queue_create", &c.queueCreate)) {
		return false
	}
	msgSend, err := purego.Dlsym(c.objc, "objc_msgSend")
	if err != nil {
		return false
	}
	purego.RegisterFunc(&c.msg0, msgSend)
	purego.RegisterFunc(&c.msg1, msgSend)
	purego.RegisterFunc(&c.msg2, msgSend)
	purego.RegisterFunc(&c.msg3, msgSend)

	cls := c.allocateClassPair(c.getClass("NSObject"), "VoleBTBatteryDelegate", 0)
	if cls == 0 {
		return false
	}
	add := func(name string, fn any, types string) bool {
		cb := purego.NewCallback(fn)
		c.callbacks = append(c.callbacks, fn, cb)
		return c.classAddMethod(cls, c.sel(name), cb, cstr(types))
	}
	if !(add("centralManagerDidUpdateState:", cbState, typeEnc(1)) &&
		add("centralManager:didConnectPeripheral:", cbConnect, typeEnc(2)) &&
		add("centralManager:didFailToConnectPeripheral:error:", cbFailConnect, typeEnc(3)) &&
		add("centralManager:didDisconnectPeripheral:error:", cbDisconnect, typeEnc(3)) &&
		add("peripheral:didDiscoverServices:", cbServices, typeEnc(2)) &&
		add("peripheral:didDiscoverCharacteristicsForService:error:", cbChars, typeEnc(3)) &&
		add("peripheral:didUpdateValueForCharacteristic:error:", cbValue, typeEnc(3))) {
		return false
	}
	c.registerClassPair(cls)
	c.delegate = c.msg0(c.msg0(cls, c.sel("alloc")), c.sel("init"))
	if c.delegate == 0 {
		return false
	}
	q := c.queueCreate(unsafe.Pointer(cstr("vole.btbattery")), nil)
	if q == 0 {
		return false
	}
	c.central = c.msg3(c.msg0(c.getClass("CBCentralManager"), c.sel("alloc")),
		c.sel("initWithDelegate:queue:options:"), c.delegate, q, 0)
	return c.central != 0
}

// typeEnc 生成 ObjC 方法类型编码：v<size>@0:8@16@24…，args 是显式参数个数。
func typeEnc(args int) string {
	s := "v" + strconv.Itoa(16+8*args) + "@0:8"
	for i := 0; i < args; i++ {
		s += "@" + strconv.Itoa(16+8*i)
	}
	return s
}

func (c *btCentral) sel(name string) uintptr {
	c.selMu.Lock()
	defer c.selMu.Unlock()
	if v, ok := c.sels[name]; ok {
		return v
	}
	if c.sels == nil {
		c.sels = map[string]uintptr{}
	}
	v := c.selName(name)
	c.sels[name] = v
	return v
}

func (c *btCentral) nsString(s string) uintptr {
	b := append([]byte(s), 0)
	return c.msg1(c.getClass("NSString"), c.sel("stringWithUTF8String:"), uintptr(unsafe.Pointer(&b[0])))
}

func (c *btCentral) goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	buf := make([]byte, 256)
	if c.msg3(p, c.sel("getCString:maxLength:encoding:"), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 4) == 0 {
		return ""
	}
	if i := bytes.IndexByte(buf, 0); i >= 0 {
		return string(buf[:i])
	}
	return string(buf)
}

func (c *btCentral) uuidArray(ids ...string) uintptr {
	arr := c.msg0(c.msg0(c.getClass("NSMutableArray"), c.sel("alloc")), c.sel("init"))
	uuidCls := c.getClass("CBUUID")
	for _, id := range ids {
		uuid := c.msg1(uuidCls, c.sel("UUIDWithString:"), c.nsString(id))
		if uuid != 0 {
			c.msg1(arr, c.sel("addObject:"), uuid)
		}
	}
	return arr
}

func (c *btCentral) peripheralName(p uintptr) string {
	if name := c.goString(c.msg0(p, c.sel("name"))); name != "" {
		return name
	}
	id := c.msg0(p, c.sel("identifier"))
	if id == 0 {
		return ""
	}
	return c.goString(c.msg0(id, c.sel("UUIDString")))
}

func (c *btCentral) waitPoweredOn(ctx context.Context) bool {
	st := c.msg0(c.central, c.sel("state"))
	if st == centralStatePoweredOn {
		return true
	}
	if st >= 2 && st <= 4 {
		return false
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-c.stateCh:
			if c.msg0(c.central, c.sel("state")) == centralStatePoweredOn {
				return true
			}
		case <-ctx.Done():
			return false
		case <-timer.C:
			return false
		}
	}
}

func readBattery(ctx context.Context) map[string]int {
	c := loadCentral()
	if c == nil {
		return nil
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	// autorelease pool 是线程局部的，锁住当前 OS 线程再 push/pop。
	runtime.LockOSThread()
	pool := c.poolPush()
	defer func() {
		c.poolPop(pool)
		runtime.UnlockOSThread()
	}()

	if !c.waitPoweredOn(ctx) {
		return nil
	}

	sess := &readSession{
		done:      make(chan struct{}),
		results:   map[string]int{},
		pending:   map[string]struct{}{},
		svcLeft:   map[string]int{},
		foundChar: map[string]bool{},
	}
	c.mu.Lock()
	c.cur = sess
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.cur == sess {
			c.cur = nil
		}
		c.mu.Unlock()
		for _, p := range sess.periphs {
			c.msg0(p, c.sel("release"))
		}
	}()

	arr := c.uuidArray("180F", "1812")
	periphs := c.msg1(c.central, c.sel("retrieveConnectedPeripheralsWithServices:"), arr)
	c.msg0(arr, c.sel("release"))
	if periphs == 0 {
		return nil
	}
	n := c.msg0(periphs, c.sel("count"))
	for i := uintptr(0); i < n; i++ {
		p := c.msg1(periphs, c.sel("objectAtIndex:"), i)
		if p == 0 {
			continue
		}
		name := c.peripheralName(p)
		if name == "" {
			continue
		}
		c.msg0(p, c.sel("retain"))
		sess.periphs = append(sess.periphs, p)
		sess.mu.Lock()
		sess.pending[name] = struct{}{}
		sess.mu.Unlock()
		c.msg1(p, c.sel("setDelegate:"), c.delegate)
		c.msg2(c.central, c.sel("connectPeripheral:options:"), p, 0)
	}
	if len(sess.periphs) == 0 {
		return nil
	}

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-sess.done:
	case <-ctx.Done():
	case <-timer.C:
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	if len(sess.results) == 0 {
		return nil
	}
	out := make(map[string]int, len(sess.results))
	for k, v := range sess.results {
		out[k] = v
	}
	return out
}

func currentSession() (*btCentral, *readSession) {
	c := bt.Load()
	if c == nil {
		return nil, nil
	}
	c.mu.Lock()
	s := c.cur
	c.mu.Unlock()
	return c, s
}

func cbState(self, cmd, central uintptr) uintptr {
	c := bt.Load()
	if c == nil {
		return 0
	}
	st := c.msg0(central, c.sel("state"))
	select {
	case c.stateCh <- st:
	default:
	}
	return 0
}

func cbConnect(self, cmd, central, peripheral uintptr) uintptr {
	c, _ := currentSession()
	if c == nil {
		return 0
	}
	pool := c.poolPush()
	defer c.poolPop(pool)
	arr := c.uuidArray("180F", "1812")
	c.msg1(peripheral, c.sel("discoverServices:"), arr)
	c.msg0(arr, c.sel("release"))
	return 0
}

func cbFailConnect(self, cmd, central, peripheral, errRef uintptr) uintptr {
	c, s := currentSession()
	if c == nil || s == nil {
		return 0
	}
	pool := c.poolPush()
	defer c.poolPop(pool)
	s.finish(c.peripheralName(peripheral), 0, false)
	return 0
}

func cbDisconnect(self, cmd, central, peripheral, errRef uintptr) uintptr {
	c, s := currentSession()
	if c == nil || s == nil {
		return 0
	}
	pool := c.poolPush()
	defer c.poolPop(pool)
	s.finish(c.peripheralName(peripheral), 0, false)
	return 0
}

func cbServices(self, cmd, peripheral, errRef uintptr) uintptr {
	c, s := currentSession()
	if c == nil || s == nil {
		return 0
	}
	pool := c.poolPush()
	defer c.poolPop(pool)
	name := c.peripheralName(peripheral)
	if errRef != 0 {
		s.finish(name, 0, false)
		return 0
	}
	svcs := c.msg0(peripheral, c.sel("services"))
	if svcs == 0 {
		s.finish(name, 0, false)
		return 0
	}
	n := c.msg0(svcs, c.sel("count"))
	if n == 0 {
		s.finish(name, 0, false)
		return 0
	}
	s.mu.Lock()
	if _, ok := s.pending[name]; ok {
		s.svcLeft[name] = int(n)
	}
	s.mu.Unlock()
	chars := c.uuidArray("2A19")
	for i := uintptr(0); i < n; i++ {
		svc := c.msg1(svcs, c.sel("objectAtIndex:"), i)
		if svc != 0 {
			c.msg2(peripheral, c.sel("discoverCharacteristics:forService:"), chars, svc)
		}
	}
	c.msg0(chars, c.sel("release"))
	return 0
}

func cbChars(self, cmd, peripheral, service, errRef uintptr) uintptr {
	c, s := currentSession()
	if c == nil || s == nil {
		return 0
	}
	pool := c.poolPush()
	defer c.poolPop(pool)
	name := c.peripheralName(peripheral)
	if errRef != 0 {
		s.serviceDone(name)
		return 0
	}
	cs := c.msg0(service, c.sel("characteristics"))
	n := uintptr(0)
	if cs != 0 {
		n = c.msg0(cs, c.sel("count"))
	}
	found := false
	for i := uintptr(0); i < n; i++ {
		ch := c.msg1(cs, c.sel("objectAtIndex:"), i)
		if ch == 0 {
			continue
		}
		uuid := c.goString(c.msg0(c.msg0(ch, c.sel("UUID")), c.sel("UUIDString")))
		if uuid != "2A19" {
			continue
		}
		found = true
		c.msg1(peripheral, c.sel("readValueForCharacteristic:"), ch)
	}
	if found {
		s.mu.Lock()
		s.foundChar[name] = true
		s.mu.Unlock()
	}
	s.serviceDone(name)
	return 0
}

func cbValue(self, cmd, peripheral, characteristic, errRef uintptr) uintptr {
	c, s := currentSession()
	if c == nil || s == nil {
		return 0
	}
	pool := c.poolPush()
	defer c.poolPop(pool)
	name := c.peripheralName(peripheral)
	if errRef != 0 {
		s.finish(name, 0, false)
		return 0
	}
	val := c.msg0(characteristic, c.sel("value"))
	if val == 0 {
		s.finish(name, 0, false)
		return 0
	}
	n := c.msg0(val, c.sel("length"))
	if n == 0 {
		s.finish(name, 0, false)
		return 0
	}
	buf := make([]byte, int(n))
	c.msg2(val, c.sel("getBytes:length:"), uintptr(unsafe.Pointer(&buf[0])), n)
	s.finish(name, int(buf[0]), true)
	return 0
}
