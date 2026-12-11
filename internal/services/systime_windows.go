//go:build windows

package services

import (
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

var procSetSystemTime = syscall.NewLazyDLL("kernel32.dll").NewProc("SetSystemTime")

type windowsSystemTime struct {
	Year         uint16
	Month        uint16
	DayOfWeek    uint16
	Day          uint16
	Hour         uint16
	Minute       uint16
	Second       uint16
	Milliseconds uint16
}

const (
	winErrorPrivilegeNotHeld syscall.Errno = 1314
	winErrorAccessDenied     syscall.Errno = 5
)

func setSystemClock(t time.Time) error {
	u := t.UTC()
	st := windowsSystemTime{
		Year:         uint16(u.Year()),
		Month:        uint16(u.Month()),
		DayOfWeek:    uint16(u.Weekday()),
		Day:          uint16(u.Day()),
		Hour:         uint16(u.Hour()),
		Minute:       uint16(u.Minute()),
		Second:       uint16(u.Second()),
		Milliseconds: uint16(u.Nanosecond() / int(time.Millisecond)),
	}
	ok, _, callErr := procSetSystemTime.Call(uintptr(unsafe.Pointer(&st)))
	if ok != 0 {
		return nil
	}

	var errno syscall.Errno
	if errors.As(callErr, &errno) && (errno == winErrorPrivilegeNotHeld || errno == winErrorAccessDenied) {
		return errNeedAdmin
	}
	return fmt.Errorf("修改系统时间失败: %v", callErr)
}
