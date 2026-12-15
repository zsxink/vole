package hw

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSensorCachesWithinOneSecond(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	calls := 0
	s := newSensor(func() Reading {
		calls++
		return Reading{GPUUsage: 42, FanRPM: 0, FanCount: 1}
	}, func() time.Time { return now })

	if got := s.Read(); got.GPUUsage != 42 {
		t.Fatalf("first Read = %+v", got)
	}
	if got := s.Read(); got.GPUUsage != 42 {
		t.Fatalf("cached Read = %+v", got)
	}
	if calls != 1 {
		t.Fatalf("同一秒内读了 %d 次，want 1", calls)
	}

	now = now.Add(1100 * time.Millisecond)
	s.Read()
	if calls != 2 {
		t.Fatalf("缓存过期后读了 %d 次，want 2", calls)
	}
}

func TestSensorCachesUnavailable(t *testing.T) {
	calls := 0
	s := newSensor(func() Reading { calls++; return Reading{GPUUsage: -1} }, time.Now)
	for i := 0; i < 3; i++ {
		if got := s.Read(); got.GPUUsage != -1 {
			t.Fatalf("Read() = %+v", got)
		}
	}
	if calls != 1 {
		t.Fatalf("失败读数应缓存，实际读了 %d 次", calls)
	}
}

func TestSensorConcurrentReads(t *testing.T) {
	var calls atomic.Int32
	s := newSensor(func() Reading {
		calls.Add(1)
		time.Sleep(time.Millisecond)
		return Reading{GPUUsage: 42}
	}, time.Now)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := s.Read(); got.GPUUsage != 42 {
				t.Errorf("Read() = %+v", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("并发读取调用了 %d 次，want 1", calls.Load())
	}
}
