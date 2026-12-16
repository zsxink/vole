package sysenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeAccess(t *testing.T) {
	dir := t.TempDir()
	readable := filepath.Join(dir, "readable")
	missing := filepath.Join(dir, "missing")
	if err := os.WriteFile(readable, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := probeAccess([]string{missing, readable}); got != AccessGranted {
		t.Fatalf("能打开应判为已授权，得到 %v", got)
	}
	if got := probeAccess([]string{missing}); got != AccessUnknown {
		t.Fatalf("路径都不存在应判为未知，得到 %v", got)
	}
	if os.Geteuid() != 0 {
		locked := filepath.Join(dir, "locked")
		if err := os.WriteFile(locked, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
		if got := probeAccess([]string{missing, locked, readable}); got != AccessDenied {
			t.Fatalf("权限被拒应判为未授权，得到 %v", got)
		}
	}
}

func TestFDACandidatesFallBackToSystemTCC(t *testing.T) {
	home := t.TempDir()
	want := map[string]bool{
		filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db"): false,
		"/Library/Application Support/com.apple.TCC/TCC.db":                              false,
	}
	for _, p := range fdaProbes(home) {
		if _, ok := want[p]; ok {
			want[p] = true
		}
	}
	for p, seen := range want {
		if !seen {
			t.Fatalf("探测路径缺少 %s：%v", p, fdaProbes(home))
		}
	}
	if got := fdaProbes(""); len(got) == 0 || got[0] != "/Library/Application Support/com.apple.TCC/TCC.db" {
		t.Fatalf("没有 home 时也应探测系统 TCC.db：%v", got)
	}
}
