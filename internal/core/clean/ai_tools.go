// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"vole/internal/i18n"
)

// aiToolRules 是独立「AI 工具清理与维护」页的规则：现有 aiRules() + 后续任务在末尾追加的新规则。
func aiToolRules() []Rule {
	return aiRules()
}

// AIToolRules 按规则顺序返回 AI 页面的规则（界面按它聚合）。
func AIToolRules() []Rule {
	return aiToolRules()
}

func aiToolsCategory() CategoryDef {
	return CategoryDef{ID: CatAI, Title: i18n.T("AI 工具清理与维护"), Rules: aiToolRules()}
}

// ScanAITools 只扫描 AI 页面这一个类别（CatAI）。
func ScanAITools(ctx context.Context, env *Env, opts ScanOptions) (*ScanResult, error) {
	return ScanWith(ctx, env, ScanOptions{Categories: []CategoryDef{aiToolsCategory()}, Progress: opts.Progress})
}

// aiToolCacheLeaves 是 ~/Library/Application Support/Codex 下由 AI 页面清理的缓存叶子目录。
var aiToolCacheLeaves = []string{"component_crx_cache", "WasmTtsEngine", "GraphiteDawnCache"}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// aiCleanException 报告路径是否是 AI 页面要清理的精确路径；protectedPath 对它放行。
func aiCleanException(p, home string) bool {
	return codexCacheLeafException(p, home) || claudeSessionException(p, home) || codexSessionException(p, home)
}

// codexCacheLeafException 放行 Codex 的三个叶子缓存目录及其子项，Codex 其余数据仍受保护。
func codexCacheLeafException(p, home string) bool {
	for _, leaf := range aiToolCacheLeaves {
		root := filepath.Join(home, "Library", "Application Support", "Codex", leaf)
		if p == root || strings.HasPrefix(p, root+"/") {
			return true
		}
	}
	return false
}

// claudeSessionException 放行 ~/.claude/projects/<项目>/<uuid>.jsonl，
// 以及旁边有同名 .jsonl 的会话目录 ~/.claude/projects/<项目>/<uuid>/ 及其子项。
func claudeSessionException(p, home string) bool {
	root := filepath.Join(home, ".claude", "projects")
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 2 {
		return false
	}
	name := parts[1]
	if id, ok := strings.CutSuffix(name, ".jsonl"); ok {
		return len(parts) == 2 && uuidRe.MatchString(id)
	}
	if !uuidRe.MatchString(name) {
		return false
	}
	info, err := os.Lstat(filepath.Join(root, parts[0], name+".jsonl"))
	return err == nil && info.Mode().IsRegular()
}

// codexSessionException 放行 ~/.codex/sessions/ 下任意层的 rollout-*.jsonl(.zst)，
// 以及 ~/.codex/archived_sessions/ 的直接子文件。
func codexSessionException(p, home string) bool {
	name := filepath.Base(p)
	if !strings.HasPrefix(name, "rollout-") || !(strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".jsonl.zst")) {
		return false
	}
	sessions := filepath.Join(home, ".codex", "sessions")
	if rest, ok := strings.CutPrefix(p, sessions+"/"); ok && rest != "" && !strings.HasSuffix(rest, "/") {
		return true
	}
	archived := filepath.Join(home, ".codex", "archived_sessions")
	if rest, ok := strings.CutPrefix(p, archived+"/"); ok && rest != "" && !strings.Contains(rest, "/") {
		return true
	}
	return false
}

// pidAlive 判断 PID 是否存活：Env.PidAlive 非空时用它，否则用 kill(pid, 0)（nil 或 EPERM 算存活）。
func pidAlive(env *Env, pid int) bool {
	if pid <= 0 {
		return false
	}
	if env.PidAlive != nil {
		return env.PidAlive(pid)
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
