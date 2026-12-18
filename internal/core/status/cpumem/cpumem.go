// Package cpumem 读取 CPU 占用和内存占用，供菜单栏读数使用。
package cpumem

import (
	"sync"
	"time"
)

// Reading 是一次读数；<0 表示本次读不到。
type Reading struct {
	CPUPercent float64
	MemPercent float64
}

type cpuTicks struct {
	user, system, idle, nice uint32
}

type raw struct {
	ticks           cpuTicks
	free, inactive  uint64
	pageSize, total uint64
}

// Sensor 缓存 1 秒内的读数，并保存上次 CPU tick 以计算占用。
type Sensor struct {
	mu     sync.Mutex
	now    func() time.Time
	lastAt time.Time
	last   Reading
	prev   *cpuTicks
	read   func() (raw, error)
}

// NewSensor 创建独立基线的新传感器；每次启动读数流都从新基线开始。
func NewSensor() *Sensor { return newSensor(readRaw, time.Now) }

func newSensor(read func() (raw, error), now func() time.Time) *Sensor {
	return &Sensor{read: read, now: now}
}

// Read 返回当前 CPU/内存占用；1 秒内重复调用返回缓存。
func (s *Sensor) Read() Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.lastAt.IsZero() && !now.Before(s.lastAt) && now.Sub(s.lastAt) < time.Second {
		return s.last
	}
	r, err := s.read()
	if err != nil {
		s.lastAt, s.last = now, Reading{CPUPercent: -1, MemPercent: -1}
		return s.last
	}
	out := Reading{CPUPercent: -1, MemPercent: memPercent(r.free, r.inactive, r.pageSize, r.total)}
	if s.prev != nil {
		if p, ok := cpuPercent(*s.prev, r.ticks); ok {
			out.CPUPercent = p
		}
	}
	t := r.ticks
	s.prev = &t
	s.lastAt, s.last = now, out
	return out
}

func cpuPercent(prev, cur cpuTicks) (float64, bool) {
	du := uint64(cur.user - prev.user)
	ds := uint64(cur.system - prev.system)
	di := uint64(cur.idle - prev.idle)
	dn := uint64(cur.nice - prev.nice)
	total := du + ds + di + dn
	if total == 0 {
		return 0, false
	}
	return float64(du+ds+dn) / float64(total) * 100, true
}

func memPercent(free, inactive, pageSize, total uint64) float64 {
	if pageSize == 0 || total == 0 {
		return -1
	}
	available := float64(free+inactive) * float64(pageSize)
	used := float64(total) - available
	if used < 0 {
		used = 0
	}
	return used / float64(total) * 100
}
