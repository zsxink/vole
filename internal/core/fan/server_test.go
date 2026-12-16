package fan

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"vole/internal/core/status/hw"
)

type fakeBackend struct {
	mu           sync.Mutex
	fans         []hw.FanInfo
	manualCalls  int
	autoCalls    int
	targets      map[int]float64
	setManualErr error
	setAutoErr   error
	fansErr      error
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		fans:    []hw.FanInfo{{Index: 0, Min: 2317, Max: 6550, ModeKey: "F0md"}},
		targets: map[int]float64{},
	}
}

func (f *fakeBackend) Fans() ([]hw.FanInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fansErr != nil {
		return nil, f.fansErr
	}
	out := make([]hw.FanInfo, len(f.fans))
	copy(out, f.fans)
	return out, nil
}

func (f *fakeBackend) SetManual(index int, target float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manualCalls++
	if f.setManualErr != nil {
		return f.setManualErr
	}
	for i := range f.fans {
		if f.fans[i].Index == index {
			f.fans[i].Manual = true
			f.fans[i].Target = target
		}
	}
	f.targets[index] = target
	return nil
}

func (f *fakeBackend) SetAuto(index int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autoCalls++
	if f.setAutoErr != nil {
		return f.setAutoErr
	}
	for i := range f.fans {
		if f.fans[i].Index == index {
			f.fans[i].Manual = false
		}
	}
	return nil
}

func (f *fakeBackend) fan(index int) hw.FanInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.fans {
		if x.Index == index {
			return x
		}
	}
	return hw.FanInfo{}
}

func (f *fakeBackend) counts() (manual, auto int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.manualCalls, f.autoCalls
}

func (f *fakeBackend) setErrors(manual, auto error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setManualErr, f.setAutoErr = manual, auto
}

type tempBox struct {
	mu sync.Mutex
	v  float64
}

func (b *tempBox) get() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.v
}

func (b *tempBox) set(v float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.v = v
}

type testServer struct {
	sock string
	stop func() error
}

func startTestServer(t *testing.T, b *fakeBackend, temp *tempBox, mutate func(*ServerOptions)) *testServer {
	t.Helper()
	// macOS 的 unix socket 路径最长约 104 字节，测试名太长会 bind 失败，用短目录。
	dir, err := os.MkdirTemp("", "vf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return startServerAt(t, filepath.Join(dir, "fan.sock"), b, temp, mutate)
}

func startServerAt(t *testing.T, sock string, b *fakeBackend, temp *tempBox, mutate func(*ServerOptions)) *testServer {
	t.Helper()
	opts := ServerOptions{
		SocketPath:     sock,
		Backend:        b,
		Temp:           temp.get,
		Now:            time.Now,
		AllowedUID:     func() (uint32, error) { return uint32(os.Getuid()), nil },
		Tick:           10 * time.Millisecond,
		LeaseTTL:       120 * time.Millisecond,
		RestoreRetry:   5 * time.Millisecond,
		ShutdownWindow: 200 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&opts)
	}
	srv, err := NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Serve exited early: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("socket not ready")
		}
		time.Sleep(5 * time.Millisecond)
	}

	var once sync.Once
	var stopErr error
	stop := func() error {
		once.Do(func() {
			cancel()
			select {
			case stopErr = <-done:
			case <-time.After(3 * time.Second):
				stopErr = errors.New("Serve did not stop")
			}
		})
		return stopErr
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return &testServer{sock: sock, stop: stop}
}

type rawClient struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
}

func dialTest(t *testing.T, sock string) *rawClient {
	t.Helper()
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return &rawClient{conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}
}

func (c *rawClient) req(t *testing.T, req Request) Response {
	t.Helper()
	_ = c.conn.SetDeadline(time.Now().Add(2 * time.Second))
	if err := c.enc.Encode(req); err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := c.dec.Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func (c *rawClient) close() { _ = c.conn.Close() }

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServerSetModes(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	defer c.close()

	resp := c.req(t, Request{Cmd: CmdStatus})
	if !resp.OK || resp.Version != HelperVersion || resp.Mode != ModeAuto || len(resp.Fans) != 1 || resp.Fans[0].Manual {
		t.Fatalf("status = %+v", resp)
	}

	resp = c.req(t, Request{Cmd: CmdSet, Mode: ModeCool})
	if !resp.OK || resp.Mode != ModeCool || len(resp.Fans) != 1 || !resp.Fans[0].Manual {
		t.Fatalf("set cool = %+v", resp)
	}
	// 60°C：floor 35%，线性 35 + 10/35*65 ≈ 54%，目标 6550*0.54 ≈ 3537。
	f := b.fan(0)
	if !f.Manual || math.Abs(f.Target-3537) > 3 {
		t.Fatalf("cool fan = %+v, want target ~3537", f)
	}

	resp = c.req(t, Request{Cmd: CmdSet, Mode: ModeMax})
	if !resp.OK || resp.Mode != ModeMax {
		t.Fatalf("set max = %+v", resp)
	}
	if f := b.fan(0); !f.Manual || math.Abs(f.Target-6550) > 0.01 {
		t.Fatalf("max fan = %+v, want target 6550", f)
	}

	resp = c.req(t, Request{Cmd: CmdSet, Mode: ModeAuto})
	if !resp.OK || resp.Mode != ModeAuto {
		t.Fatalf("set auto = %+v", resp)
	}
	if f := b.fan(0); f.Manual {
		t.Fatalf("auto fan should be manual=false: %+v", f)
	}
	if _, auto := b.counts(); auto == 0 {
		t.Fatal("SetAuto should be called")
	}

	if resp := c.req(t, Request{Cmd: CmdSet, Mode: "bogus"}); resp.OK || resp.Error != ErrCodeBadRequest {
		t.Fatalf("bad mode = %+v", resp)
	}
	if resp := c.req(t, Request{Cmd: "bogus"}); resp.OK || resp.Error != ErrCodeUnknownCmd {
		t.Fatalf("bad cmd = %+v", resp)
	}
}

func TestServerMultiFan(t *testing.T) {
	b := newFakeBackend()
	b.fans = []hw.FanInfo{
		{Index: 0, Min: 2000, Max: 4000, ModeKey: "F0md"},
		{Index: 1, Min: 3000, Max: 6000, ModeKey: "F1md"},
	}
	temp := &tempBox{v: 90}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	defer c.close()

	resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeCool})
	if !resp.OK || len(resp.Fans) != 2 {
		t.Fatalf("set cool = %+v", resp)
	}
	if f := b.fan(0); !f.Manual || math.Abs(f.Target-4000) > 0.01 {
		t.Fatalf("fan0 = %+v", f)
	}
	if f := b.fan(1); !f.Manual || math.Abs(f.Target-6000) > 0.01 {
		t.Fatalf("fan1 = %+v", f)
	}
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeAuto}); !resp.OK {
		t.Fatalf("set auto = %+v", resp)
	}
	if b.fan(0).Manual || b.fan(1).Manual {
		t.Fatalf("auto should clear both fans")
	}
}

func TestServerReassertsManualMode(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	defer c.close()
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); !resp.OK {
		t.Fatalf("set max = %+v", resp)
	}
	manual, _ := b.counts()
	waitFor(t, time.Second, func() bool {
		m, _ := b.counts()
		return m >= manual+2
	}, "helper should reassert manual mode on every tick")
}

func TestServerDisconnectRestoresAuto(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); !resp.OK {
		t.Fatalf("set max = %+v", resp)
	}
	c.close()
	waitFor(t, time.Second, func() bool { return !b.fan(0).Manual }, "disconnect should restore auto")
}

func TestServerLeaseExpiryRestoresAuto(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, func(o *ServerOptions) { o.LeaseTTL = 80 * time.Millisecond })
	c := dialTest(t, ts.sock)
	defer c.close()
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); !resp.OK {
		t.Fatalf("set max = %+v", resp)
	}
	waitFor(t, time.Second, func() bool { return !b.fan(0).Manual }, "lease expiry should restore auto")
}

func TestServerHoldRenewsLease(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, func(o *ServerOptions) { o.LeaseTTL = 100 * time.Millisecond })
	c := dialTest(t, ts.sock)
	defer c.close()
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeCool}); !resp.OK {
		t.Fatalf("set cool = %+v", resp)
	}
	for i := 0; i < 5; i++ {
		time.Sleep(40 * time.Millisecond)
		resp := c.req(t, Request{Cmd: CmdHold})
		if !resp.OK || resp.Mode != ModeCool {
			t.Fatalf("hold %d = %+v", i, resp)
		}
	}
	if !b.fan(0).Manual {
		t.Fatal("hold should keep manual mode alive past TTL")
	}
	// 停止心跳后租约到期恢复自动
	waitFor(t, time.Second, func() bool { return !b.fan(0).Manual }, "expired lease should restore auto")
}

func TestServerStartupRestoresResidualManual(t *testing.T) {
	b := newFakeBackend()
	b.fans[0].Manual = true
	temp := &tempBox{v: 60}
	startTestServer(t, b, temp, nil)
	waitFor(t, time.Second, func() bool { return !b.fan(0).Manual }, "startup should restore auto")
	if _, auto := b.counts(); auto == 0 {
		t.Fatal("startup should call SetAuto")
	}
}

func TestServerNoFans(t *testing.T) {
	b := newFakeBackend()
	b.fans = nil
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	defer c.close()

	if resp := c.req(t, Request{Cmd: CmdStatus}); !resp.OK || resp.Mode != ModeAuto {
		t.Fatalf("status no fans = %+v", resp)
	}
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeCool}); resp.OK || resp.Error != ErrCodeNoFans {
		t.Fatalf("set cool no fans = %+v", resp)
	}
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeAuto}); !resp.OK {
		t.Fatalf("set auto no fans = %+v", resp)
	}
}

func TestServerSMCError(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	defer c.close()

	b.setErrors(errors.New("denied"), nil)
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); resp.OK || resp.Error != ErrCodeSMCFailed {
		t.Fatalf("smc error = %+v", resp)
	}
	if resp := c.req(t, Request{Cmd: CmdStatus}); resp.Mode != ModeAuto {
		t.Fatalf("failed set should revert to auto: %+v", resp)
	}
	manual, _ := b.counts()
	time.Sleep(60 * time.Millisecond)
	if m, _ := b.counts(); m != manual {
		t.Fatalf("failed set should not keep retrying manual writes: %d -> %d", manual, m)
	}
	if b.fan(0).Manual {
		t.Fatal("failed set should not leave fan manual")
	}
	b.setErrors(nil, nil)
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); !resp.OK {
		t.Fatalf("retry after clearing error = %+v", resp)
	}
}

func TestServerRejectsNonSocketPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-socket")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(ServerOptions{SocketPath: path, Backend: newFakeBackend()})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(context.Background()); err == nil {
		t.Fatal("Serve should refuse a non-socket path")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("existing file should be left alone: %v", err)
	}
}

func TestServerRejectsUnauthorizedUID(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, func(o *ServerOptions) {
		o.AllowedUID = func() (uint32, error) { return uint32(os.Getuid() + 1), nil }
	})
	conn, err := net.DialTimeout("unix", ts.sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	_ = json.NewEncoder(conn).Encode(Request{Cmd: CmdSet, Mode: ModeMax})
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err == nil {
		t.Fatalf("untrusted peer should be disconnected, got %+v", resp)
	}
	if manual, _ := b.counts(); manual != 0 {
		t.Fatalf("untrusted peer should not write SMC, manual calls=%d", manual)
	}
}

func TestServerShutdownRestoresAuto(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := dialTest(t, ts.sock)
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); !resp.OK {
		t.Fatalf("set max = %+v", resp)
	}
	c.close()
	if err := ts.stop(); err != nil {
		t.Fatal(err)
	}
	if b.fan(0).Manual {
		t.Fatal("shutdown should restore auto")
	}
}

func TestServerShutdownBoundedWhenRestoreFails(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, func(o *ServerOptions) { o.ShutdownWindow = 80 * time.Millisecond })
	c := dialTest(t, ts.sock)
	if resp := c.req(t, Request{Cmd: CmdSet, Mode: ModeMax}); !resp.OK {
		t.Fatalf("set max = %+v", resp)
	}
	c.close()
	b.setErrors(nil, errors.New("still denied"))
	start := time.Now()
	if err := ts.stop(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shutdown should be bounded, took %v", elapsed)
	}
}
