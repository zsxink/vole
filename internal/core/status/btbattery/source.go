// Package btbattery 用 CoreBluetooth 补充蓝牙设备电量。
//
// Mole 的蓝牙数据来自 system_profiler，BLE 鼠标/键盘这类设备往往没有电量字段。
// 这里在后台定期通过 GATT 电池服务（180F / 1812 的 2A19 特征）读一次，
// 只给 Mole 没给出电量的已连接设备补上，读不到不影响正常采集。
package btbattery

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	core "vole/internal/core/status"
)

const refreshInterval = 30 * time.Second

// Reader 读取蓝牙设备电量：设备名 → 百分比。
type Reader func(ctx context.Context) map[string]int

type source struct {
	src      core.Source
	read     Reader
	interval time.Duration
}

// Wrap 给数据源包一层蓝牙电量补充：后台刷新，合并到每一帧，不阻塞采集。
func Wrap(src core.Source) core.Source {
	return &source{src: src, read: readBattery, interval: refreshInterval}
}

func wrapWith(src core.Source, read Reader, interval time.Duration) core.Source {
	return &source{src: src, read: read, interval: interval}
}

func (s *source) Watch(ctx context.Context, interval time.Duration, emit func(core.Snapshot)) error {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var mu sync.RWMutex
	var levels map[string]int
	go func() {
		refresh := func() {
			m := s.read(wctx)
			if len(m) == 0 {
				return
			}
			mu.Lock()
			levels = m
			mu.Unlock()
		}
		refresh()
		t := time.NewTicker(s.interval)
		defer t.Stop()
		for {
			select {
			case <-wctx.Done():
				return
			case <-t.C:
				refresh()
			}
		}
	}()

	return s.src.Watch(ctx, interval, func(snap core.Snapshot) {
		mu.RLock()
		lv := levels
		mu.RUnlock()
		if len(lv) > 0 {
			snap.Bluetooth = mergeBattery(snap.Bluetooth, lv)
		}
		emit(snap)
	})
}

// mergeBattery 给已连接但没有电量文本的设备补上电量；Mole 已有的电量不覆盖。
func mergeBattery(devs []core.BluetoothDevice, levels map[string]int) []core.BluetoothDevice {
	out := make([]core.BluetoothDevice, len(devs))
	copy(out, devs)
	for i := range out {
		d := &out[i]
		if !d.Connected || strings.TrimSpace(d.Battery) != "" {
			continue
		}
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		if pct, ok := lookupLevel(levels, name); ok {
			d.Battery = fmt.Sprintf("%d%%", pct)
		}
	}
	return out
}

func lookupLevel(levels map[string]int, name string) (int, bool) {
	if pct, ok := levels[name]; ok {
		return clampPercent(pct), true
	}
	for k, pct := range levels {
		if strings.EqualFold(strings.TrimSpace(k), name) {
			return clampPercent(pct), true
		}
	}
	return 0, false
}

func clampPercent(pct int) int {
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}
