// SPDX-License-Identifier: GPL-3.0-only

// Package doctor 生成只读的系统诊断报告：收集问题项与分区信息，并输出可复制的 Markdown。
package doctor

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	corestatus "vole/internal/core/status"
	"vole/internal/core/sysenv"
	"vole/internal/i18n"
	"vole/internal/kit"
)

// Issue 是一条待处理项。Target 是「前往」的目标：clean / status / settings / 空。
type Issue struct {
	Title  string
	Detail string
	Target string
}

// Row 是分区里的一行键值。
type Row struct {
	Label string
	Value string
}

// Section 是报告里的一个分区。
type Section struct {
	Title string
	Rows  []Row
}

// Input 是收集报告所需的数据。
type Input struct {
	Version        string
	Now            time.Time
	Snapshot       corestatus.Snapshot
	HasSnapshot    bool
	FDA            sysenv.Access
	LogDir         string
	LogWritable    bool
	Language       string
	RunawayEnabled bool
	RunawayCount   int
	SIP            string
	FileVault      string
}

// Report 是生成好的诊断报告。
type Report struct {
	Generated time.Time
	Issues    []Issue
	Sections  []Section
	Markdown  string
}

const (
	trashThreshold   = 5_000_000_000 // 5 GB（十进制）
	diskThreshold    = 90.0
	batteryCapLimit  = 80
	batteryCycleMax  = 1000
	uptimeThreshold  = 7 * 24 * time.Hour
	procCPUThreshold = 100.0
)

// Collect 根据输入生成报告。
func Collect(in Input) Report {
	r := Report{Generated: in.Now}
	snap := in.Snapshot

	if in.FDA == sysenv.AccessDenied {
		r.Issues = append(r.Issues, Issue{
			Title:  i18n.T("未开启完全磁盘访问权限"),
			Detail: i18n.T("部分项目无法扫描或清理。"),
			Target: "settings",
		})
	}
	if in.HasSnapshot {
		if d, ok := bootDisk(snap); ok && d.UsedPercent >= diskThreshold {
			r.Issues = append(r.Issues, Issue{
				Title:  i18n.T("启动磁盘空间不足"),
				Detail: i18n.Tf("启动磁盘已使用 %.0f%%，可到清理页释放空间。", d.UsedPercent),
				Target: "clean",
			})
		}
		if p := strings.ToLower(snap.Memory.Pressure); p == "warn" || p == "critical" {
			r.Issues = append(r.Issues, Issue{
				Title:  i18n.T("内存压力偏高"),
				Detail: i18n.T("关掉不用的 App 会缓解。"),
				Target: "status",
			})
		}
		for _, b := range snap.Batteries {
			if b.Capacity > 0 && b.Capacity < batteryCapLimit {
				r.Issues = append(r.Issues, Issue{
					Title:  i18n.T("电池健康度偏低"),
					Detail: i18n.Tf("电池健康度 %d%%，可以去 Apple Store 检测一下。", b.Capacity),
					Target: "status",
				})
			}
			if b.Cycles >= batteryCycleMax {
				r.Issues = append(r.Issues, Issue{
					Title:  i18n.T("电池循环次数较多"),
					Detail: i18n.Tf("电池已循环 %d 次，可到状态页查看健康度。", b.Cycles),
					Target: "status",
				})
			}
		}
		if snap.TrashBytes > trashThreshold {
			r.Issues = append(r.Issues, Issue{
				Title:  i18n.T("废纸篓较大"),
				Detail: i18n.T("废纸篓已超过 5 GB，可以在清理中清空并释放空间。"),
				Target: "clean",
			})
		}
		if snap.Uptime >= uptimeThreshold && len(snap.TopProcs) > 0 && snap.TopProcs[0].CPU >= procCPUThreshold {
			p := snap.TopProcs[0]
			r.Issues = append(r.Issues, Issue{
				Title:  i18n.T("建议重启"),
				Detail: i18n.Tf("已开机 %d 天，%s 一直占用 %.0f%% CPU，重启通常可恢复。", int(snap.Uptime.Hours()/24), p.Name, p.CPU),
				Target: "status",
			})
		}
	}
	if !in.LogWritable {
		r.Issues = append(r.Issues, Issue{
			Title:  i18n.T("操作日志写入失败"),
			Detail: i18n.T("最近的部分活动可能未被记录。"),
		})
	}

	r.Sections = buildSections(in)
	r.Markdown = buildMarkdown(in, r)
	return r
}

func bootDisk(s corestatus.Snapshot) (corestatus.Disk, bool) {
	for _, d := range s.Disks {
		if d.Mount == "/" {
			return d, true
		}
	}
	for _, d := range s.Disks {
		if !d.External {
			return d, true
		}
	}
	return corestatus.Disk{}, false
}

func buildSections(in Input) []Section {
	const dash = "—"
	s := in.Snapshot
	sysRows := []Row{}
	if in.HasSnapshot {
		disk := dash
		if d, ok := bootDisk(s); ok {
			disk = fmt.Sprintf("%.0f%%", d.UsedPercent)
		}
		mem := fmt.Sprintf("%.0f%% · %s / %s", s.Memory.UsedPercent, kit.HumanSize(int64(s.Memory.Used)), kit.HumanSize(int64(s.Memory.Total)))
		batt := dash
		if len(s.Batteries) > 0 {
			b := s.Batteries[0]
			batt = i18n.Tf("健康度 %d%% · %d 次循环", b.Capacity, b.Cycles)
		}
		sysRows = []Row{
			{Label: i18n.T("机型"), Value: orDash(s.Model, dash)},
			{Label: i18n.T("芯片"), Value: orDash(s.Chip, dash)},
			{Label: i18n.T("系统"), Value: orDash(s.OS, dash)},
			{Label: i18n.T("已开机"), Value: formatUptime(s.Uptime)},
			{Label: i18n.T("启动磁盘"), Value: disk},
			{Label: i18n.T("内存"), Value: mem},
			{Label: i18n.T("电池"), Value: batt},
		}
	} else {
		sysRows = []Row{{Label: i18n.T("暂无数据"), Value: dash}}
	}
	runaway := i18n.T("已关闭")
	if in.RunawayEnabled {
		runaway = i18n.Tf("已开启 · %d 个可疑进程", in.RunawayCount)
	}
	logState := i18n.T("正常")
	if !in.LogWritable {
		logState = i18n.T("写入失败")
	}
	sip, fv := in.SIP, in.FileVault
	if sip == "" {
		sip = i18n.T("未知")
	}
	if fv == "" {
		fv = i18n.T("未知")
	}
	return []Section{
		{Title: i18n.T("系统状态"), Rows: sysRows},
		{Title: i18n.T("权限"), Rows: []Row{
			{Label: i18n.T("完全磁盘访问"), Value: in.FDA.String()},
		}},
		{Title: i18n.T("环境"), Rows: []Row{
			{Label: i18n.T("主机名"), Value: orDash(s.Host, dash)},
			{Label: i18n.T("界面语言"), Value: orDash(in.Language, dash)},
			{Label: i18n.T("操作日志目录"), Value: orDash(in.LogDir, dash)},
		}},
		{Title: i18n.T("Vole 运行状态"), Rows: []Row{
			{Label: i18n.T("版本"), Value: orDash(in.Version, dash)},
			{Label: i18n.T("操作日志"), Value: logState},
			{Label: i18n.T("失控进程提醒"), Value: runaway},
		}},
		{Title: i18n.T("安全"), Rows: []Row{
			{Label: i18n.T("系统完整性保护"), Value: sip},
			{Label: i18n.T("文件保险箱"), Value: fv},
		}},
	}
}

func buildMarkdown(in Input, r Report) string {
	var b strings.Builder
	b.WriteString("# Vole Doctor Report\n\n")
	if !in.Now.IsZero() {
		b.WriteString(i18n.T("生成时间") + ": " + in.Now.Format("2006-01-02 15:04:05") + "\n\n")
	}
	b.WriteString("## " + i18n.T("待处理项") + "\n")
	if len(r.Issues) == 0 {
		b.WriteString("- " + i18n.T("没有发现问题") + "\n")
	} else {
		for _, is := range r.Issues {
			b.WriteString("- **" + is.Title + "**: " + is.Detail + "\n")
		}
	}
	for _, sec := range r.Sections {
		b.WriteString("\n## " + sec.Title + "\n")
		for _, row := range sec.Rows {
			b.WriteString("- **" + row.Label + "**: " + row.Value + "\n")
		}
	}
	return b.String()
}

func orDash(s, dash string) string {
	if strings.TrimSpace(s) == "" {
		return dash
	}
	return s
}

func formatUptime(d time.Duration) string {
	if d < time.Minute {
		return i18n.T("不到 1 分钟")
	}
	days := int(d / (24 * time.Hour))
	hours := int((d % (24 * time.Hour)) / time.Hour)
	mins := int((d % time.Hour) / time.Minute)
	if days > 0 {
		return i18n.Tf("%d 天 %d 小时", days, hours)
	}
	if hours > 0 {
		return i18n.Tf("%d 小时 %d 分钟", hours, mins)
	}
	return i18n.Tf("%d 分钟", mins)
}

// DefaultSystemStatus 读 csrutil / fdesetup 的状态；命令失败或解析不了返回「未知」。
func DefaultSystemStatus(ctx context.Context) (sip, fileVault string) {
	sipOut, _ := run(ctx, "/usr/bin/csrutil", "status")
	fvOut, _ := run(ctx, "/usr/bin/fdesetup", "status")
	return parseSIP(sipOut), parseFileVault(fvOut)
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, name, args...).Output()
	return string(out), err
}

func parseSIP(out string) string {
	s := strings.ToLower(out)
	switch {
	case strings.Contains(s, "status: enabled"):
		return i18n.T("已启用")
	case strings.Contains(s, "status: disabled"):
		return i18n.T("已关闭")
	}
	return i18n.T("未知")
}

func parseFileVault(out string) string {
	s := strings.ToLower(out)
	switch {
	case strings.Contains(s, "filevault is on"):
		return i18n.T("已启用")
	case strings.Contains(s, "filevault is off"):
		return i18n.T("已关闭")
	}
	return i18n.T("未知")
}
