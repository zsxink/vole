// Package netrate 读取系统网卡字节计数并计算实时网速。
package netrate

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Counter 是一个接口的累计字节计数。
type Counter struct {
	Name    string
	In, Out uint64
}

// Rate 是一次采样得到的网速（字节/秒）。Valid=false 表示还没有基线。
type Rate struct {
	Down, Up float64
	Valid    bool
}

// Reader 返回各接口的累计字节计数。
type Reader interface {
	Read(ctx context.Context) ([]Counter, error)
}

// Sampler 保存上次计数，按经过时间计算速率。
type Sampler struct {
	reader Reader
	route  func(context.Context) (string, error)
	now    func() time.Time

	prev    map[string]Counter
	prevAt  time.Time
	routeIf string
	routeAt time.Time
}

// NewSampler 使用系统 netstat / route 创建采样器。
func NewSampler() *Sampler { return newSampler(cmdReader{}, defaultRoute, time.Now) }

func newSampler(r Reader, route func(context.Context) (string, error), now func() time.Time) *Sampler {
	return &Sampler{reader: r, route: route, now: now}
}

// Sample 读一次计数并返回相对上次的速率；第一次只建立基线。
func (s *Sampler) Sample(ctx context.Context) (Rate, error) {
	counters, err := s.reader.Read(ctx)
	if err != nil {
		return Rate{}, err
	}
	now := s.now()
	if s.routeAt.IsZero() || now.Sub(s.routeAt) >= 10*time.Second {
		s.routeIf, _ = s.route(ctx)
		s.routeAt = now
	}
	tunnel := tunnelIface(s.routeIf)
	var down, up float64
	dt := 0.0
	valid := !s.prevAt.IsZero() && now.After(s.prevAt)
	if valid {
		dt = now.Sub(s.prevAt).Seconds()
		for _, c := range counters {
			if tunnel {
				if c.Name != s.routeIf {
					continue
				}
			} else if !keepIface(c.Name) {
				continue
			}
			p, ok := s.prev[c.Name]
			if !ok {
				continue
			}
			if c.In >= p.In {
				down += float64(c.In - p.In)
			}
			if c.Out >= p.Out {
				up += float64(c.Out - p.Out)
			}
		}
	}
	next := make(map[string]Counter, len(counters))
	for _, c := range counters {
		next[c.Name] = c
	}
	s.prev, s.prevAt = next, now
	if !valid || dt <= 0 {
		return Rate{}, nil
	}
	return Rate{Down: down / dt, Up: up / dt, Valid: true}, nil
}

// parseNetstat 解析 netstat -ibdnW 的链路级行（Network 列是 <Link#N>）。
func parseNetstat(data []byte) []Counter {
	var out []Counter
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 11 {
			continue
		}
		link := false
		for _, f := range fields[:min(len(fields), 4)] {
			if strings.HasPrefix(f, "<Link#") {
				link = true
				break
			}
		}
		if !link {
			continue
		}
		// 最后 8 列固定是 Ipkts Ierrs Ibytes Opkts Oerrs Obytes Coll Drop；
		// Address 列可能为空（lo0）或是一个 MAC（en0），所以不能按固定下标取。
		n := len(fields)
		inBytes, err1 := strconv.ParseUint(fields[n-6], 10, 64)
		outBytes, err2 := strconv.ParseUint(fields[n-3], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, Counter{Name: strings.TrimSuffix(fields[0], "*"), In: inBytes, Out: outBytes})
	}
	return out
}

var noisePrefixes = []string{"lo", "awdl", "utun", "llw", "bridge", "gif", "stf", "xhc", "anpi", "ap"}

func keepIface(name string) bool {
	for _, p := range noisePrefixes {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return true
}

func tunnelIface(name string) bool {
	for _, p := range []string{"utun", "tun", "ipsec", "ppp"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

type cmdReader struct{}

func (cmdReader) Read(ctx context.Context) ([]Counter, error) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/netstat", "-ibdnW").Output()
	if err != nil {
		return nil, fmt.Errorf("netstat: %w", err)
	}
	return parseNetstat(out), nil
}

func defaultRoute(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "/sbin/route", "-n", "get", "default").Output()
	if err != nil {
		return "", fmt.Errorf("route: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, val, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(key) == "interface" {
			if iface := strings.TrimSpace(val); iface != "" {
				return iface, nil
			}
		}
	}
	return "", errors.New("route: no default interface")
}
