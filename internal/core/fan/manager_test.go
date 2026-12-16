package fan

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startFixedVersionHelper(t *testing.T, sock string, version int) {
	t.Helper()
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				dec := json.NewDecoder(c)
				enc := json.NewEncoder(c)
				var req Request
				for dec.Decode(&req) == nil {
					resp := Response{OK: true, Version: version, Mode: ModeAuto}
					if req.Cmd == CmdSet {
						resp.Mode = req.Mode
					}
					if err := enc.Encode(resp); err != nil {
						return
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
}

func TestInstallAndRemoveScripts(t *testing.T) {
	src := "/tmp/a'b/vole-fan-helper"
	script := installScript(src)
	for _, want := range []string{
		`SRC='/tmp/a'\''b/vole-fan-helper'`,
		"launchctl bootout system/\"$LABEL\"",
		"cp \"$SRC\" \"$HELPER.new\"",
		"chown root:wheel \"$HELPER.new\"",
		"chmod 755 \"$HELPER.new\"",
		"mv -f \"$HELPER.new\" \"$HELPER\"",
		"cat > \"$PLIST\" <<'PLIST_EOF'",
		"launchctl bootstrap system \"$PLIST\"",
		"launchctl kickstart -k system/\"$LABEL\"",
		"echo " + scriptOKMarker,
		HelperPath, PlistPath, Label,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("install script missing %q\n%s", want, script)
		}
	}
	plist := plistContent()
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<string>" + HelperPath + "</string>",
		"<key>RunAtLoad</key>", "<key>KeepAlive</key>",
		"<string>" + LogPath + "</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist missing %q", want)
		}
	}
	rm := removeScript()
	for _, want := range []string{
		"launchctl bootout system/" + Label,
		"rm -f " + shellQuote(PlistPath),
		"rm -f " + shellQuote(HelperPath),
		"rm -f " + shellQuote(SocketPath),
		"echo " + scriptOKMarker,
	} {
		if !strings.Contains(rm, want) {
			t.Errorf("remove script missing %q\n%s", want, rm)
		}
	}
}

func TestScriptSyntax(t *testing.T) {
	dir := t.TempDir()
	for name, script := range map[string]string{
		"install.sh": installScript("/Applications/Vole.app/Contents/Resources/vole-fan-helper"),
		"remove.sh":  removeScript(),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/bin/sh", "-n", path).CombinedOutput(); err != nil {
			t.Fatalf("%s 语法错误：%v\n%s\n%s", name, err, out, script)
		}
	}
}

func TestMapAdminError(t *testing.T) {
	for _, msg := range []string{"execution error: User canceled. (-128)", "Not authorized to send Apple events (-1743)", "User canceled"} {
		if !errors.Is(mapAdminError(errors.New(msg)), ErrCanceled) {
			t.Errorf("%q should map to ErrCanceled", msg)
		}
	}
	other := errors.New("disk full")
	if got := mapAdminError(other); got != other {
		t.Errorf("other error = %v", got)
	}
}

func TestManagerStatusStates(t *testing.T) {
	dir, sock := shortSock(t)
	helperPath := filepath.Join(dir, "vole-fan-helper")
	plistPath := filepath.Join(dir, "plist")
	m := NewManager(ManagerOptions{
		SocketPath: sock, HelperPath: helperPath, PlistPath: plistPath,
		HelperSource: func() (string, error) { return "/bin/true", nil },
		RunAdmin:     func(context.Context, string) ([]byte, error) { return nil, errors.New("should not run") },
		ReadFan:      func() (int, bool) { return 0, false },
	})
	ctx := context.Background()

	if st := m.Status(ctx); st.State != StateNotInstalled {
		t.Fatalf("no files: %+v", st)
	}
	if err := os.WriteFile(helperPath, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(ctx); st.State != StateStopped {
		t.Fatalf("helper file exists but no socket: %+v", st)
	}

	b := newFakeBackend()
	temp := &tempBox{v: 60}
	ts := startServerAt(t, sock, b, temp, nil)
	if st := m.Status(ctx); st.State != StateRunning || st.Version != HelperVersion {
		t.Fatalf("running: %+v", st)
	}
	if err := ts.stop(); err != nil {
		t.Fatal(err)
	}

	startFixedVersionHelper(t, sock, HelperVersion+1)
	if st := m.Status(ctx); st.State != StateOutdated || st.Version != HelperVersion+1 {
		t.Fatalf("outdated: %+v", st)
	}
}

func TestManagerSetModeInstallsOnceAndRemove(t *testing.T) {
	dir, sock := shortSock(t)
	helperPath := filepath.Join(dir, "vole-fan-helper")
	plistPath := filepath.Join(dir, "plist")
	srcFile := filepath.Join(dir, "src-helper")
	if err := os.WriteFile(srcFile, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := newFakeBackend()
	temp := &tempBox{v: 60}
	var stopServer func() error
	var scripts []string
	runAdmin := func(_ context.Context, script string) ([]byte, error) {
		scripts = append(scripts, script)
		if strings.Contains(script, "PLIST_EOF") {
			srv := startServerAt(t, sock, b, temp, nil)
			stopServer = srv.stop
		} else if stopServer != nil {
			if err := stopServer(); err != nil {
				return nil, err
			}
		}
		return []byte(scriptOKMarker + "\n"), nil
	}
	m := NewManager(ManagerOptions{
		SocketPath: sock, HelperPath: helperPath, PlistPath: plistPath,
		HelperSource: func() (string, error) { return srcFile, nil },
		RunAdmin:     runAdmin,
		ReadFan:      func() (int, bool) { return 1, false },
		PollInterval: 10 * time.Millisecond,
		PollTimeout:  time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := m.SetMode(ctx, ModeCool); err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 1 || !strings.Contains(scripts[0], shellQuote(srcFile)) || !strings.Contains(scripts[0], scriptOKMarker) {
		t.Fatalf("install script = %q", scripts)
	}
	if f := b.fan(0); !f.Manual {
		t.Fatalf("cool should be applied: %+v", f)
	}
	if err := m.SetMode(ctx, ModeMax); err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 1 {
		t.Fatalf("second mode change should reuse helper, scripts=%d", len(scripts))
	}
	if f := b.fan(0); f.Target != 6550 {
		t.Fatalf("max target = %v", f.Target)
	}
	if err := m.SetMode(ctx, ModeAuto); err != nil {
		t.Fatal(err)
	}
	if f := b.fan(0); f.Manual {
		t.Fatalf("auto should clear manual: %+v", f)
	}

	// 再次手动后移除：先恢复自动，再跑移除脚本。
	if err := m.SetMode(ctx, ModeCool); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 2 || !strings.Contains(scripts[1], "rm -f") {
		t.Fatalf("remove scripts = %q", scripts)
	}
	if f := b.fan(0); f.Manual {
		t.Fatalf("remove should restore auto first: %+v", f)
	}
	if st := m.Status(ctx); st.State == StateRunning {
		t.Fatalf("helper should not be running after remove: %+v", st)
	}
	m.Close()
}

func TestManagerSetModeAutoWithoutHelper(t *testing.T) {
	dir, sock := shortSock(t)
	srcFile := filepath.Join(dir, "src-helper")
	if err := os.WriteFile(srcFile, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	called := 0
	m := NewManager(ManagerOptions{
		SocketPath: sock, HelperPath: filepath.Join(dir, "h"), PlistPath: filepath.Join(dir, "p"),
		HelperSource: func() (string, error) { return srcFile, nil },
		RunAdmin: func(context.Context, string) ([]byte, error) {
			called++
			return nil, errors.New("execution error: User canceled. (-128)")
		},
		ReadFan: func() (int, bool) { return 1, false },
	})
	if err := m.SetMode(ctx, ModeAuto); err != nil {
		t.Fatalf("auto without helper should be a no-op: %v", err)
	}
	if called != 0 {
		t.Fatalf("should not install helper for already-auto fans, called=%d", called)
	}

	manualM := NewManager(ManagerOptions{
		SocketPath: sock, HelperPath: filepath.Join(dir, "h"), PlistPath: filepath.Join(dir, "p"),
		HelperSource: func() (string, error) { return srcFile, nil },
		RunAdmin: func(context.Context, string) ([]byte, error) {
			called++
			return nil, errors.New("execution error: User canceled. (-128)")
		},
		ReadFan: func() (int, bool) { return 1, true },
	})
	if err := manualM.SetMode(ctx, ModeAuto); !errors.Is(err, ErrCanceled) {
		t.Fatalf("manual fans without helper should ask install and cancel: %v", err)
	}
	if called != 1 {
		t.Fatalf("install should have been attempted once, called=%d", called)
	}
}

func TestManagerInstallCanceledAndMissingSource(t *testing.T) {
	dir, sock := shortSock(t)
	ctx := context.Background()
	m := NewManager(ManagerOptions{
		SocketPath: sock, HelperPath: filepath.Join(dir, "h"), PlistPath: filepath.Join(dir, "p"),
		HelperSource: func() (string, error) { return "/tmp/helper", nil },
		RunAdmin: func(context.Context, string) ([]byte, error) {
			return nil, errors.New("execution error: User canceled. (-128)")
		},
		ReadFan: func() (int, bool) { return 0, false },
	})
	if err := m.Install(ctx); !errors.Is(err, ErrCanceled) {
		t.Fatalf("Install error = %v, want ErrCanceled", err)
	}
	if !m.NeedsInstall() {
		t.Fatal("NeedsInstall should remain true after cancel")
	}

	missing := NewManager(ManagerOptions{
		SocketPath: sock, HelperPath: filepath.Join(dir, "h"), PlistPath: filepath.Join(dir, "p"),
		HelperSource: func() (string, error) { return "", errors.New("not found") },
		RunAdmin:     func(context.Context, string) ([]byte, error) { return nil, errors.New("should not run") },
		ReadFan:      func() (int, bool) { return 0, false },
	})
	if err := missing.Install(ctx); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("Install missing source error = %v, want ErrHelperUnavailable", err)
	}
}
