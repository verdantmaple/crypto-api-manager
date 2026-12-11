//go:build !windows

package services

import (
	"errors"
	"time"
)

func setSystemClock(t time.Time) error {
	_ = t
	return errors.New("只支持在 Windows 上修改系统时间")
}
