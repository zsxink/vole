//go:build darwin && arm64

package thermal

import (
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type hidService struct {
	name string
	svc  uintptr
}

type hidClient struct {
	services  []hidService
	copyEvent func(uintptr, int64, int32, int64) uintptr
	getFloat  func(uintptr, int32) float64
	release   func(uintptr)
}

const (
	hidUsagePage = 0xff00 // kHIDPage_AppleVendor
	hidUsageTemp = 5      // kHIDUsage_AppleVendor_TemperatureSensor
	hidEventTemp = 15     // kIOHIDEventTypeTemperature
	hidTempField = hidEventTemp << 16
	cfUTF8       = 0x08000100
)

var (
	hidMu    sync.Mutex
	hidCache *hidClient
)

// loadHIDClient 惰性初始化；失败不缓存，下次 Read 会重试。
func loadHIDClient() *hidClient {
	hidMu.Lock()
	defer hidMu.Unlock()
	if hidCache != nil {
		return hidCache
	}
	hidCache = newHIDClient()
	return hidCache
}

func newHIDClient() *hidClient {
	iokit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	var (
		clientCreate func(uintptr) uintptr
		copyServices func(uintptr) uintptr
		copyProperty func(uintptr, uintptr) uintptr
		copyEvent    func(uintptr, int64, int32, int64) uintptr
		getFloat     func(uintptr, int32) float64
		arrayCount   func(uintptr) int64
		arrayAt      func(uintptr, int64) uintptr
		strCreate    func(uintptr, string, uint32) uintptr
		strGet       func(uintptr, unsafe.Pointer, int64, uint32) bool
		numGet       func(uintptr, uint32, unsafe.Pointer) bool
		retain       func(uintptr) uintptr
		release      func(uintptr)
	)
	bind := func(lib uintptr, name string, fn any) bool {
		addr, err := purego.Dlsym(lib, name)
		if err != nil {
			return false
		}
		purego.RegisterFunc(fn, addr)
		return true
	}
	if !(bind(iokit, "IOHIDEventSystemClientCreate", &clientCreate) &&
		bind(iokit, "IOHIDEventSystemClientCopyServices", &copyServices) &&
		bind(iokit, "IOHIDServiceClientCopyProperty", &copyProperty) &&
		bind(iokit, "IOHIDServiceClientCopyEvent", &copyEvent) &&
		bind(iokit, "IOHIDEventGetFloatValue", &getFloat) &&
		bind(cf, "CFArrayGetCount", &arrayCount) &&
		bind(cf, "CFArrayGetValueAtIndex", &arrayAt) &&
		bind(cf, "CFStringCreateWithCString", &strCreate) &&
		bind(cf, "CFStringGetCString", &strGet) &&
		bind(cf, "CFNumberGetValue", &numGet) &&
		bind(cf, "CFRetain", &retain) &&
		bind(cf, "CFRelease", &release)) {
		return nil
	}

	numValue := func(ref uintptr) int64 {
		if ref == 0 {
			return 0
		}
		defer release(ref)
		var v int64
		if !numGet(ref, 4 /* kCFNumberSInt64Type */, unsafe.Pointer(&v)) {
			return 0
		}
		return v
	}
	strValue := func(ref uintptr) string {
		if ref == 0 {
			return ""
		}
		defer release(ref)
		buf := make([]byte, 256)
		if !strGet(ref, unsafe.Pointer(&buf[0]), int64(len(buf)), cfUTF8) {
			return ""
		}
		if i := strings.IndexByte(string(buf), 0); i >= 0 {
			return string(buf[:i])
		}
		return string(buf)
	}

	client := clientCreate(0)
	if client == 0 {
		return nil
	}
	svcs := copyServices(client)
	if svcs == 0 {
		return nil
	}
	defer release(svcs)

	productKey := strCreate(0, "Product", cfUTF8)
	pageKey := strCreate(0, "PrimaryUsagePage", cfUTF8)
	usageKey := strCreate(0, "PrimaryUsage", cfUTF8)
	if productKey == 0 || pageKey == 0 || usageKey == 0 {
		return nil
	}
	defer release(productKey)
	defer release(pageKey)
	defer release(usageKey)

	out := &hidClient{copyEvent: copyEvent, getFloat: getFloat, release: release}
	n := arrayCount(svcs)
	for i := int64(0); i < n; i++ {
		svc := arrayAt(svcs, i)
		if svc == 0 {
			continue
		}
		if numValue(copyProperty(svc, pageKey)) != hidUsagePage {
			continue
		}
		if numValue(copyProperty(svc, usageKey)) != hidUsageTemp {
			continue
		}
		name := strValue(copyProperty(svc, productKey))
		if name == "" {
			continue
		}
		retain(svc) // services 数组释放后句柄仍然有效
		out.services = append(out.services, hidService{name: name, svc: svc})
	}
	if len(out.services) == 0 {
		return nil
	}
	return out
}

func readHIDSamples() ([]sample, bool) {
	c := loadHIDClient()
	if c == nil {
		return nil, false
	}
	out := make([]sample, 0, len(c.services))
	for _, s := range c.services {
		event := c.copyEvent(s.svc, hidEventTemp, 0, 0)
		if event == 0 {
			continue
		}
		v := c.getFloat(event, hidTempField)
		c.release(event)
		out = append(out, sample{name: s.name, value: v})
	}
	return out, true
}
