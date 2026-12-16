// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"vole/internal/i18n"
)

// geminiSessionIDRe 匹配 Gemini CLI 会话文件开头的 "sessionId" 字段。
var geminiSessionIDRe = regexp.MustCompile(`"sessionId"\s*:\s*"([A-Za-z0-9_-]{1,128})"`)

// geminiSessionID 从 Gemini CLI 会话文件开头 4 KiB 读 sessionId；读不到或是保留名时返回空。
func geminiSessionID(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil {
		return ""
	}
	m := geminiSessionIDRe.FindSubmatch(data)
	if len(m) < 2 {
		return ""
	}
	id := string(m[1])
	switch strings.ToLower(id) {
	case "chats", "logs", "tool-outputs":
		return ""
	}
	return id
}

// geminiHistory 列出 ~/.gemini/tmp/<project>/chats/session-*.json(l) 会话文件，
// 并把同项目的日志、工具输出和会话目录作为 Extra 一起移走。
func geminiHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.gemini/tmp"))
	projects, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Candidate
	for _, pe := range projects {
		projectDir := filepath.Join(root, pe.Name())
		info, err := os.Lstat(projectDir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue // symlink、普通文件跳过
		}
		chatsDir := filepath.Join(projectDir, "chats")
		entries, err := os.ReadDir(chatsDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, "session-") || !(strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".json")) {
				continue
			}
			p := filepath.Join(chatsDir, name)
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0 {
				continue // symlink、非普通文件跳过
			}
			if validatePath(p, env, true) != nil {
				continue
			}
			var extra []string
			if id := geminiSessionID(p); id != "" {
				add := func(p string, wantDir bool) {
					fi, err := os.Lstat(p)
					if err != nil || fi.Mode()&os.ModeSymlink != 0 {
						return
					}
					if wantDir && !fi.IsDir() || !wantDir && !fi.Mode().IsRegular() {
						return
					}
					if validatePath(p, env, true) != nil {
						return
					}
					extra = append(extra, p)
				}
				add(filepath.Join(projectDir, "logs", "session-"+id+".jsonl"), false)
				add(filepath.Join(projectDir, "tool-outputs", "session-"+id), true)
				add(filepath.Join(projectDir, "chats", id), true)
			}
			out = append(out, Candidate{
				Path:    p,
				Target:  Whole,
				Confirm: true,
				Title:   fi.ModTime().Local().Format(i18n.T("1月2日 15:04")),
				Group:   "Gemini CLI",
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
				Extra:   extra,
			})
		}
	}
	return out, nil
}

// qwenSessionFileRe 匹配 Qwen Code 会话文件名（UUID + .jsonl）。
var qwenSessionFileRe = regexp.MustCompile(`^[0-9a-fA-F-]{32,36}\.jsonl$`)

// qwenSidecarSuffixes 是 Qwen Code 会话的同 stem sidecar 后缀。
var qwenSidecarSuffixes = []string{
	".title.json", ".recency.json", ".prompt-time.json", ".artifacts.json",
	".attribution.json", ".branch.json", ".goal.json",
}

// qwenTitle 读 <stem>.title.json，返回合法的会话标题；文件不是普通文件、太大、格式不对或版本不是 1 时返回空。
func qwenTitle(p string) string {
	const maxBytes = 64 << 10
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > maxBytes {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return ""
	}
	var t struct {
		Version     int    `json:"version"`
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(data, &t); err != nil || t.Version != 1 {
		return ""
	}
	name := strings.TrimSpace(t.DisplayName)
	if name == "" || utf8.RuneCountInString(name) > 256 {
		return ""
	}
	return name
}

// qwenHistory 列出 ~/.qwen/projects 和 ~/.qwen/tmp 下各项目 chats 里的 Qwen Code 会话文件，
// 并把同 stem 存在的 sidecar 文件作为 Extra 一起移走。
func qwenHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	var out []Candidate
	for _, rootPat := range []string{"~/.qwen/projects", "~/.qwen/tmp"} {
		root := filepath.Clean(env.expand(rootPat))
		dirs, err := os.ReadDir(root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, de := range dirs {
			dir := filepath.Join(root, de.Name())
			info, err := os.Lstat(dir)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				continue // symlink、普通文件跳过
			}
			chatsDir := filepath.Join(dir, "chats")
			entries, err := os.ReadDir(chatsDir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil, err
			}
			for _, e := range entries {
				name := e.Name()
				if !qwenSessionFileRe.MatchString(name) {
					continue
				}
				p := filepath.Join(chatsDir, name)
				fi, err := os.Lstat(p)
				if err != nil || !fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0 {
					continue // symlink、非普通文件跳过
				}
				if validatePath(p, env, true) != nil {
					continue
				}
				stem := strings.TrimSuffix(name, ".jsonl")
				title := qwenTitle(filepath.Join(chatsDir, stem+".title.json"))
				if title == "" {
					title = fi.ModTime().Local().Format(i18n.T("1月2日 15:04"))
				}
				var extra []string
				for _, suf := range qwenSidecarSuffixes {
					sp := filepath.Join(chatsDir, stem+suf)
					si, err := os.Lstat(sp)
					if err != nil || !si.Mode().IsRegular() || si.Mode()&os.ModeSymlink != 0 {
						continue // symlink、非普通文件跳过
					}
					if validatePath(sp, env, true) != nil {
						continue
					}
					extra = append(extra, sp)
				}
				out = append(out, Candidate{
					Path:    p,
					Target:  Whole,
					Confirm: true,
					Title:   title,
					Group:   "Qwen Code",
					Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
					Extra:   extra,
				})
			}
		}
	}
	return out, nil
}

// copilotHistory 列出 ~/.copilot/session-state 下含普通文件 events.jsonl 的真实会话目录；
// 整个会话目录移到废纸篓，标题和修改时间取 events.jsonl 的 mtime。
func copilotHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.copilot/session-state"))
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Candidate
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		di, err := os.Lstat(dir)
		if err != nil || !di.IsDir() || di.Mode()&os.ModeSymlink != 0 {
			continue // symlink、普通文件跳过
		}
		if validatePath(dir, env, true) != nil {
			continue
		}
		events := filepath.Join(dir, "events.jsonl")
		ei, err := os.Lstat(events)
		if err != nil || !ei.Mode().IsRegular() || ei.Mode()&os.ModeSymlink != 0 {
			continue // 没有 events.jsonl 或不是普通文件
		}
		if validatePath(events, env, true) != nil {
			continue
		}
		mt := ei.ModTime()
		out = append(out, Candidate{
			Path:    dir,
			Target:  Whole,
			Confirm: true,
			Title:   mt.Local().Format(i18n.T("1月2日 15:04")),
			Group:   "GitHub Copilot",
			ModTime: mt,
			Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
		})
	}
	return out, nil
}

// sessionFileRe 匹配 Pi / OMP 的会话文件名：<timestamp>_<id>.jsonl。
var sessionFileRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z_[A-Za-z0-9._-]+\.jsonl$`)

// agentProjectDirs 列出 root 下的真实项目子目录（跳过 symlink、普通文件）；root 不存在返回 nil。
func agentProjectDirs(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue // symlink、普通文件跳过
		}
		out = append(out, dir)
	}
	return out, nil
}

// ompSessionTitle 读 OMP 会话文件第一行 {"type":"title","title":"..."}；
// 不是 title 记录、标题为空或过长时返回空。
func ompSessionTitle(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(data), "\n")
	var h struct {
		Type  string `json:"type"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(line), &h); err != nil || h.Type != "title" {
		return ""
	}
	name := strings.TrimSpace(h.Title)
	if name == "" || utf8.RuneCountInString(name) > 256 {
		return ""
	}
	return name
}

// piHistory 列出 ~/.pi/agent/sessions/<project>/<timestamp>_<id>.jsonl 会话文件；
// 标题用 mtime 加会话的 cwd（读不到 cwd 时只用 mtime）。
func piHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.pi/agent/sessions"))
	projects, err := agentProjectDirs(root)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, projectDir := range projects {
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !sessionFileRe.MatchString(name) {
				continue
			}
			p := filepath.Join(projectDir, name)
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0 {
				continue // symlink、非普通文件跳过
			}
			if validatePath(p, env, true) != nil {
				continue
			}
			t := fi.ModTime().Local().Format(i18n.T("1月2日 15:04"))
			title := t
			if cwd := claudeProjectPath(p); cwd != "" {
				title = i18n.Tf("%s · %s", t, cwd)
			}
			out = append(out, Candidate{
				Path:    p,
				Target:  Whole,
				Confirm: true,
				Title:   title,
				Group:   "Pi",
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
			})
		}
	}
	return out, nil
}

// ompHistory 列出 ~/.omp/agent/sessions/<project>/<timestamp>_<id>.jsonl 会话文件，
// 把同名配套目录作为 Extra 一起移走；锁被持有的会话跳过。
func ompHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.omp/agent/sessions"))
	projects, err := agentProjectDirs(root)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, projectDir := range projects {
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !sessionFileRe.MatchString(name) {
				continue
			}
			p := filepath.Join(projectDir, name)
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0 {
				continue // symlink、非普通文件跳过
			}
			if validatePath(p, env, true) != nil {
				continue
			}
			if flockHeld(filepath.Join(projectDir, "."+name+".lock.os")) {
				continue // 正在写入的会话跳过
			}
			t := fi.ModTime().Local().Format(i18n.T("1月2日 15:04"))
			title := ompSessionTitle(p)
			if title == "" {
				title = t
				if cwd := claudeProjectPath(p); cwd != "" {
					title = i18n.Tf("%s · %s", t, cwd)
				}
			}
			var extra []string
			dir := filepath.Join(projectDir, strings.TrimSuffix(name, ".jsonl"))
			if di, err := os.Lstat(dir); err == nil && di.IsDir() && di.Mode()&os.ModeSymlink == 0 && validatePath(dir, env, true) == nil {
				extra = []string{dir}
			}
			out = append(out, Candidate{
				Path:    p,
				Target:  Whole,
				Confirm: true,
				Title:   title,
				Group:   "OMP",
				ModTime: fi.ModTime(),
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
				Extra:   extra,
			})
		}
	}
	return out, nil
}

// dshTranscriptNames 是 DeepSeek Harness 会话目录里的转录文件名。
var dshTranscriptNames = []string{"session.v4.jsonl.zstd", "session.jsonl.zstd"}

// dshHistory 列出 ~/.dsh/sessions/<project>/<session-dir>/ 下含转录文件的会话目录；
// 整个会话目录一起移走，锁被持有的会话跳过。
func dshHistory(ctx context.Context, env *Env) ([]Candidate, error) {
	root := filepath.Clean(env.expand("~/.dsh/sessions"))
	projects, err := agentProjectDirs(root)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, projectDir := range projects {
		sessionDirs, err := agentProjectDirs(projectDir)
		if err != nil {
			continue
		}
		for _, dir := range sessionDirs {
			if validatePath(dir, env, true) != nil {
				continue
			}
			var mt time.Time
			found := false
			for _, n := range dshTranscriptNames {
				tp := filepath.Join(dir, n)
				ti, err := os.Lstat(tp)
				if err != nil || !ti.Mode().IsRegular() || ti.Mode()&os.ModeSymlink != 0 {
					continue // symlink、非普通文件跳过
				}
				if validatePath(tp, env, true) != nil {
					continue
				}
				found = true
				if ti.ModTime().After(mt) {
					mt = ti.ModTime()
				}
			}
			if !found {
				continue
			}
			if flockHeld(filepath.Join(dir, "session.lock")) {
				continue // 正在写入的会话跳过
			}
			out = append(out, Candidate{
				Path:    dir,
				Target:  Whole,
				Confirm: true,
				Title:   mt.Local().Format(i18n.T("1月2日 15:04")),
				Group:   "DeepSeek Harness",
				ModTime: mt,
				Note:    i18n.T("移到废纸篓后可以从废纸篓找回"),
			})
		}
	}
	return out, nil
}
