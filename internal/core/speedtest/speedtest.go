// SPDX-License-Identifier: GPL-3.0-only

// Package speedtest 调用 macOS 自带的 networkQuality 测速并解析 JSON 结果。
package speedtest

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
)

const networkQualityBin = "/usr/bin/networkQuality"

// Result 是一次测速的结果。
type Result struct {
	DownloadMbps    float64
	UploadMbps      float64
	LatencyMs       float64 // 空载延迟（base_rtt）
	LoadedLatencyMs float64 // 负载延迟；取不到为 0
}

// Runner 执行外部命令；测试里替换。
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// SpeedTest 运行 networkQuality。
type SpeedTest struct{ run Runner }

// New 创建 SpeedTest；run 为 nil 时用 exec.CommandContext 的 stdout。
func New(run Runner) *SpeedTest {
	if run == nil {
		run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		}
	}
	return &SpeedTest{run: run}
}

type rawResult struct {
	DlThroughput     float64 `json:"dl_throughput"`
	UlThroughput     float64 `json:"ul_throughput"`
	BaseRTT          float64 `json:"base_rtt"`
	Responsiveness   float64 `json:"responsiveness"`
	DlResponsiveness float64 `json:"dl_responsiveness"`
	UlResponsiveness float64 `json:"ul_responsiveness"`
	ErrorCode        int     `json:"error_code"`
	ErrorDomain      string  `json:"error_domain"`
}

// Run 执行一次测速；调用方负责设置超时与取消。
func (s *SpeedTest) Run(ctx context.Context) (Result, error) {
	out, err := s.run(ctx, networkQualityBin, "-c")
	if err != nil {
		return Result{}, err
	}
	var raw rawResult
	if err := json.Unmarshal(out, &raw); err != nil {
		return Result{}, fmt.Errorf("networkQuality: %w", err)
	}
	if raw.ErrorCode != 0 {
		return Result{}, fmt.Errorf("networkQuality: %s (%d)", raw.ErrorDomain, raw.ErrorCode)
	}
	r := Result{
		DownloadMbps: raw.DlThroughput * 8 / 1e6,
		UploadMbps:   raw.UlThroughput * 8 / 1e6,
		LatencyMs:    raw.BaseRTT,
	}
	switch {
	case raw.DlResponsiveness > 0 && raw.UlResponsiveness > 0:
		r.LoadedLatencyMs = (60000/raw.DlResponsiveness + 60000/raw.UlResponsiveness) / 2
	case raw.DlResponsiveness > 0:
		r.LoadedLatencyMs = 60000 / raw.DlResponsiveness
	case raw.UlResponsiveness > 0:
		r.LoadedLatencyMs = 60000 / raw.UlResponsiveness
	case raw.Responsiveness > 0:
		r.LoadedLatencyMs = 60000 / raw.Responsiveness
	}
	return r, nil
}
