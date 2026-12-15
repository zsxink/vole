// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"vole/internal/i18n"
)

// installedIndex 是已安装（以及正在运行）的 app 的 bundle id 索引，全部小写。
type installedIndex struct {
	ids    map[string]bool // 完整 bundle id
	vendor map[string]bool // 每个 id 的前两段，如 com.vendor（Group Containers 判断用）
}

// scanInstalled 扫 AppRoots 下已安装 app 的 bundle id。不存在的根目录忽略；根目录读不了或一个 app 都没扫到时报错。
func scanInstalled(ctx context.Context, env *Env) (*installedIndex, error) {
	ix := &installedIndex{ids: map[string]bool{}, vendor: map[string]bool{}}
	for _, root := range env.AppRoots {
		root = filepath.Clean(root)
		if _, err := os.Stat(root); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		base := strings.Count(root, string(filepath.Separator))
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == root {
					return err
				}
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if p == root {
				return nil
			}
			name := d.Name()
			isApp := strings.HasSuffix(strings.ToLower(name), ".app")
			if strings.HasPrefix(name, ".") && !isApp {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if isApp && (d.IsDir() || d.Type()&fs.ModeSymlink != 0) {
				if id, err := readBundleID(ctx, env, p); err == nil && id != "" {
					ix.add(id)
				}
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() && strings.Count(p, string(filepath.Separator))-base >= 3 {
				return fs.SkipDir
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if len(ix.ids) == 0 {
		return nil, errors.New(i18n.T("没有找到已安装的 app，无法判断卸载残留"))
	}
	return ix, nil
}

func (ix *installedIndex) add(id string) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return
	}
	ix.ids[id] = true
	parts := strings.Split(id, ".")
	if len(parts) >= 2 {
		ix.vendor[parts[0]+"."+parts[1]] = true
	}
}

// readBundleID 读 .app 的 CFBundleIdentifier。
func readBundleID(ctx context.Context, env *Env, appPath string) (string, error) {
	out, err := env.Run(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-",
		filepath.Join(appPath, "Contents", "Info.plist"))
	if err != nil {
		return "", err
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		return "", err
	}
	s, _ := m["CFBundleIdentifier"].(string)
	return strings.TrimSpace(s), nil
}

// owns 报告候选 id 是否属于已安装 app：相等或互为父子 bundle id（com.foo.app 与 com.foo.app.helper）。
func (ix *installedIndex) owns(id string) bool {
	id = strings.ToLower(id)
	if ix.ids[id] {
		return true
	}
	for inst := range ix.ids {
		if strings.HasPrefix(id, inst+".") || strings.HasPrefix(inst, id+".") {
			return true
		}
	}
	return false
}

// ownsGroup 在 owns 之外，Group Containers 再按厂商前两段放宽（group 共享容器经常不叫 app 自己的 bundle id）。
func (ix *installedIndex) ownsGroup(id string) bool {
	if ix.owns(id) {
		return true
	}
	parts := strings.Split(strings.ToLower(id), ".")
	return len(parts) >= 2 && ix.vendor[parts[0]+"."+parts[1]]
}
