package menubar

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"vole/internal/core/netrate"
	"vole/internal/core/settings"
	"vole/internal/core/status/cpumem"
	"vole/internal/core/status/thermal"
	"vole/internal/task"
)

// block 是菜单栏里的一个双行指标块。
type block struct {
	Top, Bottom  string
	BottomValue  bool   // 下行是数值（和上行同字号）；false 表示小字号标签
	AlignLeft    bool   // 上下两行左对齐（网络块）
	BigTop       bool   // 上行用更大的数值字号（CPU 占用、CPU 温度、内存占用）
	StableTop    string // 用于稳定块宽的宽文本
	StableBottom string
}

type readoutReading struct {
	NetDown, NetUp      float64
	NetOK               bool
	CPUPercent, CPUTemp float64
	MemPercent          float64
}

func formatRate(v float64) string {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	if v < 999.5 {
		return fmt.Sprintf("%.0f B/s", v)
	}
	scaled, unit := v, "B/s"
	for _, u := range []string{"K/s", "M/s", "G/s", "T/s"} {
		scaled /= 1000
		unit = u
		if scaled < 999.95 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", scaled, unit)
}

func formatPercent(v float64) string {
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return fmt.Sprintf("%.0f%%", v)
}

func formatTemp(v float64) string { return fmt.Sprintf("%.0f°C", v) }

func blocksFor(items []string, r readoutReading) []block {
	items = settings.NormalizeMenuBar(items)
	has := map[string]bool{}
	for _, id := range items {
		has[id] = true
	}
	var out []block
	if has[settings.MenuBarNetBoth] && r.NetOK {
		out = append(out, block{
			Top: "↑ " + formatRate(r.NetUp), Bottom: "↓ " + formatRate(r.NetDown), BottomValue: true, AlignLeft: true,
			StableTop: "↑ 888.8 M/s", StableBottom: "↓ 888.8 M/s",
		})
	}
	if has[settings.MenuBarCPUUsage] && r.CPUPercent >= 0 {
		out = append(out, block{Top: formatPercent(r.CPUPercent), Bottom: "CPU", BigTop: true, StableTop: "100%", StableBottom: "CPU"})
	}
	if has[settings.MenuBarCPUTemp] && r.CPUTemp > 0 {
		out = append(out, block{Top: formatTemp(r.CPUTemp), Bottom: "SEN", BigTop: true, StableTop: "125°C", StableBottom: "SEN"})
	}
	if has[settings.MenuBarMem] && r.MemPercent >= 0 {
		out = append(out, block{Top: formatPercent(r.MemPercent), Bottom: "MEM", BigTop: true, StableTop: "100%", StableBottom: "MEM"})
	}
	return out
}

func blockKey(blocks []block) string {
	var b strings.Builder
	for _, bl := range blocks {
		b.WriteString(bl.Top)
		b.WriteByte(0)
		b.WriteString(bl.Bottom)
		b.WriteByte(0)
		if bl.BottomValue {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		if bl.BigTop {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte(1)
	}
	return b.String()
}

type netSampler interface {
	Sample(ctx context.Context) (netrate.Rate, error)
}

type cpuMemReader interface {
	Read() cpumem.Reading
}

type readoutDeps struct {
	newSampler  func() netSampler
	newCPUMem   func() cpuMemReader
	readThermal func() thermal.Reading
	interval    time.Duration
}

// Readout 每秒采样一次，生成菜单栏图标图片并通过回调交给外壳。
type Readout struct {
	setIcon func([]byte) error
	tasks   *task.Runner
	items   []string
	deps    readoutDeps

	lastKey string
	haveKey bool
}

// NewReadout 使用真实采样器创建读数。
func NewReadout(setIcon func([]byte) error) *Readout {
	return newReadout(setIcon, readoutDeps{
		newSampler:  func() netSampler { return netrate.NewSampler() },
		newCPUMem:   func() cpuMemReader { return cpumem.NewSensor() },
		readThermal: func() thermal.Reading { return thermal.Shared().Read() },
		interval:    time.Second,
	})
}

func newReadout(setIcon func([]byte) error, deps readoutDeps) *Readout {
	if deps.interval <= 0 {
		deps.interval = time.Second
	}
	return &Readout{setIcon: setIcon, deps: deps}
}

func (r *Readout) Init(tasks *task.Runner) { r.tasks = tasks }

// SetItems 更新要显示的段位；空列表取消采样并清空读数图片。
func (r *Readout) SetItems(items []string) {
	r.items = settings.NormalizeMenuBar(items)
	if r.tasks == nil {
		return
	}
	if len(r.items) == 0 {
		r.tasks.Cancel("readout")
		r.haveKey, r.lastKey = false, ""
		_ = r.setIcon(nil)
		return
	}
	r.haveKey, r.lastKey = false, ""
	items = append([]string(nil), r.items...)
	interval := r.deps.interval
	task.Stream(r.tasks, "readout", func(ctx context.Context, emit func(readoutFrame)) error {
		sampler := r.deps.newSampler()
		cm := r.deps.newCPUMem()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var last string
		have := false
		for {
			rd := sampleOnce(ctx, items, sampler, cm, r.deps.readThermal)
			blocks := blocksFor(items, rd)
			key := blockKey(blocks)
			if !have || key != last {
				have, last = true, key
				png, err := renderStatus(TrayIcon, blocks)
				if err == nil {
					emit(readoutFrame{key: key, png: png})
				}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}, func(f readoutFrame) {
		if r.haveKey && f.key == r.lastKey {
			return
		}
		r.haveKey, r.lastKey = true, f.key
		_ = r.setIcon(f.png)
	}, nil)
}

type readoutFrame struct {
	key string
	png []byte
}

func sampleOnce(ctx context.Context, items []string, sampler netSampler, cm cpuMemReader, readTemp func() thermal.Reading) readoutReading {
	var rd readoutReading
	if slices.Contains(items, settings.MenuBarNetBoth) {
		if rate, err := sampler.Sample(ctx); err == nil && rate.Valid {
			rd.NetDown, rd.NetUp, rd.NetOK = rate.Down, rate.Up, true
		}
	}
	hasCPU := slices.Contains(items, settings.MenuBarCPUUsage)
	hasMem := slices.Contains(items, settings.MenuBarMem)
	if hasCPU || hasMem {
		v := cm.Read()
		if hasCPU {
			rd.CPUPercent = v.CPUPercent
		}
		if hasMem {
			rd.MemPercent = v.MemPercent
		}
	}
	if slices.Contains(items, settings.MenuBarCPUTemp) {
		if t := readTemp(); t.CPU > 0 {
			rd.CPUTemp = t.CPU
		}
	}
	return rd
}
