//go:build darwin && arm64

package hw

import (
	"errors"
	"fmt"
)

type smcFanBackend struct{}

// NewFanBackend 返回 AppleSMC 风扇读写后端；只有 root 能成功写入。
func NewFanBackend() FanBackend { return smcFanBackend{} }

func (smcFanBackend) Fans() ([]FanInfo, error) {
	if !loadLibs() {
		return nil, ErrSMCUnavailable
	}
	smcMu.Lock()
	defer smcMu.Unlock()
	if !smcReadyLocked() {
		return nil, ErrSMCUnavailable
	}
	return readFansLocked()
}

func (smcFanBackend) SetManual(index int, targetRPM float64) error {
	if !loadLibs() {
		return ErrSMCUnavailable
	}
	smcMu.Lock()
	defer smcMu.Unlock()
	if !smcReadyLocked() {
		return ErrSMCUnavailable
	}
	return setManualLocked(index, targetRPM)
}

func (smcFanBackend) SetAuto(index int) error {
	if !loadLibs() {
		return ErrSMCUnavailable
	}
	smcMu.Lock()
	defer smcMu.Unlock()
	if !smcReadyLocked() {
		return ErrSMCUnavailable
	}
	return setAutoLocked(index)
}

func smcFanValueLocked(key uint32) (float64, bool) {
	dt, data, ok := smcReadLocked(key)
	if !ok {
		return 0, false
	}
	return decodeFanValue(dt, data)
}

func fanCountLocked() (int, error) {
	_, data, ok := smcReadLocked(keyUint32("FNum"))
	if !ok || len(data) < 1 {
		return 0, ErrSMCUnavailable
	}
	count := int(data[0])
	if count <= 0 {
		return 0, ErrNoFans
	}
	if count > 10 {
		count = 10
	}
	return count, nil
}

func readFansLocked() ([]FanInfo, error) {
	count, err := fanCountLocked()
	if err != nil {
		return nil, err
	}
	fans := make([]FanInfo, 0, count)
	for i := 0; i < count; i++ {
		prefix := fmt.Sprintf("F%d", i)
		dt, data, ok := smcReadLocked(keyUint32(prefix + "Ac"))
		if !ok {
			return nil, fmt.Errorf("read %sAc failed", prefix)
		}
		rpm, ok := decodeFanValue(dt, data)
		if !ok {
			return nil, fmt.Errorf("decode %sAc failed", prefix)
		}
		f := FanInfo{Index: i, RPM: rpm}
		if v, ok := smcFanValueLocked(keyUint32(prefix + "Mn")); ok {
			f.Min = v
		}
		if v, ok := smcFanValueLocked(keyUint32(prefix + "Mx")); ok {
			f.Max = v
		}
		if v, ok := smcFanValueLocked(keyUint32(prefix + "Tg")); ok {
			f.Target = v
		}
		if k, ok := fanModeKeyLocked(i); ok {
			f.ModeKey = smcKeyString(k)
			if dt, data, ok := smcReadLocked(k); ok {
				if manual, ok := decodeFanMode(dt, data); ok {
					f.Manual = manual
				}
			}
		}
		fans = append(fans, f)
	}
	return fans, nil
}

// writeFanModeLocked 写模式键；SMC 返回 0x82/0x92（或其它失败）时尝试用 Ftst 解锁后重试一次。
func writeFanModeLocked(modeKey uint32, value byte) (uint8, bool) {
	res, ok := smcWriteLocked(modeKey, []byte{value})
	if ok && res == 0 {
		return 0, true
	}
	ftst := keyUint32("Ftst")
	if _, okInfo := smcKeyInfoLocked(ftst); !okInfo {
		return res, ok
	}
	if r, okW := smcWriteLocked(ftst, []byte{1}); !okW || r != 0 {
		return res, ok
	}
	return smcWriteLocked(modeKey, []byte{value})
}

func setManualLocked(index int, targetRPM float64) error {
	count, err := fanCountLocked()
	if err != nil {
		return err
	}
	if index < 0 || index >= count {
		return fmt.Errorf("fan index %d out of range", index)
	}
	prefix := fmt.Sprintf("F%d", index)
	minRPM, okMin := smcFanValueLocked(keyUint32(prefix + "Mn"))
	maxRPM, okMax := smcFanValueLocked(keyUint32(prefix + "Mx"))
	if !okMin || !okMax || maxRPM <= 0 || minRPM > maxRPM {
		return fmt.Errorf("invalid fan range [%v, %v]", minRPM, maxRPM)
	}
	target := targetRPM
	if target < minRPM {
		target = minRPM
	}
	if target > maxRPM {
		target = maxRPM
	}
	modeKey, ok := fanModeKeyLocked(index)
	if !ok {
		return errors.New("fan mode key not found")
	}
	if res, ok := writeFanModeLocked(modeKey, 1); !ok || res != 0 {
		return fmt.Errorf("write fan mode failed: result=%d", res)
	}
	targetKey := keyUint32(prefix + "Tg")
	dt, _, ok := smcReadLocked(targetKey)
	if !ok {
		return fmt.Errorf("read %sTg failed", prefix)
	}
	data, ok := encodeFanValue(dt, target)
	if !ok {
		return fmt.Errorf("encode %sTg failed", prefix)
	}
	if res, ok := smcWriteLocked(targetKey, data); !ok || res != 0 {
		return fmt.Errorf("write %sTg failed: result=%d", prefix, res)
	}
	return nil
}

func setAutoLocked(index int) error {
	count, err := fanCountLocked()
	if err != nil {
		return err
	}
	if index < 0 || index >= count {
		return fmt.Errorf("fan index %d out of range", index)
	}
	modeKey, ok := fanModeKeyLocked(index)
	if !ok {
		return errors.New("fan mode key not found")
	}
	if res, ok := writeFanModeLocked(modeKey, 0); !ok || res != 0 {
		return fmt.Errorf("write fan auto mode failed: result=%d", res)
	}
	return nil
}
