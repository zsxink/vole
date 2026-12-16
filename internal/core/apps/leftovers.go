// SPDX-License-Identifier: GPL-3.0-only

package apps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"vole/internal/core/fsops"
	"vole/internal/core/leftovers"
)

// Leftover is one item offered in the post-uninstall cleanup dialog.
type Leftover struct {
	Path        string
	Size        int64
	Title       string
	Group       string
	NeedsAdmin  bool
	Default     bool
	LaunchLabel string
	PackageID   string
	Ident       fsops.Identity
}

// LeftoverResult is the outcome of cleaning one leftover item.
type LeftoverResult struct {
	Item     Leftover
	OK       bool
	Reason   string
	NeedsFDA bool
}

// Leftovers rescans what an uninstalled app left behind. excluded holds user-level paths the user
// explicitly left unchecked before uninstalling; system-level leftovers are always included.
func Leftovers(ctx context.Context, env *Env, app App, installed []App, excluded map[string]bool) []Leftover {
	files := Files(ctx, env, app, installed)
	seen := map[string]bool{}
	var out []Leftover
	for _, f := range files {
		if excluded[f.Path] || f.Kind == KindSystem {
			continue
		}
		if _, err := os.Lstat(f.Path); err != nil {
			continue
		}
		if f.Kind != KindCache && f.Kind != KindData {
			continue
		}
		seen[f.Path] = true
		out = append(out, Leftover{Path: f.Path, Size: f.Size, Title: filepath.Base(f.Path), Group: app.BundleID, Default: true, Ident: f.Ident})
	}
	// System items found by Files plus app-specific rules in the leftovers package.
	var sys []Leftover
	addSys := func(p string, launchLabel, packageID string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		seen[p] = true
		size, _ := fsops.DiskUsage(ctx, p)
		ident, _, _ := fsops.IdentityOf(p)
		sys = append(sys, Leftover{Path: p, Size: size, Title: filepath.Base(p), Group: app.BundleID,
			NeedsAdmin: true, Default: true, LaunchLabel: launchLabel, PackageID: packageID, Ident: ident})
	}
	for _, f := range files {
		if f.Kind != KindSystem {
			continue
		}
		label, pkg := "", ""
		if isReceiptPath(env, f.Path) {
			pkg = receiptPackageID(f.Path)
		} else if strings.HasSuffix(f.Path, ".plist") && strings.Contains(f.Path, "/LaunchDaemons/") {
			label = strings.TrimSuffix(filepath.Base(f.Path), ".plist")
		}
		addSys(f.Path, label, pkg)
	}
	if env.LeftoverRoots != nil {
		rulesEnv := &leftovers.Env{Home: env.Home, Roots: *env.LeftoverRoots, Now: env.Now, Run: env.Run, RunAdmin: env.RunAdmin}
		for _, it := range leftovers.ScanApp(ctx, rulesEnv, app.BundleID, app.Path) {
			addSys(it.Path, it.LaunchLabel, it.PackageID)
		}
	}
	out = append(out, sys...)
	return out
}

func isReceiptPath(env *Env, p string) bool {
	if env.LeftoverRoots == nil || env.LeftoverRoots.Receipts == "" {
		return false
	}
	return strings.HasPrefix(p, filepath.Clean(env.LeftoverRoots.Receipts)+"/")
}

func receiptPackageID(p string) string {
	name := filepath.Base(p)
	name = strings.TrimSuffix(name, ".plist")
	name = strings.TrimSuffix(name, ".bom")
	return name
}

// CleanLeftovers moves user-level leftovers to Trash and performs system-level cleanup with one
// administrator authorization.
func CleanLeftovers(ctx context.Context, env *Env, items []Leftover) []LeftoverResult {
	out := make([]LeftoverResult, len(items))
	var adminItems []leftovers.Item
	var adminIdx []int
	for i, it := range items {
		if it.NeedsAdmin {
			adminItems = append(adminItems, leftovers.Item{Path: it.Path, Admin: true, LaunchLabel: it.LaunchLabel, PackageID: it.PackageID, Ident: it.Ident})
			adminIdx = append(adminIdx, i)
			continue
		}
		if err := fsops.CheckPath(it.Path, env.deletionRoot(it.Path)); err != nil {
			out[i] = LeftoverResult{Item: it, Reason: err.Error()}
			continue
		}
		if err := fsops.MoveToTrash(ctx, env.trashEnv(), it.Path); err != nil {
			out[i] = LeftoverResult{Item: it, Reason: err.Error(), NeedsFDA: errors.Is(err, fsops.ErrFullDiskAccess)}
			continue
		}
		out[i] = LeftoverResult{Item: it, OK: true}
	}
	if len(adminItems) > 0 {
		rulesEnv := &leftovers.Env{Home: env.Home, Now: env.Now, RunAdmin: env.RunAdmin}
		if env.LeftoverRoots != nil {
			rulesEnv.Roots = *env.LeftoverRoots
		} else {
			rulesEnv.Roots = leftovers.DefaultRoots()
		}
		res := leftovers.Clean(ctx, rulesEnv, adminItems)
		for k, i := range adminIdx {
			r := res[k]
			out[i] = LeftoverResult{Item: items[i], OK: r.OK, Reason: r.Reason}
		}
	}
	return out
}
