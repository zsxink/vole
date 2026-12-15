package thermal

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInitCacheCachesFailure(t *testing.T) {
	c := &initCache[int]{}
	calls := 0
	for i := 0; i < 3; i++ {
		if v, ok := c.get(func() (int, bool) { calls++; return 0, false }); ok || v != 0 {
			t.Fatalf("失败结果 get() = %v, %v，want 0, false", v, ok)
		}
	}
	if calls != 1 {
		t.Fatalf("失败后初始化尝试了 %d 次，want 1", calls)
	}
}

func TestInitCacheCachesSuccess(t *testing.T) {
	c := &initCache[int]{}
	calls := 0
	for i := 0; i < 2; i++ {
		if v, ok := c.get(func() (int, bool) { calls++; return 42, true }); !ok || v != 42 {
			t.Fatalf("get() = %v, %v，want 42, true", v, ok)
		}
	}
	if calls != 1 {
		t.Fatalf("成功后初始化尝试了 %d 次，want 1", calls)
	}
}

func TestSensorCachesWithinOneSecond(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	calls := 0
	s := newSensor(func() ([]sample, bool) {
		calls++
		return []sample{{"PMU tdie1", 40}}, true
	}, func() time.Time { return now })

	if got := s.Read(); got.CPU != 40 {
		t.Fatalf("first Read = %+v", got)
	}
	if got := s.Read(); got.CPU != 40 {
		t.Fatalf("cached Read = %+v", got)
	}
	if calls != 1 {
		t.Fatalf("同一秒内读了 %d 次，want 1", calls)
	}

	now = now.Add(1100 * time.Millisecond)
	if got := s.Read(); got.CPU != 40 {
		t.Fatalf("after expiry Read = %+v", got)
	}
	if calls != 2 {
		t.Fatalf("缓存过期后读了 %d 次，want 2", calls)
	}
}

func TestSensorReturnsZeroWhenReaderFails(t *testing.T) {
	s := newSensor(func() ([]sample, bool) { return nil, false }, time.Now)
	if got := s.Read(); got != (Reading{}) {
		t.Fatalf("Read() = %+v, want zero", got)
	}
}

func TestSensorConcurrentReads(t *testing.T) {
	var calls atomic.Int32
	s := newSensor(func() ([]sample, bool) {
		calls.Add(1)
		time.Sleep(time.Millisecond)
		return []sample{{"PMU tdie1", 40}}, true
	}, time.Now)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := s.Read(); got.CPU != 40 {
				t.Errorf("Read() = %+v", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("并发读取调用了 %d 次，want 1", calls.Load())
	}
}
