package fan

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestModeValid(t *testing.T) {
	for _, m := range []Mode{ModeAuto, ModeCool, ModeMax} {
		if !m.Valid() {
			t.Fatalf("%q should be valid", m)
		}
	}
	for _, m := range []Mode{"", "fan", "MAX"} {
		if m.Valid() {
			t.Fatalf("%q should be invalid", m)
		}
	}
}

func TestProtocolRoundTrip(t *testing.T) {
	in := Request{Cmd: CmdSet, Mode: ModeCool}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Request
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
	resp := Response{OK: true, Version: HelperVersion, Mode: ModeMax, Fans: []FanStatus{{Index: 0, RPM: 3000, Min: 2317, Max: 6550, Target: 6550, Manual: true}}}
	b, err = json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var got Response
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Version != HelperVersion || got.Mode != ModeMax || len(got.Fans) != 1 || got.Fans[0].Target != 6550 || !got.Fans[0].Manual {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestErrorForCode(t *testing.T) {
	if !errors.Is(errorForCode(ErrCodeNoFans), ErrNoFans) {
		t.Fatal("no_fans")
	}
	if !errors.Is(errorForCode(ErrCodeSMCFailed), ErrSMC) {
		t.Fatal("smc_failed")
	}
	if !errors.Is(errorForCode(ErrCodeBadRequest), ErrBadRequest) {
		t.Fatal("bad_request")
	}
	if err := errorForCode("other"); err == nil || err.Error() == "" {
		t.Fatal("unknown code should produce an error")
	}
}
