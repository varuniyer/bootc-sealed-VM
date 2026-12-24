package commands

import (
	"regexp"
	"strings"
	"time"
)

// WaitForDefaultRoute returns once the kernel holds a default route, and fails after 90 seconds.
func WaitForDefaultRoute() bool {
	deadline := now().Add(90 * time.Second)
	for {
		routes, ok := readFile("/proc/net/route")
		// A line of the default route has the destination 0.0.0.0.
		if ok && regexp.MustCompile(`(?m)^[^\t\n]*\t00000000\t`).MatchString(routes) {
			return true
		}
		if !now().Before(deadline) {
			logLine("The kernel holds no default route after 90 seconds.")
			return false
		}
		pause(time.Second)
	}
}

// LinkPhc waits for the clock of the network device's PTP hardware clock and links /dev/ptp_ena to
// it. The step's time limit ends the wait.
func LinkPhc() bool {
	clock := ""
	for {
		clocks, _ := listDirectory("/sys/class/ptp")
		for _, name := range clocks {
			clockName, ok := readFile("/sys/class/ptp/" + name + "/clock_name")
			if ok && strings.HasPrefix(clockName, "ena-ptp-") {
				clock = name
			}
		}
		if clock != "" {
			break
		}
		pause(100 * time.Millisecond)
	}
	if !symlink(clock, "/dev/ptp_ena") {
		logLine("The link /dev/ptp_ena could not be made to " + clock + ".")
		return false
	}
	return true
}
