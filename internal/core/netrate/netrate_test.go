package netrate

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestParseNetstat(t *testing.T) {
	data := []byte(`Name       Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll Drop
lo0        16384 <Link#1>                         87552     0  177746200    87552     0  177746200     0   0
lo0        16384 127           127.0.0.1          87552     -  177746200    87552     -  177746200     -   -
en0        1500  <Link#5>    aa:bb:cc:dd:ee:ff        10     0       5000       20     0       7000     0   0
en0        1500  192.168.1.2  192.168.1.2             10     -       5000       20     -       7000     -   -
utun3*     1500  <Link#9>                             1     0        300        2     0        400     0   0
awdl0      1500  <Link#3>                             0     0          0        0     0          0     0   0
`)
	got := parseNetstat(data)
	want := []Counter{
		{Name: "lo0", In: 177746200, Out: 177746200},
		{Name: "en0", In: 5000, Out: 7000},
		{Name: "utun3", In: 300, Out: 400},
		{Name: "awdl0", In: 0, Out: 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseNetstat=%+v, want %+v", got, want)
	}
}

func TestKeepIface(t *testing.T) {
	for _, name := range []string{"en0", "en4", "eth0"} {
		if !keepIface(name) {
			t.Errorf("%s should be kept", name)
		}
	}
	for _, name := range []string{"lo0", "awdl0", "utun3", "llw0", "bridge0", "gif0", "stf0", "xhc0", "anpi0", "ap1"} {
		if keepIface(name) {
			t.Errorf("%s should be skipped", name)
		}
	}
}

type fakeReader struct {
	counters []Counter
	err      error
	calls    int
}

func (f *fakeReader) Read(context.Context) ([]Counter, error) {
	f.calls++
	return f.counters, f.err
}

func TestSamplerRateAndReset(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	clk := func() time.Time { return now }
	reader := &fakeReader{counters: []Counter{
		{Name: "lo0", In: 1000, Out: 1000},
		{Name: "en0", In: 10000, Out: 5000},
		{Name: "awdl0", In: 999999, Out: 999999},
	}}
	routeCalls := 0
	s := newSampler(reader, func(context.Context) (string, error) { routeCalls++; return "en0", nil }, clk)

	r, err := s.Sample(context.Background())
	if err != nil || r.Valid {
		t.Fatalf("first sample: %+v %v", r, err)
	}
	now = now.Add(2 * time.Second)
	reader.counters = []Counter{
		{Name: "lo0", In: 99999, Out: 99999},
		{Name: "en0", In: 12000, Out: 6000},
		{Name: "awdl0", In: 1, Out: 1},
	}
	r, err = s.Sample(context.Background())
	if err != nil || !r.Valid {
		t.Fatalf("second sample: %+v %v", r, err)
	}
	if r.Down != 1000 || r.Up != 500 {
		t.Fatalf("rate=%+v, want down=1000 up=500", r)
	}
	// 计数器重置：增量记 0
	now = now.Add(time.Second)
	reader.counters = []Counter{{Name: "en0", In: 100, Out: 50}}
	r, _ = s.Sample(context.Background())
	if r.Down != 0 || r.Up != 0 {
		t.Fatalf("reset rate=%+v, want 0", r)
	}
	if routeCalls != 1 {
		t.Fatalf("route should be cached, calls=%d", routeCalls)
	}
}

func TestSamplerTunnelOnly(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	reader := &fakeReader{counters: []Counter{
		{Name: "en0", In: 1000, Out: 1000},
		{Name: "utun3", In: 5000, Out: 7000},
	}}
	s := newSampler(reader, func(context.Context) (string, error) { return "utun3", nil }, func() time.Time { return now })
	if _, err := s.Sample(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	reader.counters = []Counter{
		{Name: "en0", In: 9000, Out: 9000},
		{Name: "utun3", In: 5400, Out: 7300},
	}
	r, err := s.Sample(context.Background())
	if err != nil || !r.Valid {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Down != 400 || r.Up != 300 {
		t.Fatalf("tunnel rate=%+v, want down=400 up=300", r)
	}
}

func TestSamplerReaderError(t *testing.T) {
	wantErr := errors.New("boom")
	s := newSampler(&fakeReader{err: wantErr}, func(context.Context) (string, error) { return "", nil }, time.Now)
	if _, err := s.Sample(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("err=%v, want %v", err, wantErr)
	}
}

func TestRealSample(t *testing.T) {
	if os.Getenv("VOLE_QUICK_SENSORS") == "" {
		t.Skip("set VOLE_QUICK_SENSORS=1 to run netstat")
	}
	s := NewSampler()
	if _, err := s.Sample(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	r, err := s.Sample(context.Background())
	if err != nil || !r.Valid || r.Down < 0 || r.Up < 0 {
		t.Fatalf("real sample: %+v %v", r, err)
	}
	t.Logf("real net rate: %+v", r)
}
