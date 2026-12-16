package fan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// Client 持有到 helper 的持久 Unix socket 连接；手动模式下后台发送 hold 心跳。
type Client struct {
	socket         string
	dialTimeout    time.Duration
	requestTimeout time.Duration
	hbInterval     time.Duration

	mu     sync.Mutex
	conn   net.Conn
	enc    *json.Encoder
	dec    *json.Decoder
	mode   Mode
	hbStop chan struct{}
	closed bool
}

func NewClient(socket string) *Client {
	return &Client{
		socket:         socket,
		dialTimeout:    DialTimeout,
		requestTimeout: RequestTimeout,
		hbInterval:     HeartbeatInterval,
		mode:           ModeAuto,
	}
}

func (c *Client) ensureConnLocked(ctx context.Context) error {
	if c.closed {
		return ErrHelperUnavailable
	}
	if c.conn != nil {
		return nil
	}
	timeout := c.dialTimeout
	if timeout <= 0 {
		timeout = DialTimeout
	}
	if d, ok := ctx.Deadline(); ok {
		if left := time.Until(d); left < timeout {
			timeout = left
		}
	}
	if timeout <= 0 {
		return ErrHelperUnavailable
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrHelperUnavailable, err)
	}
	c.conn = conn
	c.enc = json.NewEncoder(conn)
	c.dec = json.NewDecoder(conn)
	return nil
}

func (c *Client) closeConnLocked() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
	c.conn, c.enc, c.dec = nil, nil, nil
}

func (c *Client) requestLocked(ctx context.Context, req Request) (Response, error) {
	reused := c.conn != nil
	resp, err := c.doRequestLocked(ctx, req)
	// 连接可能指向已重启的 helper（或空闲时被关掉）：命令都是幂等的，换新连接重试一次。
	if err != nil && reused && errors.Is(err, ErrHelperUnavailable) {
		resp, err = c.doRequestLocked(ctx, req)
	}
	return resp, err
}

func (c *Client) doRequestLocked(ctx context.Context, req Request) (Response, error) {
	if err := c.ensureConnLocked(ctx); err != nil {
		return Response{}, err
	}
	timeout := c.requestTimeout
	if timeout <= 0 {
		timeout = RequestTimeout
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := c.conn.SetDeadline(deadline); err != nil {
		c.closeConnLocked()
		return Response{}, fmt.Errorf("%w: %v", ErrHelperUnavailable, err)
	}
	if err := c.enc.Encode(req); err != nil {
		c.closeConnLocked()
		return Response{}, fmt.Errorf("%w: %v", ErrHelperUnavailable, err)
	}
	var resp Response
	if err := c.dec.Decode(&resp); err != nil {
		c.closeConnLocked()
		return Response{}, fmt.Errorf("%w: %v", ErrHelperUnavailable, err)
	}
	_ = c.conn.SetDeadline(time.Time{})
	if !resp.OK {
		return resp, errorForCode(resp.Error)
	}
	return resp, nil
}

// Status 查询 helper 版本、当前模式和风扇状态。
func (c *Client) Status(ctx context.Context) (Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.requestLocked(ctx, Request{Cmd: CmdStatus})
}

// SetMode 切换模式；成功后在手动模式下启动心跳，自动模式下停止心跳。
func (c *Client) SetMode(ctx context.Context, mode Mode) error {
	if !mode.Valid() {
		return ErrBadRequest
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.requestLocked(ctx, Request{Cmd: CmdSet, Mode: mode})
	if err != nil {
		if mode == ModeAuto {
			// 用户已经要求自动：停止再断言手动，避免 helper 恢复后心跳又把它切回手动。
			c.mode = ModeAuto
			c.stopHeartbeatLocked()
		}
		return err
	}
	c.mode = mode
	if mode == ModeAuto {
		c.stopHeartbeatLocked()
	} else {
		c.startHeartbeatLocked()
	}
	return nil
}

func (c *Client) startHeartbeatLocked() {
	if c.closed || c.hbStop != nil {
		return
	}
	stop := make(chan struct{})
	c.hbStop = stop
	interval := c.hbInterval
	if interval <= 0 {
		interval = HeartbeatInterval
	}
	go c.heartbeatLoop(stop, interval)
}

func (c *Client) stopHeartbeatLocked() {
	if c.hbStop != nil {
		close(c.hbStop)
		c.hbStop = nil
	}
}

func (c *Client) heartbeatLoop(stop chan struct{}, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			c.mu.Lock()
			if c.closed || c.mode == ModeAuto {
				c.mu.Unlock()
				return
			}
			resp, err := c.requestLocked(context.Background(), Request{Cmd: CmdHold})
			if err != nil {
				c.closeConnLocked()
				if _, err := c.requestLocked(context.Background(), Request{Cmd: CmdSet, Mode: c.mode}); err != nil {
					c.mu.Unlock()
					continue
				}
			} else if resp.Mode != c.mode {
				// helper 重启/租约到期后已恢复自动：重新切回用户选的模式。
				if _, err := c.requestLocked(context.Background(), Request{Cmd: CmdSet, Mode: c.mode}); err != nil {
					c.mu.Unlock()
					continue
				}
			}
			c.mu.Unlock()
		}
	}
}

// disconnect 断开连接并停止心跳，但允许之后重新连接（移除 helper 后用）。
func (c *Client) disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopHeartbeatLocked()
	c.closeConnLocked()
	c.mode = ModeAuto
}

// Close 关闭连接；helper 收到 EOF 后会恢复自动。之后 Client 不再可用。
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	c.stopHeartbeatLocked()
	if c.conn != nil && c.mode != ModeAuto {
		_ = c.conn.SetDeadline(time.Now().Add(300 * time.Millisecond))
		_ = c.enc.Encode(Request{Cmd: CmdSet, Mode: ModeAuto})
	}
	c.closeConnLocked()
	c.mode = ModeAuto
}
