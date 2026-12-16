package statusui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	corefan "vole/internal/core/fan"
	core "vole/internal/core/status"
	"vole/internal/i18n"
	"vole/internal/kit"
)

// 健康度文案：status 输出 "Good: High CPU, Disk Almost Full"，这里只把它的固定词表翻成中文，认不出的原样显示。
var healthLevels = map[string]string{"Excellent": i18n.T("优秀"), "Good": i18n.T("良好"), "Fair": i18n.T("一般"), "Needs Attention": i18n.T("需要关注")}
var healthIssues = map[string]string{
	"High CPU": i18n.T("CPU 负载偏高"), "High Memory": i18n.T("内存占用偏高"), "Memory Pressure": i18n.T("内存压力大"),
	"Critical Memory": i18n.T("内存严重不足"), "Disk Almost Full": i18n.T("磁盘快满了"), "Disk SMART Failing": i18n.T("磁盘 SMART 异常"),
	"Overheating": i18n.T("温度过高"), "Heavy Disk IO": i18n.T("磁盘读写繁重"), "Battery Service Soon": i18n.T("电池需要维修"),
	"Restart Recommended": i18n.T("建议重启"),
}

// HealthArt 按健康等级选插画：优先用 status 给的等级词（Mole cmd/status/metrics_health.go:197 的
// Excellent / Good / Fair / Needs Attention）；没有等级词时按同一处的分数阈值（85 / 65 / 45）判断。
func HealthArt(msg string, score int) kit.ArtName {
	head, _, _ := strings.Cut(msg, ":")
	switch strings.TrimSpace(head) {
	case "Excellent", "Good":
		return kit.ArtHealthGood
	case "Fair":
		return kit.ArtHealthFair
	case "Needs Attention":
		return kit.ArtHealthPoor
	}
	switch {
	case score >= 65: // Good 及以上
		return kit.ArtHealthGood
	case score >= 45: // Fair
		return kit.ArtHealthFair
	case score >= 0:
		return kit.ArtHealthPoor
	}
	return kit.ArtHealthGood // 还没有分数（首帧前）
}

// HealthText 把健康说明拆成中文等级和问题列表；没有问题时 issues 是「没有发现问题」。
func HealthText(msg string) (level, issues string) {
	head, tail, _ := strings.Cut(msg, ":")
	level = strings.TrimSpace(head)
	if zh, ok := healthLevels[level]; ok {
		level = zh
	}
	var out []string
	for _, it := range strings.Split(tail, ",") {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		if zh, ok := healthIssues[it]; ok {
			it = zh
		}
		out = append(out, it)
	}
	if len(out) == 0 {
		return level, i18n.T("没有发现问题")
	}
	return level, strings.Join(out, i18n.T("，"))
}

// HealthFirstIssue 是健康说明里的第一个问题（已翻译）；没有问题时为空。
func HealthFirstIssue(msg string) string {
	_, tail, _ := strings.Cut(msg, ":")
	for _, it := range strings.Split(tail, ",") {
		if it = strings.TrimSpace(it); it != "" {
			if zh, ok := healthIssues[it]; ok {
				return zh
			}
			return it
		}
	}
	return ""
}

// TempTag 温度标签；拿不到就不显示，不写 0°C。
func TempTag(v float64) string {
	if v <= 0 {
		return ""
	}
	return fmt.Sprintf("%.0f°C", v)
}

// PressureTag 内存压力标签。
func PressureTag(p string) string {
	switch p {
	case "normal":
		return i18n.T("压力 正常")
	case "warn":
		return i18n.T("压力 偏高")
	case "critical":
		return i18n.T("压力 严重")
	}
	return ""
}

// OnAC 报告电池当前是否接在电源适配器上（充电、已充满、接电源未充电都算）。
func OnAC(b *core.Battery) bool {
	if b == nil {
		return false
	}
	s := strings.ToLower(strings.TrimSpace(b.Status))
	switch s {
	case "charging", "charged", "ac":
		return true
	}
	return strings.Contains(s, "ac attached")
}

// BatteryState 电池状态：充电中 / 放电中 / 已充满 / 已接电源（接电源但未充电）。
func BatteryState(b *core.Battery) string {
	if b == nil {
		return ""
	}
	s := strings.ToLower(strings.TrimSpace(b.Status))
	switch {
	case s == "charging":
		return i18n.T("充电中")
	case s == "discharging":
		return i18n.T("放电中")
	case s == "charged":
		return i18n.T("已充满")
	case OnAC(b):
		return i18n.T("已接电源")
	}
	return ""
}

// BatteryTime 放电时的剩余可用时间；充电、已充满或没有时间时不显示。
func BatteryTime(b *core.Battery) string {
	if b == nil || b.TimeLeft == "" || b.TimeLeft == "0:00" {
		return ""
	}
	s := strings.ToLower(strings.TrimSpace(b.Status))
	if s == "charging" || s == "charged" {
		return ""
	}
	return i18n.TC("battery", "可用 ") + b.TimeLeft
}

// BatterySummary 状态和剩余时间拼成一行，如「放电中 · 可用 1:03」。
func BatterySummary(b *core.Battery) string {
	state, left := BatteryState(b), BatteryTime(b)
	switch {
	case state != "" && left != "":
		return state + " · " + left
	case state != "":
		return state
	}
	return left
}

// ChargerPower 接电源时的充电器功率（W）；没插电源或读不到返回 0。
func ChargerPower(s *core.Snapshot) float64 {
	if s == nil || s.Thermal.AdapterPower <= 0 || len(s.Batteries) == 0 {
		return 0
	}
	if !OnAC(&s.Batteries[0]) {
		return 0
	}
	return s.Thermal.AdapterPower
}

// AdapterPowerText 充电器功率，如「⚡68W」；拿不到就不显示。
func AdapterPowerText(w float64) string {
	if w <= 0 {
		return ""
	}
	return fmt.Sprintf("⚡%.0fW", w)
}

// DischargePower 当前放电功率（W）：优先用电池放电功率，拿不到时用整机功耗兜底。
// 充电、接电源未充电或没有电池时为 0。
func DischargePower(s *core.Snapshot) float64 {
	if s == nil {
		return 0
	}
	if p := s.Thermal.BatteryPower; p > 0 {
		return p
	}
	if len(s.Batteries) > 0 && strings.EqualFold(strings.TrimSpace(s.Batteries[0].Status), "discharging") && s.Thermal.SystemPower > 0 {
		return s.Thermal.SystemPower
	}
	return 0
}

// PowerTop 放电功率曲线的纵轴上限：至少 10W，按历史最大值留 20% 余量。
func PowerTop(values []float64) float64 {
	top := 10.0
	for _, v := range values {
		if v*1.2 > top {
			top = v * 1.2
		}
	}
	return top
}

// DeviceBattery 是一个连着蓝牙、能读到电量的其他设备。
type DeviceBattery struct {
	Name    string
	Percent int
	Raw     string
}

// ParseBatteryPercent 从 Mole 的蓝牙电量文本里取第一个百分比：
// 「80%」「Main 80%, Left 70%, Case 60%」→ 80。
func ParseBatteryPercent(raw string) (int, bool) {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '%' {
			continue
		}
		j := i - 1
		for j >= 0 && raw[j] == ' ' {
			j--
		}
		end := j + 1
		for j >= 0 && ((raw[j] >= '0' && raw[j] <= '9') || raw[j] == '.') {
			j--
		}
		if j+1 == end {
			continue
		}
		v, err := strconv.ParseFloat(raw[j+1:end], 64)
		if err != nil {
			continue
		}
		pct := int(math.Round(v))
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		return pct, true
	}
	return 0, false
}

// BluetoothBatteries 过滤出已连接且读得到电量的蓝牙设备，保持原始顺序。
func BluetoothBatteries(devs []core.BluetoothDevice) []DeviceBattery {
	var out []DeviceBattery
	for _, d := range devs {
		if !d.Connected {
			continue
		}
		pct, ok := ParseBatteryPercent(d.Battery)
		if !ok {
			continue
		}
		name := strings.TrimSpace(d.Name)
		if name == "" {
			name = i18n.T("设备")
		}
		out = append(out, DeviceBattery{Name: name, Percent: pct, Raw: d.Battery})
	}
	return out
}

// deviceKind 按设备名猜类别：mouse / keyboard / headphones / phone / laptop / trackpad / ""。
func deviceKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "mouse") || strings.Contains(n, "鼠标"):
		return "mouse"
	case strings.Contains(n, "trackpad") || strings.Contains(n, "触控板"):
		return "trackpad"
	case strings.Contains(n, "keyboard") || strings.Contains(n, "键盘") || strings.Contains(n, "keychron") || strings.Contains(n, "kbd"):
		return "keyboard"
	case strings.Contains(n, "airpods") || strings.Contains(n, "headphone") || strings.Contains(n, "headset") ||
		strings.Contains(n, "earbuds") || strings.Contains(n, "buds") || strings.Contains(n, "耳机") || strings.Contains(n, "🎧"):
		return "headphones"
	case strings.Contains(n, "iphone") || strings.Contains(n, "phone") || strings.Contains(n, "手机") ||
		strings.Contains(n, "redmi") || strings.Contains(n, "pixel") || strings.Contains(n, "galaxy"):
		return "phone"
	case strings.Contains(n, "macbook") || strings.Contains(n, "laptop") || strings.Contains(n, "笔记本"):
		return "laptop"
	}
	return ""
}

// DeviceIconFor 按设备名猜一个线条图标；认不出用通用设备图标。
func DeviceIconFor(name string) *ui.SVG {
	switch deviceKind(name) {
	case "mouse", "trackpad":
		return MouseIcon
	case "keyboard":
		return KeyboardIcon
	case "headphones":
		return HeadphonesIcon
	case "phone":
		return PhoneIcon
	case "laptop":
		return LaptopIcon
	}
	return DeviceIcon
}

// DeviceShortName 是窄卡片里用的短名字：鼠标 / 键盘 / 耳机 / 手机 / 笔记本；认不出用「设备」。
func DeviceShortName(name string) string {
	switch deviceKind(name) {
	case "mouse":
		return i18n.T("鼠标")
	case "trackpad":
		return i18n.T("触控板")
	case "keyboard":
		return i18n.T("键盘")
	case "headphones":
		return i18n.T("耳机")
	case "phone":
		return i18n.T("手机")
	case "laptop":
		return i18n.T("笔记本")
	}
	return i18n.T("设备")
}

// BatteryHealth 电池状况。
func BatteryHealth(h string) string {
	if h == "" {
		return ""
	}
	return i18n.T("状况 ") + h
}

// PowerText 整机功耗；拿不到就不显示，不写 0 W。
func PowerText(w float64) string {
	if w <= 0 {
		return ""
	}
	return fmt.Sprintf(i18n.T("功耗 %.1f W"), w)
}

// UptimeText 开机时长，如「29d 12h」「3h 5m」。
func UptimeText(d time.Duration) string {
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	return fmt.Sprintf("%dh %dm", hours, int(d.Minutes())%60)
}

// FanPercent 是当前转速占最高转速的百分比，四舍五入并限制在 0–100。
func FanPercent(rpm int, maxRPM float64) int {
	if maxRPM <= 0 {
		return 0
	}
	pct := int(math.Round(float64(rpm) / maxRPM * 100))
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

// FanFloor 是降温模式的起步百分比。
func FanFloor(minRPM, maxRPM float64) int { return corefan.FloorPercent(minRPM, maxRPM) }

// FanSpeedTag 是卡片右上角的「转速 N%」；读不到最高转速时为空。
func FanSpeedTag(rpm int, maxRPM float64) string {
	if maxRPM <= 0 {
		return ""
	}
	return i18n.Tf("转速 %d%%", FanPercent(rpm, maxRPM))
}

// RateText 按 1000 进制格式化速率（字节/秒）。
func RateText(bps float64) string {
	return kit.HumanSize(int64(bps)) + "/s"
}
