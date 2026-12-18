package cpumem

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestSensorCPUAndMemory(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	cur := raw{ticks: cpuTicks{user: 10, system: 10, idle: 80}, free: 10, inactive: 20, pageSize: 100, total: 10000}
	calls := 0
	s := newSensor(func() (raw, error) { calls++; return cur, nil }, func() time.Time { return now })
	r := s.Read()
	if r.CPUPercent != -1 || r.MemPercent != 70 {
		t.Fatalf("first read=%+v, want cpu=-1 mem=70", r)
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
	// 1 秒内缓存，不再读
	now = now.Add(500 * time.Millisecond)
	r = s.Read()
	if calls != 1 || r.MemPercent != 70 {
		t.Fatalf("cached read=%+v calls=%d", r, calls)
	}
	now = now.Add(500 * time.Millisecond)
	cur.ticks = cpuTicks{user: 20, system: 15, idle: 165}
	r = s.Read()
	if r.CPUPercent != 15 || r.MemPercent != 70 {
		t.Fatalf("second read=%+v, want cpu=15 mem=70", r)
	}
}

func TestCPUTicksWrap(t *testing.T) {
	prev := cpuTicks{user: 0xfffffff0}
	cur := cpuTicks{user: 0x10}
	got, ok := cpuPercent(prev, cur)
	if !ok || got != 100 {
		t.Fatalf("cpuPercent=%v ok=%v, want 100", got, ok)
	}
	if _, ok := cpuPercent(cur, cur); ok {
		t.Fatal("same ticks should have no percent")
	}
}

func TestMemPercentEdges(t *testing.T) {
	if got := memPercent(50, 60, 100, 100); got != 0 {
		t.Fatalf("available > total: %v, want 0", got)
	}
	if got := memPercent(1, 1, 0, 100); got != -1 {
		t.Fatalf("pageSize=0: %v, want -1", got)
	}
	if got := memPercent(1, 1, 100, 0); got != -1 {
		t.Fatalf("total=0: %v, want -1", got)
	}
}

func TestReadError(t *testing.T) {
	now := time.Now()
	s := newSensor(func() (raw, error) { return raw{}, errors.New("boom") }, func() time.Time { return now })
	r := s.Read()
	if r.CPUPercent != -1 || r.MemPercent != -1 {
		t.Fatalf("error read=%+v, want -1/-1", r)
	}
}

func TestRealReading(t *testing.T) {
	if os.Getenv("VOLE_QUICK_SENSORS") == "" {
		t.Skip("set VOLE_QUICK_SENSORS=1 to read real sensors")
	}
	s := NewSensor()
	r := s.Read()
	if r.MemPercent < 0 || r.MemPercent > 100 {
		t.Fatalf("first real read=%+v", r)
	}
	time.Sleep(1100 * time.Millisecond)
	r = s.Read()
	if r.CPUPercent < 0 || r.CPUPercent > 100 || r.MemPercent < 0 || r.MemPercent > 100 {
		t.Fatalf("second real read=%+v", r)
	}
	t.Logf("real read: %+v", r)
}
