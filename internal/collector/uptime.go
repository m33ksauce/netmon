package collector

import (
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func GetUptime() string {
	switch runtime.GOOS {
	case "linux":
		return getUptimeLinux()
	case "darwin":
		return getUptimeDarwin()
	default:
		return "unknown"
	}
}

func getUptimeLinux() string {
	// Read /proc/uptime: "12345.67 12300.00"
	out, err := exec.Command("cat", "/proc/uptime").Output()
	if err != nil {
		return "unknown"
	}
	fields := strings.Fields(string(out))
	if len(fields) < 1 {
		return "unknown"
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "unknown"
	}
	return formatDuration(time.Duration(secs) * time.Second)
}

func getUptimeDarwin() string {
	out, err := exec.Command("sysctl", "-n", "kern.boottime").Output()
	if err != nil {
		return "unknown"
	}
	// Output: "{ sec = 1708900000, usec = 0 } ..."
	s := string(out)
	idx := strings.Index(s, "sec = ")
	if idx == -1 {
		return "unknown"
	}
	s = s[idx+6:]
	end := strings.Index(s, ",")
	if end == -1 {
		return "unknown"
	}
	bootSec, err := strconv.ParseInt(strings.TrimSpace(s[:end]), 10, 64)
	if err != nil {
		return "unknown"
	}
	uptime := time.Since(time.Unix(bootSec, 0))
	return formatDuration(uptime)
}

func formatDuration(d time.Duration) string {
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}
