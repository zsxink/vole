package fan

import "fmt"

const (
	CmdSet    = "set"
	CmdHold   = "hold"
	CmdStatus = "status"
)

const (
	ErrCodeBadRequest = "bad_request"
	ErrCodeNoFans     = "no_fans"
	ErrCodeSMCFailed  = "smc_failed"
	ErrCodeUnknownCmd = "unknown_cmd"
)

// Request 是客户端发给 helper 的一行 JSON。
type Request struct {
	Cmd  string `json:"cmd"`
	Mode Mode   `json:"mode,omitempty"`
}

// FanStatus 是一个风扇在响应里的状态。
type FanStatus struct {
	Index  int     `json:"index"`
	RPM    float64 `json:"rpm"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	Target float64 `json:"target"`
	Manual bool    `json:"manual"`
}

// Response 是 helper 返回的一行 JSON。
type Response struct {
	OK      bool        `json:"ok"`
	Version int         `json:"version"`
	Mode    Mode        `json:"mode"`
	Fans    []FanStatus `json:"fans,omitempty"`
	Error   string      `json:"error,omitempty"`
}

func errorForCode(code string) error {
	switch code {
	case ErrCodeNoFans:
		return ErrNoFans
	case ErrCodeSMCFailed:
		return ErrSMC
	case ErrCodeBadRequest:
		return ErrBadRequest
	case ErrCodeUnknownCmd:
		return ErrBadRequest
	default:
		return fmt.Errorf("fan helper: %s", code)
	}
}
