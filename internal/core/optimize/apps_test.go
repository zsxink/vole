// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestInstalledApps(t *testing.T) {
	h := newHarness(t)
	h.mkdir("Applications/A.app")
	h.mkdir("Applications/Group/B.app")
	h.mkdir("Applications/.Hidden.app")
	h.mkdir("Applications/.hidden/C.app")
	h.mkdir("Applications/A.app/Contents/Helpers/Inner.app")
	h.mkdir("Applications/d1/d2/d3/d4/D.app")
	h.mkdir("Applications/e1/e2/e3/e4/e5/e6/TooDeep.app")
	if err := os.Symlink(filepath.Join(h.env.Home, "Applications/A.app"), filepath.Join(h.env.Home, "Applications/Link.app")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(h.env.Home, "OtherApps")
	if err := os.MkdirAll(filepath.Join(other, "Z.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.env.AppRoots = append(h.env.AppRoots, other)

	got := installedApps(h.env)
	want := []string{
		filepath.Join(h.env.Home, "Applications/A.app"),
		filepath.Join(h.env.Home, "Applications/Group/B.app"),
		filepath.Join(h.env.Home, "Applications/d1/d2/d3/d4/D.app"),
		filepath.Join(other, "Z.app"),
	}
	sort.Strings(want)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("installedApps = %v，要 %v", got, want)
	}
}

func TestAppMetas(t *testing.T) {
	h := newHarness(t)
	a := h.mkdir("Applications/A.app")
	h.write("Applications/A.app/Contents/Info.plist", "plist")
	b := h.mkdir("Applications/B.app")
	h.write("Applications/B.app/Info.plist", "plist")
	c := h.mkdir("Applications/C.app")

	values := map[string]map[string]string{
		filepath.Join(a, "Contents", "Info.plist"): {
			"CFBundleIdentifier":  "com.example.a",
			"CFBundleDisplayName": "App A",
			"CFBundleName":        "A",
			"CFBundleExecutable":  "A",
		},
		filepath.Join(b, "Info.plist"): {
			"CFBundleIdentifier": "com.example.b",
			"CFBundleName":       "B",
			"CFBundleExecutable": "B",
		},
	}
	h.on("plutil", func(args []string) (string, int, error) {
		if args[0] != "-extract" {
			return "", 1, nil
		}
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

	metas := appMetas(context.Background(), h.env, []string{a, b, c})
	if len(metas) != 3 {
		t.Fatalf("metas = %+v", metas)
	}
	if metas[0].Path != a || metas[0].BundleID != "com.example.a" || metas[0].DisplayName != "App A" || metas[0].Name != "A" || metas[0].Executable != "A" {
		t.Fatalf("meta a = %+v", metas[0])
	}
	if metas[1].Path != b || metas[1].BundleID != "com.example.b" || metas[1].DisplayName != "" || metas[1].Name != "B" || metas[1].Executable != "B" {
		t.Fatalf("meta b = %+v", metas[1])
	}
	if metas[2].Path != c || metas[2].BundleID != "" {
		t.Fatalf("meta c = %+v", metas[2])
	}
	var sawBatch, sawFallback bool
	for _, call := range h.calls("plutil") {
		if call.args[0] == "-extract" && call.args[1] == "CFBundleIdentifier" && len(call.args) == 7 {
			sawBatch = true
		}
		if call.args[0] == "-extract" && call.args[1] == "CFBundleDisplayName" && len(call.args) == 6 {
			sawFallback = true
		}
	}
	if !sawBatch || !sawFallback {
		t.Fatalf("plutil 调用 = %+v", h.calls("plutil"))
	}
}

func TestAppMetasBatchLimit(t *testing.T) {
	h := newHarness(t)
	var apps []string
	for i := 0; i < 65; i++ {
		app := h.mkdir(fmt.Sprintf("Applications/App%02d.app", i))
		h.write(fmt.Sprintf("Applications/App%02d.app/Contents/Info.plist", i), "plist")
		apps = append(apps, app)
	}
	h.on("plutil", func(args []string) (string, int, error) {
		if args[0] != "-extract" {
			return "", 1, nil
		}
		out := make([]string, len(args[5:]))
		for i := range out {
			out[i] = "x"
		}
		return strings.Join(out, "\n") + "\n", 0, nil
	})
	metas := appMetas(context.Background(), h.env, apps)
	if len(metas) != 65 {
		t.Fatalf("len = %d", len(metas))
	}
	var firstBatch, secondBatch int
	for _, call := range h.calls("plutil") {
		if call.args[1] != "CFBundleIdentifier" {
			continue
		}
		switch len(call.args) {
		case 5 + 64:
			firstBatch++
		case 5 + 1:
			secondBatch++
		}
	}
	if firstBatch != 1 || secondBatch != 1 {
		t.Fatalf("批量调用：first=%d second=%d calls=%d", firstBatch, secondBatch, len(h.calls("plutil")))
	}
}

func TestParentID(t *testing.T) {
	cases := map[string]string{
		"com.example.App.helper":  "com.example.App",
		"com.example.App.HELPER":  "com.example.App",
		"com.example.App.daemon":  "com.example.App",
		"com.example.App.agent":   "com.example.App",
		"com.example.App.xpc":     "com.example.App",
		"com.example.App.service": "com.example.App",
		"com.example.App":         "com.example.App",
		"plain":                   "plain",
	}
	for in, want := range cases {
		if got := parentID(in); got != want {
			t.Errorf("parentID(%q) = %q，要 %q", in, got, want)
		}
	}
}

func TestAppMatchesIDAndName(t *testing.T) {
	m := appMeta{
		Path:        "/Applications/Foo Bar.app",
		BundleID:    "com.example.FooBar",
		DisplayName: "Foo Bar",
		Name:        "Foo",
		Executable:  "FooBin",
	}
	for _, id := range []string{
		"com.example.FooBar",
		"com.example.FooBar.helper",
		"com.example.FooBar.HELPER",
		"foobar",
		"com.example.foobar",
		"Foo Bar",
		"foo",
		"FooBin",
	} {
		if !appMatchesID(m, id) {
			t.Errorf("appMatchesID(%q) = false，要 true", id)
		}
	}
	for _, id := range []string{"com.example.other", "Bar", "com.example.FooBar.helper.agent", ""} {
		if appMatchesID(m, id) {
			t.Errorf("appMatchesID(%q) = true，要 false", id)
		}
	}
	for _, name := range []string{"Foo Bar", "foobar", "Foo", "FooBin", "Foo Bin"} {
		if !appNameMatches(m, name) {
			t.Errorf("appNameMatches(%q) = false，要 true", name)
		}
	}
	for _, name := range []string{"Bar", "Other", ""} {
		if appNameMatches(m, name) {
			t.Errorf("appNameMatches(%q) = true，要 false", name)
		}
	}
}

func TestBundleInstalled(t *testing.T) {
	t.Run("mdfind hit", func(t *testing.T) {
		h := newHarness(t)
		h.on("mdfind", func(args []string) (string, int, error) { return "/Applications/X.app\n", 0, nil })
		installed, uncertain := bundleInstalled(context.Background(), h.env, "com.example.App.helper")
		if !installed || uncertain {
			t.Fatalf("installed=%v uncertain=%v", installed, uncertain)
		}
		calls := h.calls("mdfind")
		want := "kMDItemCFBundleIdentifier == 'com.example.App.helper'c || kMDItemCFBundleIdentifier == 'com.example.App'c"
		if len(calls) != 1 || calls[0].args[0] != want {
			t.Fatalf("mdfind 调用 = %+v，要 %q", calls, want)
		}
	})

	t.Run("mdfind failure", func(t *testing.T) {
		h := newHarness(t)
		h.reply("mdfind", "", 1)
		if installed, uncertain := bundleInstalled(context.Background(), h.env, "com.example.x"); installed || !uncertain {
			t.Fatalf("exit 1：installed=%v uncertain=%v", installed, uncertain)
		}
		h2 := newHarness(t)
		h2.on("mdfind", func(args []string) (string, int, error) { return "", -1, errors.New("timeout") })
		if installed, uncertain := bundleInstalled(context.Background(), h2.env, "com.example.x"); installed || !uncertain {
			t.Fatalf("error：installed=%v uncertain=%v", installed, uncertain)
		}
	})

	t.Run("fallback scan hit", func(t *testing.T) {
		h := newHarness(t)
		h.reply("mdfind", "", 0)
		h.write("Applications/Found.app/Contents/Info.plist", "plist")
		h.on("plutil", func(args []string) (string, int, error) {
			if len(args) > 1 && args[0] == "-extract" && args[1] == "CFBundleIdentifier" {
				return "com.example.found\n", 0, nil
			}
			return "", 1, nil
		})
		installed, uncertain := bundleInstalled(context.Background(), h.env, "com.example.found")
		if !installed || uncertain {
			t.Fatalf("installed=%v uncertain=%v", installed, uncertain)
		}
	})

	t.Run("not installed", func(t *testing.T) {
		h := newHarness(t)
		h.reply("mdfind", "", 0)
		h.env.AppRoots = append(h.env.AppRoots, filepath.Join(h.env.Home, "NoSuchRoot"))
		if installed, uncertain := bundleInstalled(context.Background(), h.env, "com.example.none"); installed || uncertain {
			t.Fatalf("installed=%v uncertain=%v", installed, uncertain)
		}
	})

	t.Run("unreadable root", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root 不受权限限制")
		}
		h := newHarness(t)
		h.reply("mdfind", "", 0)
		root := filepath.Join(h.env.Home, "Applications")
		if err := os.Chmod(root, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(root, 0o755)
		if installed, uncertain := bundleInstalled(context.Background(), h.env, "com.example.none"); installed || !uncertain {
			t.Fatalf("installed=%v uncertain=%v", installed, uncertain)
		}
	})
}
