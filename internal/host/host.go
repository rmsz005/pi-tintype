// Package host reports the Pi's health: temperature, load, memory, uptime, disk.
package host

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Stats reports the Pi's health for the dashboard header.
func Stats(dataDir string) map[string]any {
	out := map[string]any{}
	if t, err := strconv.Atoi(readTrim("/sys/class/thermal/thermal_zone0/temp")); err == nil {
		out["tempC"] = float64(t) / 1000
	}
	if f := strings.Fields(readTrim("/proc/loadavg")); len(f) > 0 {
		out["load"] = f[0]
	}
	for _, l := range strings.Split(readTrim("/proc/meminfo"), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemAvailable:" {
			if kb, err := strconv.Atoi(f[1]); err == nil {
				out["memAvailMB"] = kb / 1024
			}
		}
	}
	if f := strings.Fields(readTrim("/proc/uptime")); len(f) > 0 {
		if s, err := strconv.ParseFloat(f[0], 64); err == nil {
			out["uptimeS"] = int(s)
		}
	}
	var st syscall.Statfs_t
	if syscall.Statfs(dataDir, &st) == nil {
		out["diskFree"] = st.Bavail * uint64(st.Bsize)
		out["diskTotal"] = st.Blocks * uint64(st.Bsize)
	}
	return out
}
