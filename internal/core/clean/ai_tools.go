// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"vole/internal/i18n"
)

// codexGuard 是 Codex 桌面版相关进程：它们在运行时跳过 Codex 缓存清理。
var codexGuard = []string{"Codex", "ChatGPT", "Codex (Renderer)", "Codex (Service)"}

// aiToolRules 是独立「AI 工具清理与维护」页的规则：现有 aiRules() + 后续任务在末尾追加的新规则。
func aiToolRules() []Rule {
	r := aiRules()
	return append(r,
		Rule{
			ID: "ai.claude.versions", Title: i18n.T("Claude Code 旧版本"), Disposal: ToTrash, Default: true, Target: Whole,
			Custom: claudeOldVersions, Note: i18n.T("Claude Code 的旧版本，当前使用的版本会保留。"),
		},
		Rule{
			ID: "ai.claude.cache", Title: i18n.T("Claude Code 缓存"), Paths: []string{"~/.claude/cache"}, Default: true,
			Note: i18n.T("下次打开时会重新生成。"),
		},
		Rule{
			ID: "ai.codex.tmp", Title: i18n.T("Codex Temp"), Paths: []string{"~/.codex/.tmp/*"}, Target: Whole, Default: true,
			Exclude: []string{"*.lock", "plugins.sha"}, Note: i18n.T("Codex 的临时文件；需要时会重新生成。"),
		},
		Rule{
			ID: "ai.codex.components", Title: i18n.T("Codex 组件缓存"), Paths: []string{"~/Library/Application Support/Codex/component_crx_cache"},
			Guard: codexGuard, Default: true, Note: i18n.T("下次打开时会重新生成。"),
		},
		Rule{
			ID: "ai.codex.tts", Title: i18n.T("Codex TTS Engine"), Paths: []string{"~/Library/Application Support/Codex/WasmTtsEngine"},
			Guard: codexGuard, Default: true, Note: i18n.T("下次打开时会重新生成。"),
		},
		Rule{
			ID: "ai.codex.graphite", Title: i18n.T("Codex Graphite Dawn Cache"), Paths: []string{"~/Library/Application Support/Codex/GraphiteDawnCache"},
			Guard: codexGuard, Default: true, Note: i18n.T("下次打开时会重新生成。"),
		},
		Rule{
			ID: "ai.magpie.cache", Title: i18n.T("Magpie Cache"), Paths: []string{"~/.cache/magpie", "~/Library/Caches/magpie", "~/Library/Caches/com.yetone.magpie"},
			BundleGuard: true, Default: true, Note: i18n.T("下次打开时会重新生成。"),
		},
	)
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

// claudeOldVersions 列出 ~/.local/share/claude/versions 下不再使用的旧版本文件。
// 保留：~/.local/bin/claude 指向的版本、正在运行的版本；symlink 没命中时保留版本号最大的一个。
// 少于 2 个版本时什么都不列（永不清空 versions 目录）。
func claudeOldVersions(ctx context.Context, env *Env) ([]Candidate, error) {
	versionsDir := filepath.Clean(env.expand("~/.local/share/claude/versions"))
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	files := make(map[string]os.FileInfo)
	var names []string
	for _, e := range entries {
		p := filepath.Join(versionsDir, e.Name())
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue // symlink、目录跳过
		}
		if validatePath(p, env, true) != nil {
			continue
		}
		files[e.Name()] = info
		names = append(names, e.Name())
	}
	if len(names) < 2 {
		return nil, nil
	}
	snap, err := env.Processes(ctx)
	if err != nil {
		return nil, err // 判断不了运行中的版本就不列
	}
	keep := make(map[string]bool)
	current := ""
	// ① ~/.local/bin/claude 的 symlink 目标
	binDir := env.expand("~/.local/bin")
	if target, err := os.Readlink(filepath.Join(binDir, "claude")); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(binDir, target)
		}
		target = filepath.Clean(target)
		name := filepath.Base(target)
		if filepath.Dir(target) == versionsDir {
			if _, ok := files[name]; ok {
				keep[name] = true
				current = name
			}
		}
	}
	// ② 正在运行的版本
	for name := range runningClaudeVersions(snap) {
		if _, ok := files[name]; ok {
			keep[name] = true
		}
	}
	// ③ ① 没命中：保留版本号最大的；相等或比不出来时取 mtime 较新的
	if current == "" {
		best := ""
		for _, name := range names {
			if best == "" {
				best = name
				continue
			}
			cmp := compareVersions(name, best)
			if cmp > 0 || (cmp == 0 && files[name].ModTime().After(files[best].ModTime())) {
				best = name
			}
		}
		keep[best] = true
		current = best
	}
	var out []Candidate
	for _, name := range names {
		if keep[name] {
			continue
		}
		out = append(out, Candidate{
			Path:   filepath.Join(versionsDir, name),
			Target: Whole,
			Title:  i18n.Tf("Claude Code 旧版本 %s", name),
			Note:   i18n.Tf("Claude Code 的旧版本，当前使用的是 %s", current),
		})
	}
	return out, nil
}

// compareVersions 按 `.` 分段做数字比较（缺的段按 0）；任一方有空段或非数字段时返回 0。
func compareVersions(a, b string) int {
	parse := func(v string) ([]int, bool) {
		parts := strings.Split(v, ".")
		out := make([]int, len(parts))
		for i, s := range parts {
			n, err := strconv.Atoi(s)
			if err != nil {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	}
	an, ok := parse(a)
	if !ok {
		return 0
	}
	bn, ok := parse(b)
	if !ok {
		return 0
	}
	for i := range max(len(an), len(bn)) {
		av, bv := 0, 0
		if i < len(an) {
			av = an[i]
		}
		if i < len(bn) {
			bv = bn[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

// runningClaudeVersions 从进程的可执行文件路径里取 /claude/versions/ 后的版本名（小写）。
func runningClaudeVersions(snap *ProcSnapshot) map[string]bool {
	out := make(map[string]bool)
	if snap == nil {
		return out
	}
	const marker = "/claude/versions/"
	for _, p := range snap.Paths {
		lp := strings.ToLower(p)
		i := strings.Index(lp, marker)
		if i < 0 {
			continue
		}
		name, _, _ := strings.Cut(lp[i+len(marker):], "/")
		if name != "" {
			out[name] = true
		}
	}
	return out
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
