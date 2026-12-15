package thermal

import (
	"sync"
	"time"
)

// initCache 只执行一次初始化：成功和失败都缓存，失败时后续 get 直接返回零值与 false。
type initCache[T any] struct {
	mu   sync.Mutex
	done bool
	val  T
	ok   bool
}

func (c *initCache[T]) get(init func() (T, bool)) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.done {
		c.val, c.ok = init()
		c.done = true
	}
	if !c.ok {
		var zero T
		return zero, false
	}
	return c.val, true
}

// Sensor 持有 HID 传感器句柄，进程内共享。
type Sensor struct {
	mu     sync.Mutex
	lastAt time.Time
	last   Reading
	read   func() ([]sample, bool)
	now    func() time.Time
}

func newSensor(read func() ([]sample, bool), now func() time.Time) *Sensor {
	return &Sensor{read: read, now: now}
}

var shared = newSensor(readHIDSamples, time.Now)

// Shared 返回进程内单例：状态叠加与菜单栏读数共用一次枚举与缓存。
func Shared() *Sensor { return shared }

// Read 返回当前温度；1 秒内重复调用返回缓存。
func (s *Sensor) Read() Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.lastAt.IsZero() && !now.Before(s.lastAt) && now.Sub(s.lastAt) < time.Second {
		return s.last
	}
	var r Reading
	if samples, ok := s.read(); ok {
		r = Aggregate(samples)
	}
	s.lastAt, s.last = now, r
	return r
}
