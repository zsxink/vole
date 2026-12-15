package hw

import (
	"sync"
	"time"
)

// Sensor 持有硬件读数，进程内共享。
type Sensor struct {
	mu     sync.Mutex
	lastAt time.Time
	last   Reading
	read   func() Reading
	now    func() time.Time
}

func newSensor(read func() Reading, now func() time.Time) *Sensor {
	return &Sensor{read: read, now: now}
}

var shared = newSensor(readHardware, time.Now)

// Shared 返回进程内单例：状态叠加与菜单栏读数共用一次枚举与缓存。
func Shared() *Sensor { return shared }

// Read 返回当前硬件读数；1 秒内重复调用返回缓存。
func (s *Sensor) Read() Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.lastAt.IsZero() && !now.Before(s.lastAt) && now.Sub(s.lastAt) < time.Second {
		return s.last
	}
	s.lastAt, s.last = now, s.read()
	return s.last
}
