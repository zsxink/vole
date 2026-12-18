//go:build darwin && arm64

package cpumem

import (
	"fmt"
	"os"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

type vmStatistics struct {
	freeCount, activeCount, inactiveCount, wireCount uint32
	_                                                [44]byte
}

type hostCPULoadInfo struct {
	ticks [4]uint32
}

var (
	loadOnce  sync.Once
	hostSelf  func() uint32
	hostStats func(uint32, int32, uintptr, *uint32) int32
	loadErr   error
)

func loadLibSystem() error {
	loadOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			loadErr = err
			return
		}
		addr, err := purego.Dlsym(lib, "mach_host_self")
		if err != nil {
			loadErr = err
			return
		}
		purego.RegisterFunc(&hostSelf, addr)
		addr, err = purego.Dlsym(lib, "host_statistics")
		if err != nil {
			loadErr = err
			return
		}
		purego.RegisterFunc(&hostStats, addr)
	})
	return loadErr
}

func readRaw() (raw, error) {
	if err := loadLibSystem(); err != nil {
		return raw{}, err
	}
	host := hostSelf()
	var cpu hostCPULoadInfo
	count := uint32(4)
	if st := hostStats(host, 3 /* HOST_CPU_LOAD_INFO */, uintptr(unsafe.Pointer(&cpu)), &count); st != 0 {
		return raw{}, fmt.Errorf("host_statistics cpu: %d", st)
	}
	var vm vmStatistics
	count = 0xf // HOST_VM_INFO_COUNT
	if st := hostStats(host, 2 /* HOST_VM_INFO */, uintptr(unsafe.Pointer(&vm)), &count); st != 0 {
		return raw{}, fmt.Errorf("host_statistics vm: %d", st)
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return raw{}, err
	}
	return raw{
		ticks:    cpuTicks{user: cpu.ticks[0], system: cpu.ticks[1], idle: cpu.ticks[2], nice: cpu.ticks[3]},
		free:     uint64(vm.freeCount),
		inactive: uint64(vm.inactiveCount),
		pageSize: uint64(os.Getpagesize()),
		total:    total,
	}, nil
}
