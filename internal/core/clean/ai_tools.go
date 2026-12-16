// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"vole/internal/i18n"
)

// codexGuard 是 Codex 桌面版相关进程：它们在运行时跳过 Codex 缓存清理。
var codexGuard = []string{"Codex", "ChatGPT", "Codex (Renderer)", "Codex (Service)"}

// aiToolRules 是独立「AI 工具清理与维护」页的规则：现有 aiRules() + 后续任务在末尾追加的新规则。
func aiToolRules() []Rule {
	r := aiRules()
	return inCategory(CatAI, append(r,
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
		Rule{
			ID: "ai.history.claude", Title: i18n.T("Claude Code 对话历史"), Disposal: ToTrash, Custom: claudeHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.codex", Title: i18n.T("Codex 对话历史"), Disposal: ToTrash, Custom: codexHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.opencode", Title: i18n.T("OpenCode 对话历史"), Disposal: Permanent, Custom: opencodeHistory,
			Guard: []string{"opencode", "opencode2", "OpenCode"}, PreDelete: noOpenFile, Delete: opencodeDelete,
			Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
		},
		Rule{
			ID: "ai.history.gemini", Title: i18n.T("Gemini CLI 对话历史"), Disposal: ToTrash, Custom: geminiHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.qwen", Title: i18n.T("Qwen Code 对话历史"), Disposal: ToTrash, Custom: qwenHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.copilot", Title: i18n.T("GitHub Copilot 对话历史"), Disposal: ToTrash, Custom: copilotHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.pi", Title: i18n.T("Pi 对话历史"), Disposal: ToTrash, Custom: piHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.omp", Title: i18n.T("OMP 对话历史"), Disposal: ToTrash, Custom: ompHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.dsh", Title: i18n.T("DeepSeek Harness 对话历史"), Disposal: ToTrash, Custom: dshHistory,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.kiro", Title: i18n.T("Kiro 对话历史"), Disposal: ToTrash, Custom: kiroHistory,
			Guard: []string{"Kiro", "kiro-cli"}, Delete: kiroDelete,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.qoder", Title: i18n.T("Qoder 对话历史"), Disposal: Permanent, Custom: qoderHistory,
			Guard: []string{"Qoder"}, PreDelete: noOpenFile, Delete: qoderDelete,
			Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
		},
		Rule{
			ID: "ai.history.kimi", Title: i18n.T("Kimi Code 对话历史"), Disposal: ToTrash, Custom: kimiCodeHistory,
			Guard: []string{"Kimi", "kimi-cli", "kimi-code"}, Delete: kimiCodeDelete,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.workbuddy", Title: i18n.T("WorkBuddy 对话历史"), Disposal: Permanent, Custom: workbuddyHistory,
			Guard: []string{"WorkBuddy"}, PreDelete: noOpenFile, Delete: workbuddyDelete,
			Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
		},
		Rule{
			ID: "ai.history.zed", Title: i18n.T("Zed 对话历史"), Disposal: Permanent, Custom: zedHistory,
			Guard: []string{"zed", "Zed"}, PreDelete: noOpenFile, Delete: zedDelete,
			Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
		},
		Rule{
			ID: "ai.history.goose", Title: i18n.T("Goose 对话历史"), Disposal: Permanent, Custom: gooseHistory,
			Guard: []string{"goose"}, PreDelete: noOpenFile, Delete: gooseDelete,
			Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
		},
		Rule{
			ID: "ai.history.continue", Title: i18n.T("Continue 对话历史"), Disposal: ToTrash, Custom: continueHistory,
			Guard: []string{"continue"}, Delete: continueDelete,
			Note: i18n.T("移到废纸篓后可以从废纸篓找回"),
		},
		Rule{
			ID: "ai.history.cline", Title: i18n.T("Cline 对话历史"), Disposal: Permanent, Custom: clineHistory,
			Guard: []string{"cline", "Cline"}, PreDelete: noOpenFile, Delete: clineDelete,
			Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
		},
		Rule{
			ID: "ai.worktrees", Title: i18n.T("Worktree"), Custom: worktreeCandidates, PreDelete: noOpenFiles,
			Note: i18n.T("只移除干净的工作树，分支会保留。"),
		},
	))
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

// claudeCwdRe 匹配 Claude Code 会话文件开头的 "cwd" 字段（JSON 字符串）。
var claudeCwdRe = regexp.MustCompile(`"cwd"\s*:\s*("(?:[^"\\]|\\.)*")`)

// activeClaudeSessions 读 ~/.claude/sessions 下的 *.json，返回 PID 仍存活的会话 ID 集合。
// 目录不存在或文件读不了时返回空集合 / 跳过该文件。
func activeClaudeSessions(env *Env) map[string]bool {
	active := map[string]bool{}
	dir := env.expand("~/.claude/sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return active
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var s struct {
			SessionID string `json:"sessionId"`
			PID       int    `json:"pid"`
		}
		if err := json.Unmarshal(data, &s); err != nil || s.SessionID == "" {
			continue
		}
		if pidAlive(env, s.PID) {
			active[s.SessionID] = true
		}
	}
	return active
}

// claudeProjectPath 读文件开头 64 KiB，取第一个 "cwd" 字段的字符串值；失败返回空。
func claudeProjectPath(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	m := claudeCwdRe.FindSubmatch(data)
	if len(m) < 2 {
		return ""
	}
	var cwd string
	if err := json.Unmarshal(m[1], &cwd); err != nil {
		return ""
	}
	return cwd
}

// claudeHistory 列出 ~/.claude/projects 下的 Claude Code 会话文件（<uuid>.jsonl）；
// 旁边有同名会话目录时一并带上（Extra），正在运行的会话跳过。
func claudeHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	projectsDir := filepath.Clean(env.expand("~/.claude/projects"))
	projectEntries, err := os.ReadDir(projectsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	active := activeClaudeSessions(env)
	var out []Candidate
	for _, pe := range projectEntries {
		projectDir := filepath.Join(projectsDir, pe.Name())
		info, err := os.Lstat(projectDir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue // symlink、普通文件跳过
		}
		entries, err := os.ReadDir(projectDir) // 按文件名排序
		if err != nil {
			continue
		}
		type session struct {
			id   string
			path string
			info os.FileInfo
		}
		var sessions []session
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			id, ok := strings.CutSuffix(e.Name(), ".jsonl")
			if !ok || !uuidRe.MatchString(id) {
				continue
			}
			p := filepath.Join(projectDir, e.Name())
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() {
				continue // symlink、非普通文件跳过
			}
			if validatePath(p, env, true) != nil {
				continue
			}
			sessions = append(sessions, session{id: id, path: p, info: fi})
		}
		// 项目名按目录算一次：取按文件名排序后第一个带 cwd 的会话文件，都没有就用目录名。
		project := ""
		for _, s := range sessions {
			if cwd := claudeProjectPath(s.path); cwd != "" {
				project = cwd
				break
			}
		}
		if project == "" {
			project = pe.Name()
		}
		for _, s := range sessions {
			if active[s.id] {
				continue
			}
			t := s.info.ModTime().Local().Format(i18n.T("1月2日 15:04"))
			c := Candidate{
				Path:    s.path,
				Target:  Whole,
				Confirm: true,
				Title:   i18n.Tf("%s · %s", t, project),
				Group:   "Claude Code",
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
			}
			dir := filepath.Join(projectDir, s.id)
			if di, err := os.Lstat(dir); err == nil && di.IsDir() && di.Mode()&os.ModeSymlink == 0 && validatePath(dir, env, true) == nil {
				c.Extra = []string{dir}
			}
			out = append(out, c)
		}
	}
	return out, nil
}

// codexRolloutRe 匹配 Codex 对话历史的 rollout 文件名（可选 .zst 压缩）。
var codexRolloutRe = regexp.MustCompile(`^rollout-(\d{4})-(\d{2})-(\d{2})T(\d{2})-(\d{2})-(\d{2})-([0-9a-fA-F-]+)\.jsonl(?:\.zst)?$`)

// codexThreadNames 读 ~/.codex/session_index.jsonl，返回 id → thread_name；文件不存在返回 nil。
func codexThreadNames(env *Env) map[string]string {
	data, err := os.ReadFile(env.expand("~/.codex/session_index.jsonl"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		out[e.ID] = e.ThreadName
	}
	return out
}

// flockHeld 判断文件锁是否被持有：拿不到锁或读不了锁文件（除不存在外）都算被占用。
func flockHeld(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false
		}
		return true
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return true
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return false
}

// codexLockHeld 判断 Codex 线程写锁是否被持有。
func codexLockHeld(env *Env, id string) bool {
	return flockHeld(env.expand("~/.codex/thread-writer-locks/" + id + ".lock"))
}

// codexHistory 列出 ~/.codex/sessions 和 ~/.codex/archived_sessions 下的 Codex 对话历史 rollout 文件；
// 正在被写入（写锁被持有）的线程跳过。
func codexHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	names := codexThreadNames(env)
	var out []Candidate
	add := func(path string, m []string) {
		id := m[7]
		if codexLockHeld(env, id) {
			return
		}
		if validatePath(path, env, true) != nil {
			return
		}
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		h, _ := strconv.Atoi(m[4])
		mi, _ := strconv.Atoi(m[5])
		s, _ := strconv.Atoi(m[6])
		t := time.Date(y, time.Month(mo), d, h, mi, s, 0, time.Local)
		title := names[id]
		if title == "" {
			title = t.Format(i18n.T("1月2日 15:04"))
		}
		out = append(out, Candidate{
			Path:    path,
			Target:  Whole,
			Confirm: true,
			Title:   title,
			Group:   "Codex",
			Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
		})
	}

	sessionsDir := filepath.Clean(env.expand("~/.codex/sessions"))
	_ = filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if m := codexRolloutRe.FindStringSubmatch(d.Name()); m != nil {
			add(path, m)
		}
		return nil
	})

	archivedDir := filepath.Clean(env.expand("~/.codex/archived_sessions"))
	if entries, err := os.ReadDir(archivedDir); err == nil {
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			if m := codexRolloutRe.FindStringSubmatch(e.Name()); m != nil {
				add(filepath.Join(archivedDir, e.Name()), m)
			}
		}
	}
	return out, nil
}

// worktreeInfo 是一个发现的 git worktree：路径、所属仓库和它的 gitdir 元数据目录。
type worktreeInfo struct {
	path   string
	repo   string
	gitdir string
}

// worktreeCandidates 列出项目根目录和 ~/.codex/worktrees 下的 git worktree；
// 干净的项用 git worktree remove 移除（分支保留），有未提交改动、被锁定或判断不了的项标为 Blocked。
func worktreeCandidates(ctx context.Context, env *Env) ([]Candidate, error) {
	git, err := env.LookPath("git")
	if err != nil {
		return nil, errors.New(i18n.T("没有找到 git，无法检查 Worktree"))
	}
	var found []worktreeInfo
	seen := map[string]bool{}
	add := func(path, repo, gitdir string) {
		path = filepath.Clean(path)
		if seen[path] {
			return
		}
		seen[path] = true
		found = append(found, worktreeInfo{path: path, repo: filepath.Clean(repo), gitdir: gitdir})
	}
	for _, root := range env.ProjectRoots {
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			continue
		}
		discoverProjectWorktrees(root, add)
	}
	discoverCodexWorktrees(filepath.Clean(env.expand("~/.codex/worktrees")), add)

	var out []Candidate
	for _, wt := range found {
		info, err := os.Lstat(wt.path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if validatePath(wt.path, env, true) != nil {
			continue
		}
		if validatePath(wt.repo, env, false) != nil {
			continue
		}
		blocked, kind := worktreeBlocked(ctx, env, git, wt)
		out = append(out, Candidate{
			Path:    wt.path,
			Target:  Whole,
			Command: []string{git, "-C", wt.repo, "worktree", "remove", wt.path},
			Title:   worktreeBranch(wt.gitdir, wt.path),
			Group:   filepath.Base(wt.repo),
			Blocked: blocked,
			Block:   kind,
			Confirm: true,
			Note:    i18n.T("只移除干净的工作树，分支会保留。"),
		})
	}
	return out, nil
}

// discoverProjectWorktrees 在项目根目录下最多走 4 层，找到 git 仓库后读取
// .git/worktrees/*/gitdir，只收 <repo>/.claude/worktrees/<name> 和 <repo>/.worktrees/<name>。
func discoverProjectWorktrees(root string, add func(path, repo, gitdir string)) {
	root = filepath.Clean(root)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if path != root {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return fs.SkipDir
			}
			depth := len(strings.Split(rel, string(filepath.Separator)))
			if depth > 4 || strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" {
				return fs.SkipDir
			}
		}
		if isGitRepoDir(path) {
			readProjectWorktrees(path, add)
			return fs.SkipDir
		}
		return nil
	})
}

func isGitRepoDir(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

func readProjectWorktrees(repo string, add func(path, repo, gitdir string)) {
	wtsDir := filepath.Join(repo, ".git", "worktrees")
	entries, err := os.ReadDir(wtsDir)
	if err != nil {
		return
	}
	claudeRoot := filepath.Join(repo, ".claude", "worktrees")
	dotRoot := filepath.Join(repo, ".worktrees")
	for _, e := range entries {
		gitdir := filepath.Join(wtsDir, e.Name())
		data, err := os.ReadFile(filepath.Join(gitdir, "gitdir"))
		if err != nil {
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			continue
		}
		if !filepath.IsAbs(content) {
			content = filepath.Join(gitdir, content)
		}
		content = filepath.Clean(content)
		if !strings.HasSuffix(content, "/.git") {
			continue
		}
		wt := filepath.Dir(content)
		if parent := filepath.Dir(wt); parent != claudeRoot && parent != dotRoot {
			continue
		}
		add(wt, repo, gitdir)
	}
}

// discoverCodexWorktrees 在 ~/.codex/worktrees 下最多走 2 层，遇到 .git 是普通文件的目录，
// 从 gitdir: 指向的 <repo>/.git/worktrees/<id> 反推仓库路径。
func discoverCodexWorktrees(root string, add func(path, repo, gitdir string)) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == root {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return fs.SkipDir
		}
		if depth := len(strings.Split(rel, string(filepath.Separator))); depth > 2 {
			return fs.SkipDir
		}
		info, err := os.Lstat(filepath.Join(path, ".git"))
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(path, ".git"))
		if err != nil {
			return fs.SkipDir
		}
		line, _, _ := strings.Cut(string(data), "\n")
		line = strings.TrimSpace(line)
		target, ok := strings.CutPrefix(line, "gitdir:")
		if !ok {
			return fs.SkipDir
		}
		target = strings.TrimSpace(target)
		if target == "" {
			return fs.SkipDir
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(path, target)
		}
		target = filepath.Clean(target)
		const marker = "/.git/worktrees/"
		i := strings.Index(target, marker)
		if i <= 0 {
			return fs.SkipDir
		}
		add(path, target[:i], target)
		return fs.SkipDir
	})
}

// worktreeBranch 从 <gitdir>/HEAD 取分支名；detached 时取短 hash，读不到时用目录名。
func worktreeBranch(gitdir, path string) string {
	data, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return filepath.Base(path)
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return filepath.Base(path)
	}
	if branch, ok := strings.CutPrefix(content, "ref: refs/heads/"); ok {
		if branch != "" {
			return branch
		}
		return filepath.Base(path)
	}
	if len(content) > 7 {
		content = content[:7]
	}
	return content
}

// worktreeBlocked 判断 worktree 能不能删：git status 出错或有改动、或被 git 锁定都挡住。
func worktreeBlocked(ctx context.Context, env *Env, git string, wt worktreeInfo) (string, BlockKind) {
	out, err := env.Run(ctx, git, "-C", wt.path, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return i18n.T("无法确认是否有未提交的改动"), BlockOther
	}
	if strings.TrimSpace(string(out)) != "" {
		return i18n.T("有未提交的改动"), BlockOther
	}
	if _, err := os.Lstat(filepath.Join(wt.gitdir, "locked")); err == nil {
		return i18n.T("被 git 锁定"), BlockOther
	}
	return "", BlockNone
}
