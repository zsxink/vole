// SPDX-License-Identifier: GPL-3.0-only
// 校验语义参考自 tw93/Mole lib/core/file_ops.sh validate_path_for_deletion（:1160，commit 6d1af75，GPL-3.0），
// 用 Go 重写；比 Mole 更严：路径必须在家目录下，任何一级上级目录是 symlink 都拒绝。

package clean

import (
	"errors"
	"path/filepath"
	"strings"

	"vole/internal/core/fsops"
	"vole/internal/i18n"
)

// deletionRoot 是路径校验的根目录：家目录，或 Darwin 用户缓存 / 临时目录。
func deletionRoot(p string, env *Env) string {
	for _, root := range []string{env.DarwinCache, env.DarwinTemp} {
		if root != "" && strings.HasPrefix(p, root+"/") {
			return root
		}
	}
	return env.Home
}

// validatePath 校验一个要删除的路径。返回的错误是给用户看的原因。
//   - 绝对路径、已规范化（不含 .. 和多余的 /）、不含控制字符；
//   - 必须在家目录下（或在 Darwin 用户缓存 / 临时目录下），且不是关键系统路径；
//   - 每一级上级目录都不能是 symlink：用真实路径比对，防止 ~/Library/Caches 被链到别处后删到别的目录；
//   - 不在保护名单和白名单里。checkName 为 true 时还检查名字本身（真正被删的那一层都要查）；
//     「删内容、留目录」的根目录名字可以受保护（如 ~/Library/Caches/com.apple.dt.Xcode），它的子项逐个再查。
func validatePath(p string, env *Env, checkName bool) error {
	root := deletionRoot(p, env)
	if err := fsops.CheckPath(p, root); err != nil {
		return err
	}
	name := filepath.Base(p)
	// WebKit 网页进程的临时目录名以 com.apple.WebKit.* 开头，实际归属看 + 后面的 bundle id
	if root != env.Home {
		if owner, ok := webkitTempOwner(name); ok {
			name = owner
		}
	}
	if protectedPath(p, env.Home) || (checkName && protectedName(name) && !residueProtectedException(strings.ToLower(name))) {
		return errors.New(i18n.T("在保护名单里"))
	}
	if whitelisted(p, env) {
		return errors.New(i18n.T("在白名单里"))
	}
	return nil
}
