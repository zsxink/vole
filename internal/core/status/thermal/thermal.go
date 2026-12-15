package thermal

import "regexp"

// Reading 一次温度读数，单位 °C；0 = 读不到。
type Reading struct{ CPU, Disk, Battery float64 }

type sample struct {
	name  string
	value float64
}

type sensorClass int

const (
	classOther sensorClass = iota
	classCPU
	classDisk
	classBattery
)

var (
	cpuTempRe     = regexp.MustCompile(`^PMU2? tdie\d+$`)
	diskTempRe    = regexp.MustCompile(`^NAND CH\d+ temp$`)
	batteryTempRe = regexp.MustCompile(`^gas gauge battery$`)
)

func classify(name string) sensorClass {
	switch {
	case cpuTempRe.MatchString(name):
		return classCPU
	case diskTempRe.MatchString(name):
		return classDisk
	case batteryTempRe.MatchString(name):
		return classBattery
	}
	return classOther
}

func validTemp(v float64) bool { return v >= 1 && v <= 125 }

// Aggregate 把传感器读数按类别取最大值，忽略不认识的传感器和范围外的值。
func Aggregate(samples []sample) Reading {
	var r Reading
	for _, s := range samples {
		if !validTemp(s.value) {
			continue
		}
		switch classify(s.name) {
		case classCPU:
			r.CPU = max(r.CPU, s.value)
		case classDisk:
			r.Disk = max(r.Disk, s.value)
		case classBattery:
			r.Battery = max(r.Battery, s.value)
		}
	}
	return r
}
