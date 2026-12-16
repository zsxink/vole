package leftovers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*Env, Roots) {
	t.Helper()
	base := t.TempDir()
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	roots := Roots{Library: filepath.Join(base, "Library"), LocalBin: filepath.Join(base, "bin"), Receipts: filepath.Join(base, "receipts")}
	env := &Env{Home: filepath.Join(base, "home"), Roots: roots, Now: func() time.Time { return time.Unix(1000, 0) }}
	if err := os.MkdirAll(filepath.Join(env.Home, ".Trash"), 0o755); err != nil {
		t.Fatal(err)
	}
	return env, roots
}

func TestScanMicrosoftRewards(t *testing.T) {
	env, roots := fixture(t)
	write(t, filepath.Join(roots.Library, "Application Support/Microsoft/Rewards/data"), "abc")
	write(t, filepath.Join(roots.Library, "Application Support/Microsoft/Sunfish/Updater/Clients/MicrosoftRewards.plist"), `<plist><dict><key>installPath</key><string>/Applications/Microsoft Rewards.app</string></dict></plist>`)
	write(t, filepath.Join(roots.Library, "Application Support/Microsoft/Sunfish/Updater/Clients/SunfishUpdater.plist"), `<plist><dict><key>installPath</key><string>`+filepath.Join(roots.LocalBin, "sunfish-updater")+`</string></dict></plist>`)
	write(t, filepath.Join(roots.LocalBin, "sunfish-updater"), "bin")
	write(t, filepath.Join(roots.Library, "LaunchDaemons/com.microsoft.bing.sunfish.updater.plist"), "plist")
	write(t, filepath.Join(roots.Receipts, "com.microsoft.rewards.desktop.plist"), "plist")
	env.Run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		b, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return nil, err
		}
		// plutil -convert json -o - emits JSON; emulate that for our XML fixtures.
		if strings.Contains(string(b), "installPath") {
			start := strings.Index(string(b), "<string>") + len("<string>")
			end := strings.Index(string(b)[start:], "</string>") + start
			return []byte(`{"installPath":"` + string(b)[start:end] + `"}`), nil
		}
		return b, nil
	}
	items := ScanApp(context.Background(), env, "com.microsoft.rewards.desktop", "/Applications/Microsoft Rewards.app")
	paths := map[string]Item{}
	for _, it := range items {
		paths[it.Path] = it
	}
	must := []string{
		filepath.Join(roots.Library, "Application Support/Microsoft/Rewards"),
		filepath.Join(roots.Library, "Application Support/Microsoft/Sunfish"),
		filepath.Join(roots.LocalBin, "sunfish-updater"),
		filepath.Join(roots.Library, "LaunchDaemons/com.microsoft.bing.sunfish.updater.plist"),
		filepath.Join(roots.Receipts, "com.microsoft.rewards.desktop.plist"),
	}
	for _, p := range must {
		if _, ok := paths[p]; !ok {
			t.Fatalf("missing %s in %#v", p, items)
		}
	}
	if !paths[filepath.Join(roots.Library, "LaunchDaemons/com.microsoft.bing.sunfish.updater.plist")].Admin {
		t.Fatal("system item must be admin")
	}
	if got := paths[filepath.Join(roots.Library, "LaunchDaemons/com.microsoft.bing.sunfish.updater.plist")].LaunchLabel; got != "com.microsoft.bing.sunfish.updater" {
		t.Fatalf("label %q", got)
	}
}

func TestSharedUpdaterKeptWhenOtherClientExists(t *testing.T) {
	env, roots := fixture(t)
	write(t, filepath.Join(roots.Library, "Application Support/Microsoft/Rewards/data"), "abc")
	write(t, filepath.Join(roots.Library, "Application Support/Microsoft/Sunfish/Updater/Clients/Other.plist"), `<plist><dict><key>installPath</key><string>/Applications/Other.app</string></dict></plist>`)
	if err := os.MkdirAll("/Applications/Other.app", 0o755); err != nil {
		_ = err
	}
	// Use a temp existing path instead of touching /Applications.
	other := filepath.Join(env.Home, "Other.app")
	write(t, filepath.Join(other, "Contents/Info.plist"), "x")
	write(t, filepath.Join(roots.Library, "Application Support/Microsoft/Sunfish/Updater/Clients/Other.plist"), `<plist><dict><key>installPath</key><string>`+other+`</string></dict></plist>`)
	env.Run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		b, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return nil, err
		}
		// plutil -convert json -o - emits JSON; emulate that for our XML fixtures.
		if strings.Contains(string(b), "installPath") {
			start := strings.Index(string(b), "<string>") + len("<string>")
			end := strings.Index(string(b)[start:], "</string>") + start
			return []byte(`{"installPath":"` + string(b)[start:end] + `"}`), nil
		}
		return b, nil
	}
	items := ScanApp(context.Background(), env, "com.microsoft.rewards.desktop", "/Applications/Microsoft Rewards.app")
	for _, it := range items {
		if strings.Contains(it.Path, "Sunfish") {
			t.Fatalf("shared Sunfish should be kept: %s", it.Path)
		}
	}
}

func TestCleanUsesOneAdminCall(t *testing.T) {
	env, roots := fixture(t)
	p := filepath.Join(roots.Library, "Application Support/Microsoft/Rewards/data")
	write(t, p, "abc")
	write(t, filepath.Join(roots.Receipts, "com.microsoft.rewards.desktop.plist"), "plist")
	items := ScanApp(context.Background(), env, "com.microsoft.rewards.desktop", "/Applications/No.app")
	if len(items) == 0 {
		t.Fatal("expected item")
	}
	calls := 0
	env.RunAdmin = func(_ context.Context, script string) ([]byte, error) {
		calls++
		if !strings.Contains(script, "pkgutil --forget 'com.microsoft.rewards.desktop'") {
			t.Fatalf("missing pkgutil forget:\n%s", script)
		}
		if strings.Contains(script, "bootout") {
			t.Fatalf("unexpected bootout:\n%s", script)
		}
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
		return []byte("VOLE:0:OK\n"), nil
	}
	res := Clean(context.Background(), env, items)
	if calls != 1 {
		t.Fatalf("admin calls = %d", calls)
	}
	if len(res) != len(items) || !res[0].OK {
		t.Fatalf("results = %#v", res)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("item should be removed")
	}
}
