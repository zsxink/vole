// SPDX-License-Identifier: GPL-3.0-only

// Package leftovers finds and removes system-level files left behind by uninstalled apps.
// Deletion needs administrator rights, so all selected system items are handled by one osascript prompt.
package leftovers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"vole/internal/core/fsops"
)

// Roots lets tests point system paths at a temporary directory.
type Roots struct {
	Library  string // /Library
	LocalBin string // /usr/local/bin
	Receipts string // /private/var/db/receipts
}

func DefaultRoots() Roots {
	return Roots{Library: "/Library", LocalBin: "/usr/local/bin", Receipts: "/private/var/db/receipts"}
}

// Env is the environment used for scanning and cleaning.
type Env struct {
	Home     string
	Roots    Roots
	Now      func() time.Time
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error)
	RunAdmin func(ctx context.Context, script string) ([]byte, error)
}

// Item is one system-level leftover. Path is the file or directory moved to the Trash.
type Item struct {
	Path        string
	Title       string
	Group       string // bundle id shown in the clean tab group
	Size        int64
	Admin       bool
	LaunchLabel string // system LaunchDaemon label to boot out before moving
	PackageID   string // pkgutil receipt package id to forget before moving
	Ident       fsops.Identity
}

type rule struct {
	bundleID       string
	paths          []string          // relative to Library
	localBin       []string          // relative to LocalBin
	packages       []string          // receipt package ids
	shared         []string          // paths relative to Library that are shared with other clients
	sharedBins     []string          // relative to LocalBin
	sharedLaunch   map[string]string // daemon plist relative to Library -> label
	sharedPackages []string
}

var rules = []rule{{
	bundleID: "com.microsoft.rewards.desktop",
	paths:    []string{"Application Support/Microsoft/Rewards"},
	packages: []string{"com.microsoft.rewards.desktop"},
	shared: []string{
		"Application Support/Microsoft/Sunfish",
		"Logs/Microsoft/Sunfish",
	},
	sharedBins: []string{"sunfish-updater", "sunfish-updater-launcher"},
	sharedLaunch: map[string]string{
		"LaunchDaemons/com.microsoft.bing.sunfish.updater.plist": "com.microsoft.bing.sunfish.updater",
	},
	sharedPackages: []string{"com.microsoft.bing.sunfish.updater"},
}}

// ScanAll returns system-level leftovers for every known uninstalled app rule.
func ScanAll(ctx context.Context, env *Env) []Item {
	var out []Item
	for _, r := range rules {
		out = append(out, scanRule(ctx, env, r, "")...)
	}
	return out
}

// ScanApp returns system-level leftovers for an uninstalled app. appPath is used only to
// decide whether a shared updater is still needed by another client.
func ScanApp(ctx context.Context, env *Env, bundleID, appPath string) []Item {
	for _, r := range rules {
		if !strings.EqualFold(r.bundleID, bundleID) {
			continue
		}
		return scanRule(ctx, env, r, appPath)
	}
	return nil
}

func scanRule(ctx context.Context, env *Env, r rule, appPath string) []Item {
	var out []Item
	add := func(p string, admin bool, label, pkg string, group string) {
		p = filepath.Clean(p)
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		if !validPath(env, p) {
			return
		}
		ident, _, _ := fsops.IdentityOf(p)
		size, _ := fsops.DiskUsage(ctx, p)
		out = append(out, Item{Path: p, Title: r.bundleID, Group: group, Size: size, Admin: admin,
			LaunchLabel: label, PackageID: pkg, Ident: ident})
	}
	for _, rel := range r.paths {
		add(filepath.Join(env.Roots.Library, rel), true, "", "", r.bundleID)
	}
	for _, pkg := range r.packages {
		add(filepath.Join(env.Roots.Receipts, pkg+".plist"), true, "", pkg, r.bundleID)
		add(filepath.Join(env.Roots.Receipts, pkg+".bom"), true, "", pkg, r.bundleID)
	}
	if sharedNeeded(ctx, env, r, appPath) {
		return out
	}
	for _, rel := range r.shared {
		add(filepath.Join(env.Roots.Library, rel), true, "", "", r.bundleID)
	}
	for _, rel := range r.sharedBins {
		add(filepath.Join(env.Roots.LocalBin, rel), true, "", "", r.bundleID)
	}
	for rel, label := range r.sharedLaunch {
		add(filepath.Join(env.Roots.Library, rel), true, label, "", r.bundleID)
	}
	for _, pkg := range r.sharedPackages {
		add(filepath.Join(env.Roots.Receipts, pkg+".plist"), true, "", pkg, r.bundleID)
		add(filepath.Join(env.Roots.Receipts, pkg+".bom"), true, "", pkg, r.bundleID)
	}
	return out
}

// sharedNeeded: a shared updater stays if another client's installPath still exists.
func sharedNeeded(ctx context.Context, env *Env, r rule, appPath string) bool {
	dir := filepath.Join(env.Roots.Library, "Application Support", "Microsoft", "Sunfish", "Updater", "Clients")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	cleanApp := filepath.Clean(appPath)
	other := false
	for _, e := range entries {
		if !strings.HasSuffix(strings.ToLower(e.Name()), ".plist") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		out, err := env.Run(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", p)
		if err != nil {
			other = true // unreadable client manifest: keep shared files
			continue
		}
		var m struct {
			InstallPath string `json:"installPath"`
		}
		if json.Unmarshal(out, &m) != nil || m.InstallPath == "" {
			other = true
			continue
		}
		ip := filepath.Clean(m.InstallPath)
		if ip == cleanApp {
			continue
		}
		// Ignore the updater's own launcher path and stale paths that no longer exist.
		if ip == filepath.Join(env.Roots.LocalBin, "sunfish-updater") || ip == "/usr/local/bin/sunfish-updater" {
			continue
		}
		if _, err := os.Stat(ip); err == nil {
			other = true
		}
	}
	return other
}

func validPath(env *Env, p string) bool {
	if p == "" || !filepath.IsAbs(p) || p != filepath.Clean(p) || strings.ContainsAny(p, "\x00\r\n") {
		return false
	}
	under := func(root string) bool {
		return root != "" && strings.HasPrefix(p, filepath.Clean(root)+"/")
	}
	// receipts 在 /private/var/db 下，CriticalPath 会把它当关键路径拦掉；但 receipts 是明确要清理的
	// 系统残留（配合 pkgutil --forget），只放行 receipts 目录的直接子项，/private/var/db 其余路径仍受保护。
	inReceipts := under(env.Roots.Receipts) && filepath.Dir(p) == filepath.Clean(env.Roots.Receipts)
	if !inReceipts && fsops.CriticalPath(p, env.Home) {
		return false
	}
	if !under(env.Roots.Library) && !under(env.Roots.LocalBin) && !under(env.Roots.Receipts) {
		return false
	}
	parent := filepath.Dir(p)
	if real, err := filepath.EvalSymlinks(parent); err != nil || real != parent {
		return false
	}
	return true
}

// Result is the outcome of one admin cleanup request.
type Result struct {
	Item   Item
	OK     bool
	Reason string
}

// Clean moves admin items to the user's Trash after stopping launch daemons and forgetting packages.
// One RunAdmin invocation covers all valid items, so macOS asks for the password once.
func Clean(ctx context.Context, env *Env, items []Item) []Result {
	if env.Now == nil {
		env.Now = time.Now
	}
	out := make([]Result, len(items))
	var valid []Item
	var idx []int
	for i, it := range items {
		if !it.Admin {
			out[i] = Result{Item: it, Reason: "not a system item"}
			continue
		}
		if !validPath(env, it.Path) {
			out[i] = Result{Item: it, Reason: "invalid path"}
			continue
		}
		ident, _, err := fsops.IdentityOf(it.Path)
		if err != nil {
			out[i] = Result{Item: it, OK: true} // already gone
			continue
		}
		if it.Ident != (fsops.Identity{}) && ident != it.Ident {
			out[i] = Result{Item: it, Reason: "path changed since scanning"}
			continue
		}
		valid = append(valid, it)
		idx = append(idx, i)
	}
	if len(valid) == 0 {
		return out
	}
	if env.RunAdmin == nil {
		for _, i := range idx {
			out[i] = Result{Item: items[i], Reason: "administrator access unavailable"}
		}
		return out
	}
	script := buildScript(env, valid)
	data, err := env.RunAdmin(ctx, script)
	if err != nil {
		for _, i := range idx {
			out[i] = Result{Item: items[i], Reason: err.Error()}
		}
		return out
	}
	status := map[int]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "VOLE:") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) != 3 {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(parts[1], "%d", &n); err == nil {
			status[n] = parts[2]
		}
	}
	for k, i := range idx {
		switch status[k] {
		case "OK", "GONE":
			out[i] = Result{Item: items[i], OK: true}
		default:
			reason := "move to Trash failed"
			if err != nil {
				reason = err.Error()
			}
			out[i] = Result{Item: items[i], Reason: reason}
		}
	}
	return out
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func buildScript(env *Env, items []Item) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	trash := filepath.Join(env.Home, ".Trash")
	b.WriteString("/bin/mkdir -p " + shellQuote(trash) + " >/dev/null 2>&1 || true\n")
	owner := shellQuote(fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()))
	b.WriteString("/usr/sbin/chown " + owner + " " + shellQuote(trash) + " >/dev/null 2>&1 || true\n")
	stamp := env.Now().UnixNano()
	for i, it := range items {
		if it.LaunchLabel != "" {
			b.WriteString("/bin/launchctl bootout " + shellQuote("system/"+it.LaunchLabel) + " >/dev/null 2>&1 || true\n")
		}
		if it.PackageID != "" {
			b.WriteString("/usr/sbin/pkgutil --forget " + shellQuote(it.PackageID) + " >/dev/null 2>&1 || true\n")
		}
		p := shellQuote(it.Path)
		base := filepath.Base(it.Path)
		dst := shellQuote(filepath.Join(trash, fmt.Sprintf("%s.vole.%d.%d", base, stamp, i)))
		// 脚本以管理员（root）身份运行，移进用户废纸篓后要把属主改回当前用户，否则用户删不掉（尤其目录）。
		b.WriteString(fmt.Sprintf("if [ -e %s ] || [ -L %s ]; then if /bin/mv %s %s >/dev/null 2>&1; then /usr/sbin/chown -R -h %s %s >/dev/null 2>&1 || true; echo 'VOLE:%d:OK'; else echo 'VOLE:%d:FAIL'; fi; else echo 'VOLE:%d:GONE'; fi\n", p, p, p, dst, owner, dst, i, i, i))
	}
	b.WriteString("exit 0\n")
	return b.String()
}

// RunAdminScript runs a generated script with administrator privileges via osascript.
func RunAdminScript(ctx context.Context, script string) ([]byte, error) {
	f, err := os.CreateTemp("", "vole-clean-*.sh")
	if err != nil {
		return nil, err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	escaped := strings.ReplaceAll(name, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	applescript := fmt.Sprintf(`do shell script "/bin/sh " & quoted form of "%s" with administrator privileges`, escaped)
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", applescript)
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return []byte(out.String()), fmt.Errorf("%s", msg)
	}
	return []byte(out.String()), nil
}
