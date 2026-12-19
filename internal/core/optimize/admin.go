// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"strings"

	"vole/internal/i18n"
)

// adminScript 把各任务片段拼成一个管理员脚本：固定 shebang、逐片段补换行、始终 exit 0。
func adminScript(snippets []string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	for _, s := range snippets {
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteString("\n")
		}
	}
	b.WriteString("exit 0\n")
	return b.String()
}

// adminResult 是管理员脚本里一项任务的标记结果。
type adminResult struct {
	status string
	code   string
}

// parseAdminOutput 从脚本输出里解析 VOLE:<id>:OK|SKIP:<code>|FAIL 标记；未知 id 与其他行忽略。
func parseAdminOutput(out []byte, ids []string) map[string]adminResult {
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	res := map[string]adminResult{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		rest, ok := strings.CutPrefix(line, "VOLE:")
		if !ok {
			continue
		}
		parts := strings.SplitN(rest, ":", 3)
		if len(parts) < 2 || !allowed[parts[0]] {
			continue
		}
		r := adminResult{status: parts[1]}
		if parts[1] == "SKIP" && len(parts) == 3 {
			r.code = parts[2]
		}
		switch r.status {
		case "OK", "SKIP", "FAIL":
			res[parts[0]] = r
		}
	}
	return res
}

// adminSkipNote 把稳定的英文 code 映射成界面文字。
func adminSkipNote(code string) string {
	switch code {
	case "mdns_signal_refused":
		return i18n.T("系统拒绝向 mDNSResponder 发送刷新信号，已跳过")
	}
	return i18n.T("已跳过")
}

// shellQuote 用单引号包裹字符串，内部单引号按 POSIX shell 规则转义。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
