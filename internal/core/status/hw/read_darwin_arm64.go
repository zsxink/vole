//go:build darwin && arm64

package hw

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cfUTF8          = 0x08000100
	cfNumberFloat64 = 6
	cfNumberSInt64  = 4
	smcSelector     = 2
	smcGetKeyInfo   = 9
	smcReadKey      = 5
	smcWriteKey     = 6
)

type smcVersion struct {
	major, minor, build, reserved byte
	release                       uint16
}

type smcPLimitData struct {
	version, length                 uint16
	cpuPLimit, gpuPLimit, memPLimit uint32
}

type smcKeyInfoData struct {
	dataSize, dataType uint32
	dataAttributes     uint8
}

type smcParamStruct struct {
	key        uint32
	vers       smcVersion
	plimitData smcPLimitData
	keyInfo    smcKeyInfoData
	result     uint8
	status     uint8
	data8      uint8
	data32     uint32
	bytes      [32]byte
}

type hwFuncs struct {
	serviceMatching  func(string) uintptr
	getMatching      func(uint32, uintptr) uint32
	createCFProperty func(uint32, uintptr, uintptr, uint32) uintptr
	serviceOpen      func(uint32, uint32, uint32, *uint32) int32
	callStruct       func(uint32, uint32, unsafe.Pointer, uintptr, unsafe.Pointer, *uintptr) int32
	objectRelease    func(uint32)
	machTaskSelf     func() uint32
	strCreate        func(uintptr, string, uint32) uintptr
	dictGetValue     func(uintptr, uintptr) uintptr
	numberGetValue   func(uintptr, int64, unsafe.Pointer) bool
	cfRelease        func(uintptr)
}

var (
	libOnce sync.Once
	libOK   bool
	fns     hwFuncs
)

func loadLibs() bool {
	libOnce.Do(func() {
		iokit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		bind := func(lib uintptr, name string, fn any) bool {
			addr, err := purego.Dlsym(lib, name)
			if err != nil {
				return false
			}
			purego.RegisterFunc(fn, addr)
			return true
		}
		ok := bind(iokit, "IOServiceMatching", &fns.serviceMatching) &&
			bind(iokit, "IOServiceGetMatchingService", &fns.getMatching) &&
			bind(iokit, "IORegistryEntryCreateCFProperty", &fns.createCFProperty) &&
			bind(iokit, "IOServiceOpen", &fns.serviceOpen) &&
			bind(iokit, "IOConnectCallStructMethod", &fns.callStruct) &&
			bind(iokit, "IOObjectRelease", &fns.objectRelease) &&
			bind(iokit, "mach_task_self", &fns.machTaskSelf) &&
			bind(cf, "CFStringCreateWithCString", &fns.strCreate) &&
			bind(cf, "CFDictionaryGetValue", &fns.dictGetValue) &&
			bind(cf, "CFNumberGetValue", &fns.numberGetValue) &&
			bind(cf, "CFRelease", &fns.cfRelease)
		libOK = ok
	})
	return libOK
}

func readGPUUsage() (float64, bool) {
	if !loadLibs() {
		return 0, false
	}
	matching := fns.serviceMatching("IOAccelerator")
	if matching == 0 {
		return 0, false
	}
	// IOServiceGetMatchingService 消费 matching 字典的引用，不能再释放。
	service := fns.getMatching(0, matching)
	if service == 0 {
		return 0, false
	}
	defer fns.objectRelease(service)

	key := fns.strCreate(0, "PerformanceStatistics", cfUTF8)
	if key == 0 {
		return 0, false
	}
	defer fns.cfRelease(key)
	props := fns.createCFProperty(service, key, 0, 0)
	if props == 0 {
		return 0, false
	}
	defer fns.cfRelease(props)

	utilKey := fns.strCreate(0, "Device Utilization %", cfUTF8)
	if utilKey == 0 {
		return 0, false
	}
	defer fns.cfRelease(utilKey)
	num := fns.dictGetValue(props, utilKey)
	if num == 0 {
		return 0, false
	}
	var v float64
	if !fns.numberGetValue(num, cfNumberFloat64, unsafe.Pointer(&v)) {
		var i int64
		if !fns.numberGetValue(num, cfNumberSInt64, unsafe.Pointer(&i)) {
			return 0, false
		}
		v = float64(i)
	}
	if !validGPUUsage(v) {
		return 0, false
	}
	return v, true
}

var (
	smcMu       sync.Mutex
	smcInited   bool
	smcOK       bool
	smcConn     uint32
	gpuKeysInit bool
	gpuTempKeys []uint32
)

// smcRead 读一个 SMC 键；所有 SMC 调用串行化。
func smcRead(key uint32) (dataType uint32, data []byte, ok bool) {
	if !loadLibs() {
		return 0, nil, false
	}
	smcMu.Lock()
	defer smcMu.Unlock()
	if !smcReadyLocked() {
		return 0, nil, false
	}
	return smcReadLocked(key)
}

func smcReadyLocked() bool {
	if !smcInited {
		smcInited = true
		matching := fns.serviceMatching("AppleSMC")
		if matching != 0 {
			service := fns.getMatching(0, matching)
			if service != 0 {
				conn := uint32(0)
				if fns.serviceOpen(service, fns.machTaskSelf(), 0, &conn) == 0 {
					smcConn = conn
					smcOK = true
				}
				fns.objectRelease(service)
			}
		}
	}
	return smcOK
}

func smcKeyInfoLocked(key uint32) (smcKeyInfoData, bool) {
	input := &smcParamStruct{key: key, data8: smcGetKeyInfo}
	output := &smcParamStruct{}
	outSize := unsafe.Sizeof(*output)
	if fns.callStruct(smcConn, smcSelector, unsafe.Pointer(input), unsafe.Sizeof(*input), unsafe.Pointer(output), &outSize) != 0 || output.result != 0 {
		return smcKeyInfoData{}, false
	}
	return output.keyInfo, true
}

func smcReadLocked(key uint32) (dataType uint32, data []byte, ok bool) {
	info, ok := smcKeyInfoLocked(key)
	if !ok {
		return 0, nil, false
	}
	input := &smcParamStruct{key: key, data8: smcReadKey}
	input.keyInfo.dataSize = info.dataSize
	output := &smcParamStruct{}
	outSize := unsafe.Sizeof(*output)
	if fns.callStruct(smcConn, smcSelector, unsafe.Pointer(input), unsafe.Sizeof(*input), unsafe.Pointer(output), &outSize) != 0 || output.result != 0 {
		return 0, nil, false
	}
	n := int(info.dataSize)
	if n <= 0 || n > len(output.bytes) {
		return 0, nil, false
	}
	return info.dataType, output.bytes[:n], true
}

// smcWriteLocked 写一个 SMC 键；返回 SMC 的 result 字节和调用是否成功。
func smcWriteLocked(key uint32, data []byte) (uint8, bool) {
	info, ok := smcKeyInfoLocked(key)
	if !ok || len(data) == 0 || int(info.dataSize) != len(data) || len(data) > 32 {
		return 0, false
	}
	input := &smcParamStruct{key: key, data8: smcWriteKey}
	input.keyInfo = info
	input.keyInfo.dataSize = uint32(len(data))
	copy(input.bytes[:], data)
	output := &smcParamStruct{}
	outSize := unsafe.Sizeof(*output)
	if fns.callStruct(smcConn, smcSelector, unsafe.Pointer(input), unsafe.Sizeof(*input), unsafe.Pointer(output), &outSize) != 0 {
		return 0, false
	}
	return output.result, output.result == 0
}

func isGPUTempKey(name string) bool {
	return len(name) == 4 && name[0] == 'T' && name[1] == 'g'
}

func smcKeyString(key uint32) string {
	return string([]byte{byte(key >> 24), byte(key >> 16), byte(key >> 8), byte(key)})
}

// smcGPUTempKeysLocked 首次调用时枚举 SMC 键并缓存所有 Tg* 键。
func smcGPUTempKeysLocked() []uint32 {
	if gpuKeysInit {
		return gpuTempKeys
	}
	gpuKeysInit = true
	for idx := 0; idx < 4096; idx++ {
		input := &smcParamStruct{data8: 8, data32: uint32(idx)} // kSMCGetKeyFromIndex
		output := &smcParamStruct{}
		outSize := unsafe.Sizeof(*output)
		if fns.callStruct(smcConn, smcSelector, unsafe.Pointer(input), unsafe.Sizeof(*input), unsafe.Pointer(output), &outSize) != 0 || output.result != 0 {
			break
		}
		if isGPUTempKey(smcKeyString(output.key)) {
			gpuTempKeys = append(gpuTempKeys, output.key)
		}
	}
	return gpuTempKeys
}

func readGPUTemp() (float64, bool) {
	if !loadLibs() {
		return 0, false
	}
	smcMu.Lock()
	defer smcMu.Unlock()
	if !smcReadyLocked() {
		return 0, false
	}
	maxTemp := 0.0
	for _, key := range smcGPUTempKeysLocked() {
		dataType, data, ok := smcReadLocked(key)
		if !ok || dataType != 0x666c7420 || len(data) < 4 { // 'flt '
			continue
		}
		v := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[:4])))
		if !validTemp(v) {
			continue
		}
		if v > maxTemp {
			maxTemp = v
		}
	}
	if maxTemp == 0 {
		return 0, false
	}
	return maxTemp, true
}

// readPower 读 SMC PSTR（整机功耗，瓦）。实测随 CPU 负载从约 7 W 升到 24 W。
func readPower() (float64, bool) {
	dataType, data, ok := smcRead(keyUint32("PSTR"))
	if !ok {
		return 0, false
	}
	return decodePower(dataType, data)
}

func decodePower(dataType uint32, data []byte) (float64, bool) {
	if dataType != 0x666c7420 || len(data) < 4 { // 'flt '
		return 0, false
	}
	v := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[:4])))
	if math.IsNaN(v) || math.IsInf(v, 0) || !validPower(v) {
		return 0, false
	}
	return v, true
}

type fanReading struct {
	rpm              int
	count            int
	min, max, target float64
	manual           bool
}

var fanModeKeys = map[int]uint32{}

// fanModeKeyLocked 找风扇模式键：M5 用小写 F0md，M1–M4 用 F0Md；缓存实际存在的大小写。
func fanModeKeyLocked(index int) (uint32, bool) {
	if k, ok := fanModeKeys[index]; ok {
		return k, true
	}
	for _, name := range []string{fmt.Sprintf("F%dmd", index), fmt.Sprintf("F%dMd", index)} {
		k := keyUint32(name)
		if _, _, ok := smcReadLocked(k); ok {
			fanModeKeys[index] = k
			return k, true
		}
	}
	return 0, false
}

func fanModeKey(index int) (uint32, bool) {
	if !loadLibs() {
		return 0, false
	}
	smcMu.Lock()
	defer smcMu.Unlock()
	if !smcReadyLocked() {
		return 0, false
	}
	return fanModeKeyLocked(index)
}

func decodeFanMode(dataType uint32, data []byte) (bool, bool) {
	if len(data) < 1 {
		return false, false
	}
	return data[0] == 1, true
}

func readFanValue(key string) (float64, bool) {
	dt, data, ok := smcRead(keyUint32(key))
	if !ok {
		return 0, false
	}
	return decodeFanValue(dt, data)
}

func readFan() (fanReading, bool) {
	_, data, ok := smcRead(keyUint32("FNum"))
	if !ok || len(data) < 1 {
		return fanReading{}, false
	}
	count := int(data[0])
	if count <= 0 {
		return fanReading{}, false
	}
	dataType, data, ok := smcRead(keyUint32("F0Ac"))
	if !ok {
		return fanReading{}, false
	}
	rpm, ok := decodeFanRPM(dataType, data)
	if !ok || !validFan(rpm, count) {
		return fanReading{}, false
	}
	r := fanReading{rpm: rpm, count: count}
	if v, ok := readFanValue("F0Mn"); ok {
		r.min = v
	}
	if v, ok := readFanValue("F0Mx"); ok {
		r.max = v
	}
	if v, ok := readFanValue("F0Tg"); ok {
		r.target = v
	}
	if k, ok := fanModeKey(0); ok {
		if dt, data, ok := smcRead(k); ok {
			if manual, ok := decodeFanMode(dt, data); ok {
				r.manual = manual
			}
		}
	}
	return r, true
}

func decodeFanValue(dataType uint32, data []byte) (float64, bool) {
	var v float64
	switch dataType {
	case 0x666c7420: // 'flt '
		if len(data) < 4 {
			return 0, false
		}
		v = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[:4])))
	case 0x66706532: // 'fpe2'
		if len(data) < 2 {
			return 0, false
		}
		v = float64(int(data[0])<<8|int(data[1])) / 4
	default:
		return 0, false
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10000 {
		return 0, false
	}
	return v, true
}

func encodeFanValue(dataType uint32, v float64) ([]byte, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil, false
	}
	switch dataType {
	case 0x666c7420: // 'flt '
		out := make([]byte, 4)
		binary.LittleEndian.PutUint32(out, math.Float32bits(float32(v)))
		return out, true
	case 0x66706532: // 'fpe2'
		if v > 16383.75 {
			return nil, false
		}
		n := uint16(math.Round(v * 4))
		return []byte{byte(n >> 8), byte(n)}, true
	}
	return nil, false
}

func decodeFanRPM(dataType uint32, data []byte) (int, bool) {
	switch dataType {
	case 0x666c7420: // 'flt '
		v, ok := decodeFanValue(dataType, data)
		if !ok {
			return 0, false
		}
		rpm := int(math.Round(v))
		if rpm < 0 || rpm > 10000 {
			return 0, false
		}
		return rpm, true
	case 0x66706532: // 'fpe2'
		if len(data) < 2 {
			return 0, false
		}
		rpm := (int(data[0])<<8 | int(data[1])) / 4
		if rpm < 0 || rpm > 10000 {
			return 0, false
		}
		return rpm, true
	}
	return 0, false
}

func keyUint32(k string) uint32 {
	var v uint32
	for i := 0; i < len(k) && i < 4; i++ {
		v |= uint32(k[i]) << (24 - 8*uint(i))
	}
	return v
}

func readHardware() Reading {
	r := Reading{GPUUsage: -1}
	if v, ok := readGPUUsage(); ok {
		r.GPUUsage = v
	}
	if v, ok := readGPUTemp(); ok {
		r.GPUTemp = v
	}
	if v, ok := readPower(); ok {
		r.Power = v
	}
	if f, ok := readFan(); ok {
		r.FanRPM, r.FanCount = f.rpm, f.count
		r.FanMin, r.FanMax, r.FanTarget = f.min, f.max, f.target
		r.FanManual = f.manual
	}
	return r
}
