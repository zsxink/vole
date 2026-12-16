package fan

import (
	"math"
	"time"
)

const (
	CoolStartTemp        = 50.0 // ≤ 此温度按最低百分比
	CoolFullTemp         = 85.0 // ≥ 此温度满速
	MaxDropPercentPerSec = 5.0  // 降速斜率
	TempSmoothTau        = 5 * time.Second
	MinFloorPercent      = 5
)

// FloorPercent 是降温模式的起步百分比：最低转速 / 最高转速，夹在 5–100。
func FloorPercent(minRPM, maxRPM float64) int {
	if maxRPM <= 0 {
		return 0
	}
	pct := int(math.Round(minRPM / maxRPM * 100))
	if pct < MinFloorPercent {
		pct = MinFloorPercent
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

// CoolPercent 按温度把 floor–100% 线性插值；≤50°C 为 floor，≥85°C 为 100%。
func CoolPercent(temp float64, floor int) int {
	if floor < 0 {
		floor = 0
	}
	if floor > 100 {
		floor = 100
	}
	if temp <= CoolStartTemp {
		return floor
	}
	if temp >= CoolFullTemp {
		return 100
	}
	frac := (temp - CoolStartTemp) / (CoolFullTemp - CoolStartTemp)
	pct := int(math.Round(float64(floor) + frac*float64(100-floor)))
	if pct < floor {
		pct = floor
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

// Curve 是单个风扇的降温曲线状态：温度平滑、降速斜率、目标转速换算。
type Curve struct {
	minRPM, maxRPM float64
	floor          int
	smooth         float64
	hasSmooth      bool
	lastPercent    float64
	lastAt         time.Time
	hasLast        bool
}

func NewCurve(minRPM, maxRPM float64) *Curve {
	return &Curve{minRPM: minRPM, maxRPM: maxRPM, floor: FloorPercent(minRPM, maxRPM)}
}

func (c *Curve) Floor() int { return c.floor }

// Reset 清空平滑与斜率状态（切换模式时用）。
func (c *Curve) Reset() {
	c.smooth = 0
	c.hasSmooth = false
	c.lastPercent = 0
	c.lastAt = time.Time{}
	c.hasLast = false
}

// Target 返回当前应写入的目标转速（RPM）。auto 模式返回 0。
func (c *Curve) Target(mode Mode, temp float64, now time.Time) float64 {
	if c.maxRPM <= 0 {
		return 0
	}
	if mode == ModeMax {
		return clampTarget(c.maxRPM, c.minRPM, c.maxRPM)
	}
	if mode != ModeCool {
		return 0
	}
	var pct float64
	if temp <= 0 || math.IsNaN(temp) || math.IsInf(temp, 0) {
		pct = float64(c.floor)
	} else {
		dt := 0.0
		if c.hasLast {
			dt = now.Sub(c.lastAt).Seconds()
			if dt < 0 {
				dt = 0
			}
		}
		if !c.hasSmooth {
			c.smooth = temp
			c.hasSmooth = true
		} else if dt > 0 {
			alpha := 1 - math.Exp(-dt/TempSmoothTau.Seconds())
			c.smooth += (temp - c.smooth) * alpha
		}
		curveTemp := temp
		if c.smooth > curveTemp {
			curveTemp = c.smooth
		}
		pct = float64(CoolPercent(curveTemp, c.floor))
		if c.hasLast && dt > 0 && pct < c.lastPercent {
			maxDrop := MaxDropPercentPerSec * dt
			if c.lastPercent-pct > maxDrop {
				pct = c.lastPercent - maxDrop
			}
		}
		if pct < float64(c.floor) {
			pct = float64(c.floor)
		}
		if pct > 100 {
			pct = 100
		}
	}
	c.lastPercent = pct
	c.lastAt = now
	c.hasLast = true
	return clampTarget(c.maxRPM*pct/100, c.minRPM, c.maxRPM)
}

func clampTarget(v, minRPM, maxRPM float64) float64 {
	if maxRPM <= 0 {
		return 0
	}
	if v < minRPM {
		v = minRPM
	}
	if v > maxRPM {
		v = maxRPM
	}
	return v
}
