package fan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"vole/internal/core/status/hw"
)

// ServerOptions 配置 helper 服务端；测试里替换 backend、时钟、UID 校验和定时器。
type ServerOptions struct {
	SocketPath     string
	Backend        hw.FanBackend
	Temp           func() float64
	Now            func() time.Time
	AllowedUID     func() (uint32, error)
	Tick           time.Duration
	LeaseTTL       time.Duration
	RestoreRetry   time.Duration
	ShutdownWindow time.Duration
	Logf           func(format string, args ...any)
}

// DefaultServerOptions 是 helper 进程使用的默认配置。
func DefaultServerOptions() ServerOptions {
	return ServerOptions{
		SocketPath:     SocketPath,
		Backend:        hw.NewFanBackend(),
		Temp:           SystemTemp,
		Now:            time.Now,
		AllowedUID:     ConsoleUID,
		Tick:           TickInterval,
		LeaseTTL:       LeaseTTL,
		RestoreRetry:   RestoreRetryInterval,
		ShutdownWindow: ShutdownRestoreWindow,
		Logf:           log.Printf,
	}
}

type session struct {
	conn net.Conn
}

// Server 是常驻 root helper：持有租约、按曲线写 SMC，并在断开/超时/退出时恢复自动。
type Server struct {
	o ServerOptions

	mu             sync.Mutex
	mode           Mode
	owner          *session
	leaseUntil     time.Time
	restorePending bool
	shuttingDown   bool
	fans           []hw.FanInfo
	curves         map[int]*Curve

	ln    net.Listener
	conns map[*session]net.Conn
	wg    sync.WaitGroup
}

func NewServer(o ServerOptions) (*Server, error) {
	if o.SocketPath == "" {
		return nil, errors.New("fan: empty socket path")
	}
	if o.Backend == nil {
		return nil, errors.New("fan: nil backend")
	}
	if o.Temp == nil {
		o.Temp = func() float64 { return 0 }
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.AllowedUID == nil {
		o.AllowedUID = ConsoleUID
	}
	if o.Tick <= 0 {
		o.Tick = TickInterval
	}
	if o.LeaseTTL <= 0 {
		o.LeaseTTL = LeaseTTL
	}
	if o.RestoreRetry <= 0 {
		o.RestoreRetry = RestoreRetryInterval
	}
	if o.ShutdownWindow <= 0 {
		o.ShutdownWindow = ShutdownRestoreWindow
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	return &Server{
		o:      o,
		mode:   ModeAuto,
		curves: map[int]*Curve{},
		conns:  map[*session]net.Conn{},
	}, nil
}

// Serve 监听 socket 并阻塞到 ctx 取消；退出前会尽力恢复自动。
func (s *Server) Serve(ctx context.Context) error {
	ln, err := s.listen()
	if err != nil {
		return err
	}
	s.ln = ln
	defer func() {
		_ = os.Remove(s.o.SocketPath)
	}()
	s.recoverOnStart()

	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		s.acceptLoop()
	}()
	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		s.tickLoop(ctx)
	}()

	<-ctx.Done()
	s.shutdown()
	<-acceptDone
	<-tickDone
	s.wg.Wait()
	return nil
}

func (s *Server) listen() (net.Listener, error) {
	path := s.o.SocketPath
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("fan: %s exists and is not a socket", path)
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Geteuid() {
			return nil, fmt.Errorf("fan: %s is owned by uid %d, not %d", path, sys.Uid, os.Geteuid())
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o666); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return ln, nil
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if s.isShuttingDown() {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return
		}
		if !s.authorized(conn) {
			s.o.Logf("rejected untrusted connection")
			_ = conn.Close()
			continue
		}
		sess := &session{conn: conn}
		s.mu.Lock()
		if s.shuttingDown {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[sess] = conn
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serveConn(sess)
		}()
	}
}

func (s *Server) isShuttingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shuttingDown
}

func (s *Server) authorized(conn net.Conn) bool {
	uid, err := s.o.AllowedUID()
	if err != nil {
		s.o.Logf("allowed uid unavailable: %v", err)
		return false
	}
	peer, ok := peerUID(conn)
	if !ok {
		s.o.Logf("peer credentials failed")
		return false
	}
	return peer == uid
}

func (s *Server) serveConn(sess *session) {
	defer func() {
		_ = sess.conn.Close()
		s.mu.Lock()
		delete(s.conns, sess)
		s.mu.Unlock()
		s.dropSession(sess)
	}()
	dec := json.NewDecoder(sess.conn)
	enc := json.NewEncoder(sess.conn)
	for {
		var req Request
		if err := dec.Decode(&req); err != nil {
			return
		}
		resp := s.handle(sess, req)
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}

func (s *Server) handle(sess *session, req Request) Response {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown {
		return s.errResponse(errors.New("shutting down"))
	}
	switch req.Cmd {
	case CmdStatus:
		fans, err := s.o.Backend.Fans()
		if err != nil && !errors.Is(err, hw.ErrNoFans) {
			return s.errResponse(err)
		}
		s.fans = fans
		return Response{OK: true, Version: HelperVersion, Mode: s.mode, Fans: s.fanStatusLocked()}
	case CmdHold:
		if s.owner == sess && s.mode != ModeAuto {
			s.leaseUntil = s.o.Now().Add(s.o.LeaseTTL)
		}
		return Response{OK: true, Version: HelperVersion, Mode: s.mode, Fans: s.fanStatusLocked()}
	case CmdSet:
		if !req.Mode.Valid() {
			return Response{OK: false, Version: HelperVersion, Mode: s.mode, Error: ErrCodeBadRequest}
		}
		if req.Mode == ModeAuto {
			s.owner = nil
			s.leaseUntil = time.Time{}
			if err := s.applyAutoLocked(); err != nil {
				return s.errResponse(err)
			}
			return Response{OK: true, Version: HelperVersion, Mode: ModeAuto, Fans: s.fanStatusLocked()}
		}
		prevMode, prevOwner, prevLease, prevPending := s.mode, s.owner, s.leaseUntil, s.restorePending
		s.mode = req.Mode
		s.owner = sess
		s.leaseUntil = s.o.Now().Add(s.o.LeaseTTL)
		s.restorePending = false
		s.resetCurvesLocked()
		if err := s.applyManualLocked(req.Mode); err != nil {
			// 没写成功就不留下手动租约：恢复之前的内部状态，之前是自动就顺手写回自动。
			s.mode, s.owner, s.leaseUntil, s.restorePending = prevMode, prevOwner, prevLease, prevPending
			s.resetCurvesLocked()
			if prevMode == ModeAuto {
				if rerr := s.applyAutoLocked(); rerr != nil {
					s.o.Logf("rollback auto restore failed: %v", rerr)
				}
			}
			return s.errResponse(err)
		}
		return Response{OK: true, Version: HelperVersion, Mode: req.Mode, Fans: s.fanStatusLocked()}
	default:
		return Response{OK: false, Version: HelperVersion, Mode: s.mode, Error: ErrCodeUnknownCmd}
	}
}

func (s *Server) errResponse(err error) Response {
	code := ErrCodeSMCFailed
	if errors.Is(err, hw.ErrNoFans) {
		code = ErrCodeNoFans
	}
	return Response{OK: false, Version: HelperVersion, Mode: s.mode, Error: code}
}

func (s *Server) dropSession(sess *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown || s.owner != sess {
		return
	}
	s.owner = nil
	s.leaseUntil = time.Time{}
	if s.mode == ModeAuto {
		return
	}
	s.o.Logf("fan client disconnected; restoring auto")
	if err := s.applyAutoLocked(); err != nil {
		s.o.Logf("auto restore failed: %v", err)
	}
}

func (s *Server) resetCurvesLocked() {
	s.curves = map[int]*Curve{}
}

func (s *Server) applyAutoLocked() error {
	fans, err := s.o.Backend.Fans()
	if err != nil {
		if errors.Is(err, hw.ErrNoFans) {
			s.mode = ModeAuto
			s.owner = nil
			s.leaseUntil = time.Time{}
			s.restorePending = false
			s.fans = nil
			s.resetCurvesLocked()
			return nil
		}
		s.restorePending = true
		return err
	}
	if len(fans) == 0 {
		s.mode = ModeAuto
		s.owner = nil
		s.leaseUntil = time.Time{}
		s.restorePending = false
		s.fans = nil
		s.resetCurvesLocked()
		return nil
	}
	var firstErr error
	for i := range fans {
		if err := s.o.Backend.SetAuto(fans[i].Index); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			fans[i].Manual = false
		}
	}
	if firstErr != nil {
		s.restorePending = true
		return firstErr
	}
	s.mode = ModeAuto
	s.owner = nil
	s.leaseUntil = time.Time{}
	s.restorePending = false
	s.fans = fans
	s.resetCurvesLocked()
	return nil
}

func (s *Server) applyManualLocked(mode Mode) error {
	fans, err := s.o.Backend.Fans()
	if err != nil {
		if errors.Is(err, hw.ErrNoFans) {
			return hw.ErrNoFans
		}
		return err
	}
	if len(fans) == 0 {
		return hw.ErrNoFans
	}
	now := s.o.Now()
	temp := s.o.Temp()
	var firstErr error
	for i, f := range fans {
		if f.Max <= 0 || f.Min > f.Max {
			if firstErr == nil {
				firstErr = fmt.Errorf("fan %d has invalid range [%v, %v]", f.Index, f.Min, f.Max)
			}
			continue
		}
		c, ok := s.curves[f.Index]
		if !ok || c.minRPM != f.Min || c.maxRPM != f.Max {
			c = NewCurve(f.Min, f.Max)
			s.curves[f.Index] = c
		}
		target := c.Target(mode, temp, now)
		if err := s.o.Backend.SetManual(f.Index, target); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		f.Target = target
		f.Manual = true
		fans[i] = f
	}
	s.fans = fans
	return firstErr
}

func (s *Server) fanStatusLocked() []FanStatus {
	if len(s.fans) == 0 {
		return nil
	}
	out := make([]FanStatus, 0, len(s.fans))
	for _, f := range s.fans {
		out = append(out, FanStatus{Index: f.Index, RPM: f.RPM, Min: f.Min, Max: f.Max, Target: f.Target, Manual: f.Manual})
	}
	return out
}

func (s *Server) recoverOnStart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	fans, err := s.o.Backend.Fans()
	if err != nil {
		if !errors.Is(err, hw.ErrNoFans) {
			s.o.Logf("startup fan read failed: %v", err)
		}
		return
	}
	s.fans = fans
	manual := false
	for _, f := range fans {
		if f.Manual {
			manual = true
			break
		}
	}
	if manual {
		s.o.Logf("manual fan mode found on startup; restoring auto")
		if err := s.applyAutoLocked(); err != nil {
			s.o.Logf("startup auto restore failed: %v", err)
		}
	}
}

func (s *Server) tickLoop(ctx context.Context) {
	ticker := time.NewTicker(s.o.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			if !s.shuttingDown {
				s.tickLocked()
			}
			s.mu.Unlock()
		}
	}
}

func (s *Server) tickLocked() {
	if s.restorePending {
		if err := s.applyAutoLocked(); err != nil {
			s.o.Logf("auto restore failed: %v", err)
		}
		return
	}
	if s.mode == ModeAuto {
		return
	}
	if !s.leaseUntil.IsZero() && !s.o.Now().Before(s.leaseUntil) {
		s.o.Logf("fan lease ended; restoring auto")
		s.owner = nil
		s.leaseUntil = time.Time{}
		if err := s.applyAutoLocked(); err != nil {
			s.o.Logf("auto restore failed: %v", err)
		}
		return
	}
	if err := s.applyManualLocked(s.mode); err != nil {
		s.o.Logf("apply %s failed: %v", s.mode, err)
	}
}

func (s *Server) shutdown() {
	s.mu.Lock()
	s.shuttingDown = true
	conns := make([]net.Conn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	if s.ln != nil {
		_ = s.ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	s.restoreAutoBounded()
}

func (s *Server) restoreAutoBounded() {
	deadline := time.Now().Add(s.o.ShutdownWindow)
	for {
		s.mu.Lock()
		err := s.applyAutoLocked()
		s.mu.Unlock()
		if err == nil {
			return
		}
		if !time.Now().Before(deadline) {
			s.o.Logf("shutdown auto restore failed: %v", err)
			return
		}
		time.Sleep(s.o.RestoreRetry)
	}
}
