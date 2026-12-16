package fan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func shortSock(t *testing.T) (dir, sock string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "vc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir, filepath.Join(dir, "fan.sock")
}

func TestClientSetModeAndStatus(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, nil)
	c := NewClient(ts.sock)
	defer c.Close()

	if err := c.SetMode(context.Background(), ModeCool); err != nil {
		t.Fatal(err)
	}
	if f := b.fan(0); !f.Manual {
		t.Fatalf("cool should set manual: %+v", f)
	}
	resp, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Version != HelperVersion || resp.Mode != ModeCool || len(resp.Fans) != 1 || !resp.Fans[0].Manual {
		t.Fatalf("status = %+v", resp)
	}
	if err := c.SetMode(context.Background(), ModeMax); err != nil {
		t.Fatal(err)
	}
	if f := b.fan(0); f.Target != 6550 {
		t.Fatalf("max target = %v", f.Target)
	}
	if err := c.SetMode(context.Background(), ModeAuto); err != nil {
		t.Fatal(err)
	}
	if f := b.fan(0); f.Manual {
		t.Fatalf("auto should clear manual: %+v", f)
	}
	if err := c.SetMode(context.Background(), "bogus"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad mode error = %v", err)
	}
}

func TestClientHeartbeatKeepsLeaseAndCloseRestores(t *testing.T) {
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startTestServer(t, b, temp, func(o *ServerOptions) { o.LeaseTTL = 100 * time.Millisecond })
	c := NewClient(ts.sock)
	c.hbInterval = 30 * time.Millisecond
	if err := c.SetMode(context.Background(), ModeCool); err != nil {
		t.Fatal(err)
	}
	time.Sleep(260 * time.Millisecond)
	if !b.fan(0).Manual {
		t.Fatal("heartbeat should keep manual mode past lease TTL")
	}
	c.Close()
	waitFor(t, time.Second, func() bool { return !b.fan(0).Manual }, "Close should trigger auto restore")
}

func TestClientReconnectsAfterHelperRestart(t *testing.T) {
	_, sock := shortSock(t)
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	mutate := func(o *ServerOptions) { o.LeaseTTL = 100 * time.Millisecond }
	ts1 := startServerAt(t, sock, b, temp, mutate)
	c := NewClient(sock)
	c.hbInterval = 30 * time.Millisecond
	if err := c.SetMode(context.Background(), ModeMax); err != nil {
		t.Fatal(err)
	}
	if err := ts1.stop(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, time.Second, func() bool { return !b.fan(0).Manual }, "old helper shutdown should restore auto")
	_ = startServerAt(t, sock, b, temp, mutate)
	// 心跳发现连接断了，会重连并重新 set max。
	waitFor(t, 2*time.Second, func() bool { return b.fan(0).Manual && b.fan(0).Target == 6550 }, "client should reconnect and reapply manual mode")
	c.Close()
}

func TestClientUnavailable(t *testing.T) {
	_, sock := shortSock(t)
	c := NewClient(sock)
	c.dialTimeout = 50 * time.Millisecond
	if err := c.SetMode(context.Background(), ModeCool); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("SetMode error = %v, want ErrHelperUnavailable", err)
	}
	if _, err := c.Status(context.Background()); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("Status error = %v, want ErrHelperUnavailable", err)
	}
}
