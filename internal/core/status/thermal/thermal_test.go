package thermal

import "testing"

func TestClassify(t *testing.T) {
	cases := map[string]sensorClass{
		"PMU tdie1":         classCPU,
		"PMU2 tdie14":       classCPU,
		"NAND CH0 temp":     classDisk,
		"gas gauge battery": classBattery,
		"PMU tcal":          classOther,
		"PMU2 tcal":         classOther,
		"PMU tdev1":         classOther,
		"PMU2 tdev8":        classOther,
		"als-temp":          classOther,
		"PMU tdieX":         classOther,
	}
	for name, want := range cases {
		if got := classify(name); got != want {
			t.Errorf("classify(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestAggregate(t *testing.T) {
	samples := []sample{
		{"PMU tdie1", 37.2},
		{"PMU tdie2", 39.5},
		{"PMU2 tdie3", 33.4},
		{"PMU2 tdie4", 200}, // 超出范围
		{"PMU2 tdie5", -5},  // 超出范围
		{"NAND CH0 temp", 32},
		{"NAND CH1 temp", 34.5},
		{"gas gauge battery", 27},
		{"PMU tcal", 51.82}, // 校准值，必须排除
		{"PMU tdev1", -9202.86},
		{"als-temp", 0},
	}
	got := Aggregate(samples)
	want := Reading{CPU: 39.5, Disk: 34.5, Battery: 27}
	if got != want {
		t.Fatalf("Aggregate() = %+v, want %+v", got, want)
	}
}

func TestAggregateEmpty(t *testing.T) {
	if got := Aggregate(nil); got != (Reading{}) {
		t.Fatalf("Aggregate(nil) = %+v, want zero", got)
	}
}
