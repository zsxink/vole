// SPDX-License-Identifier: GPL-3.0-only

package speedtest

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

func fakeRun(out string, err error) (Runner, *[][]string) {
	var calls [][]string
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	}, &calls
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.05 }

func TestRunParsesJSON(t *testing.T) {
	run, calls := fakeRun(`{
  "dl_throughput": 194283616,
  "ul_throughput": 34621380,
  "base_rtt": 105.4,
  "responsiveness": 289.03
}`, nil)
	r, err := New(run).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || strings.Join((*calls)[0], " ") != "/usr/bin/networkQuality -c" {
		t.Fatalf("calls = %v", *calls)
	}
	if !near(r.DownloadMbps, 1554.27) || !near(r.UploadMbps, 276.97) || !near(r.LatencyMs, 105.4) || !near(r.LoadedLatencyMs, 207.59) {
		t.Fatalf("result = %+v", r)
	}
}

func TestRunPrefersPhaseResponsiveness(t *testing.T) {
	run, _ := fakeRun(`{"dl_throughput":1000,"ul_throughput":2000,"base_rtt":10,"dl_responsiveness":300,"ul_responsiveness":600,"responsiveness":100}`, nil)
	r, err := New(run).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.LoadedLatencyMs, 150) {
		t.Fatalf("loaded = %v", r.LoadedLatencyMs)
	}
}

func TestRunWithoutResponsiveness(t *testing.T) {
	run, _ := fakeRun(`{"dl_throughput":1000,"ul_throughput":2000,"base_rtt":10}`, nil)
	r, err := New(run).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.LoadedLatencyMs != 0 {
		t.Fatalf("loaded = %v", r.LoadedLatencyMs)
	}
}

func TestRunErrors(t *testing.T) {
	run, _ := fakeRun(`{"error_code":1003,"error_domain":"NetworkQualityErrorDomain"}`, nil)
	if _, err := New(run).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "NetworkQualityErrorDomain") {
		t.Fatalf("err = %v", err)
	}
	run, _ = fakeRun(`not json`, nil)
	if _, err := New(run).Run(context.Background()); err == nil {
		t.Fatal("非 JSON 应报错")
	}
	run, _ = fakeRun("", errors.New("killed"))
	if _, err := New(run).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("err = %v", err)
	}
}
