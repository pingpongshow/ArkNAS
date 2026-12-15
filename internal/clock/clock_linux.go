package clock

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"arrayinspect/internal/guard"
)

// See looks how the clock is, and asks the time server that was used last how far it's off.
func See(ctx context.Context, zone string, hand bool, own []string) Seen {
	x := Seen{Zone: zone, Hand: hand}
	out, _ := exec.CommandContext(ctx, "timedatectl", "show-timesync", "--all").Output()
	x.Server, x.Asked, x.Usual = message(string(out))
	if !hand {
		var t syscall.Timex
		const unsure, wrong = 0x40, 5 // STA_UNSYNC and TIME_ERROR of the kernel
		state, err := syscall.Adjtimex(&t)
		x.Right = err == nil && state != wrong && t.Status&unsure == 0
		switch {
		case x.Right && x.Server != "":
			if a := lately(ctx, x.Server); a.Good {
				x.Off = &a.Off
			}
		case !x.Right && len(own) > 0:
			x.Why = "None of your time servers has answered yet"
		case !x.Right:
			x.Why = "No time server has answered yet. Is there a way to the internet?"
		}
	} else {
		x.Server, x.Asked = "", time.Time{}
	}
	x.Now = time.Now()
	return x
}

// Serve starts or stops asking time servers.
func Serve(on bool) error {
	what := "stop"
	if on {
		what = "start"
	}
	if out, err := exec.Command("systemctl", what, "systemd-timesyncd.service").CombinedOutput(); err != nil {
		return fmt.Errorf("the service for time servers can't be changed: %s", out)
	}
	return nil
}

// Set puts the clock to a time, also the one that goes on while the computer is off.
func Set(t time.Time) error {
	if err := Plausible(t); err != nil {
		return err
	}
	v := syscall.NsecToTimeval(t.UnixNano())
	if err := syscall.Settimeofday(&v); err != nil {
		return fmt.Errorf("the clock can't be set: %w", err)
	}
	if guard.Left() {
		return nil // Windows counts in another way, and would show a wrong time
	}
	f, err := os.OpenFile("/dev/rtc0", os.O_RDWR, 0)
	if err != nil {
		return nil // some computers have none. Then it only counts until they are switched off
	}
	defer f.Close()
	u := time.Now().UTC()
	r := [9]int32{int32(u.Second()), int32(u.Minute()), int32(u.Hour()), int32(u.Day()), int32(u.Month()) - 1, int32(u.Year()) - 1900}
	const set = 0x4024700a // RTC_SET_TIME
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), set, uintptr(unsafe.Pointer(&r))); e != 0 {
		return fmt.Errorf("the time is set, but the computer's own clock doesn't keep it: %w", e)
	}
	return nil
}
