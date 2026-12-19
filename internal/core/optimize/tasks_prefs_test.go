// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vole/internal/i18n"
)

func TestSpotlightOrphanRules(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "x")
	raw := `["System.iphoneApps","com.apple.Safari","com.example.orphan","Custom.relatedContents","com.example.installed","com.example.Helper.helper"]`
	app := h.mkdir("Applications/Installed.app/Contents")
	values := map[string]map[string]string{filepath.Join(app, "Info.plist"): {"CFBundleIdentifier": "com.example.installed"}}
	h.on("plutil", func(args []string) (string, int, error) {
		if args[0] == "-extract" && len(args) >= 3 && args[1] == "EnabledPreferenceRules" && args[2] == "json" {
			return raw, 0, nil
		}
		// -extract KEY raw -o - <files...>
		key := args[1]
		var out []string
		for _, f := range args[5:] {
			v, ok := values[f][key]
			if !ok {
				return "", 1, nil
			}
			out = append(out, v)
		}
		return strings.Join(out, "\n") + "\n", 0, nil
	})
	h.on("mdfind", func(args []string) (string, int, error) {
		if strings.Contains(args[0], "com.example.installed") || strings.Contains(args[0], "com.example.Helper") {
			return "/Applications/X.app\n", 0, nil
		}
		return "", 0, nil
	})
	h.on("defaults", func(args []string) (string, int, error) {
		if len(args) > 1 && args[0] == "write" {
			h.write("written", strings.Join(args, "\x00"))
			return "", 0, nil
		}
		return "", 0, nil
	})
	c := checkSpotlightOrphanRules(context.Background(), h.env)
	if c.Status != StatusReady || c.snapshot != raw {
		t.Fatalf("check = %+v", c)
	}
	if len(c.Detail) != 1 || c.Detail[0] != "com.example.orphan" {
		t.Fatalf("detail = %v", c.Detail)
	}
	foundExtract := false
	for _, call := range h.calls("plutil") {
		if len(call.args) >= 3 && call.args[0] == "-extract" && call.args[1] == "EnabledPreferenceRules" && call.args[2] == "json" {
			foundExtract = true
		}
		if len(call.args) > 0 && call.args[0] == "-convert" {
			t.Fatalf("不应把整个 plist 转成 JSON（含 data 字段会失败）：%v", call.args)
		}
	}
	if !foundExtract {
		t.Fatalf("plutil 调用 = %+v，应包含 -extract EnabledPreferenceRules json", h.calls("plutil"))
	}
	o := runSpotlightOrphanRules(context.Background(), h.env, c)
	if o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
	written, _ := os.ReadFile(filepath.Join(h.env.Home, "written"))
	args := strings.Split(string(written), "\x00")
	wantArgs := []string{"write", "com.apple.Spotlight", "EnabledPreferenceRules", "-array", "System.iphoneApps", "com.apple.Safari", "Custom.relatedContents", "com.example.installed", "com.example.Helper.helper"}
	if strings.Join(args, "|") != strings.Join(wantArgs, "|") {
		t.Fatalf("defaults 参数 = %v，要 %v", args, wantArgs)
	}
}

func TestSpotlightRunRejectsChangedRules(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "x")
	current := `["com.example.orphan"]`
	h.on("plutil", func(args []string) (string, int, error) {
		if args[0] == "-extract" && len(args) >= 3 && args[1] == "EnabledPreferenceRules" && args[2] == "json" {
			return current, 0, nil
		}
		return "", 1, nil
	})
	h.on("mdfind", func(args []string) (string, int, error) { return "", 0, nil })
	c := checkSpotlightOrphanRules(context.Background(), h.env)
	if c.Status != StatusReady {
		t.Fatalf("check = %+v", c)
	}
	current = `["com.example.orphan","com.example.new"]`
	o := runSpotlightOrphanRules(context.Background(), h.env, c)
	if o.Status != StatusFailed || !strings.Contains(o.Note, "规则已变化") {
		t.Fatalf("outcome = %+v", o)
	}
	if len(h.calls("defaults")) != 0 {
		t.Fatal("规则变化时不应写 defaults")
	}
}

func TestSpotlightCheckCorruptPlist(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "garbage")
	h.on("plutil", func(args []string) (string, int, error) {
		return "Property List error: Unexpected character at line 1", 1, nil
	})
	if c := checkSpotlightOrphanRules(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取 Spotlight 规则") {
		t.Fatalf("check = %+v", c)
	}
}

func TestSpotlightCheckMissingKey(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "x")
	h.on("plutil", func(args []string) (string, int, error) {
		return "Could not extract value, error: No value at that key path or invalid key path: EnabledPreferenceRules", 1, nil
	})
	if c := checkSpotlightOrphanRules(context.Background(), h.env); c.Status != StatusUnchanged || c.Note != i18n.T("没有 Spotlight 孤立规则") {
		t.Fatalf("check = %+v", c)
	}
}

func TestPreventNetworkDsstore(t *testing.T) {
	h := newHarness(t)
	h.on("defaults", func(args []string) (string, int, error) {
		if args[0] == "write" {
			return "", 0, nil
		}
		switch args[2] {
		case "DSDontWriteNetworkStores":
			return "1\n", 0, nil
		case "DSDontWriteUSBStores":
			return "", 1, nil
		}
		return "", 1, nil
	})
	c := checkPreventNetworkDsstore(context.Background(), h.env)
	if c.Status != StatusReady || len(c.Detail) != 1 || c.Detail[0] != "DSDontWriteUSBStores" {
		t.Fatalf("check = %+v", c)
	}
	o := runPreventNetworkDsstore(context.Background(), h.env, c)
	if o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
	w := h.calls("defaults")
	last := w[len(w)-1].args
	if strings.Join(last, " ") != "write com.apple.desktopservices DSDontWriteUSBStores -bool true" {
		t.Fatalf("defaults 调用 = %v", last)
	}
}

func TestLegacyOverridesAudit(t *testing.T) {
	h := newHarness(t)
	h.on("defaults", func(args []string) (string, int, error) {
		if args[0] == "read" && args[len(args)-1] == "NSAppSleepDisabled" {
			return "1\n", 0, nil
		}
		if args[0] == "delete" {
			return "", 0, nil
		}
		return "", 1, nil
	})
	c := checkLegacyOverridesAudit(context.Background(), h.env)
	if c.Status != StatusReady || len(c.Detail) != 1 {
		t.Fatalf("check = %+v", c)
	}
	o := runLegacyOverridesAudit(context.Background(), h.env, c)
	if o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
	if got := strings.Join(h.calls("defaults")[len(h.calls("defaults"))-1].args, " "); got != "delete -g NSAppSleepDisabled" {
		t.Fatalf("delete = %s", got)
	}
}

func TestSharedFileListPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限限制")
	}
	h := newHarness(t)
	root := h.mkdir("Library/Application Support/com.apple.sharedfilelist")
	os.Chmod(root, 0)
	defer os.Chmod(root, 0o755)
	if c := checkSharedFileListRepair(context.Background(), h.env); c.Status != StatusUnavailable || !strings.Contains(c.Note, "完全磁盘访问") {
		t.Fatalf("check = %+v", c)
	}
}

func TestSharedFileListRepair(t *testing.T) {
	h := newHarness(t)
	bad := h.write("Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.FavoriteItems.sfl3", "bad")
	good := h.write("Library/Application Support/com.apple.sharedfilelist/ApplicationRecentDocuments/x.sfl2", "bad")
	h.on("plutil", func(args []string) (string, int, error) {
		for _, a := range args[1:] {
			if a == bad {
				return "bad", 1, nil
			}
		}
		return "OK", 0, nil
	})
	c := checkSharedFileListRepair(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != bad {
		t.Fatalf("check = %+v", c)
	}
	if o := runSharedFileListRepair(context.Background(), h.env, c); o.Status != StatusApplied {
		t.Fatalf("outcome = %+v", o)
	}
	if _, err := os.Lstat(good); err != nil {
		t.Fatal("ApplicationRecentDocuments 不应处理")
	}
}
