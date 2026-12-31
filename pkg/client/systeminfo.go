package client

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
)

// SystemSource is where the system information is read from, so tests need no real machine.
type SystemSource interface {
	ReadFile(name string) ([]byte, error)
	Hostname() (string, error)
}

// OSSource reads the running machine.
type OSSource struct{}

func (OSSource) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (OSSource) Hostname() (string, error)            { return os.Hostname() }

// GatherSystemInfo reads what the server shows about the computer (design/protocol.md). None of it
// changes while the client runs, so it is read once. A field that cannot be read stays empty and
// is logged, once, here; the poll never fails over it.
func GatherSystemInfo(source SystemSource, clientVersion string) *screentimev1.SystemInfo {
	info := &screentimev1.SystemInfo{Architecture: runtime.GOARCH, ClientVersion: clientVersion}
	unreadable := func(field string, err error) {
		log.Warn().Err(err).Str("field", field).Msg("could not read system information")
	}

	var err error
	if info.Hostname, err = source.Hostname(); err != nil {
		unreadable("hostname", err)
	}
	if info.OsName, err = readOSName(source); err != nil {
		unreadable("os_name", err)
	}
	kernel, err := source.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		unreadable("kernel", err)
	}
	info.Kernel = strings.TrimSpace(string(kernel))
	if info.CpuModel, info.CpuCores, err = readCPU(source); err != nil {
		unreadable("cpu", err)
	}
	if info.MemoryBytes, err = readMemory(source); err != nil {
		unreadable("memory_bytes", err)
	}
	if info.BootTime, err = readBootTime(source); err != nil {
		unreadable("boot_time", err)
	}
	return info
}

// readOSName is PRETTY_NAME of /etc/os-release, whose values may be quoted.
func readOSName(source SystemSource) (string, error) {
	data, err := source.ReadFile("/etc/os-release")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimSpace(value), `"'`), nil
		}
	}
	return "", errors.New("no PRETTY_NAME in /etc/os-release")
}

// readCPU returns the model of the first CPU and the number of logical CPUs. Some architectures
// (arm) name no model in cpuinfo; that is an error, the cores are still returned.
func readCPU(source SystemSource) (model string, cores uint32, err error) {
	data, err := source.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "", 0, err
	}
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(key) {
		case "processor":
			cores++
		case "model name":
			if model == "" {
				model = strings.TrimSpace(value)
			}
		}
	}
	if model == "" {
		return "", cores, errors.New("no model name in /proc/cpuinfo")
	}
	return model, cores, nil
}

// readMemory is MemTotal of /proc/meminfo, which the kernel gives in kB (1024 bytes).
func readMemory(source SystemSource) (uint64, error) {
	data, err := source.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "MemTotal:" && fields[2] == "kB" {
			kilobytes, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, fmt.Errorf("MemTotal: %w", err)
			}
			return kilobytes * 1024, nil
		}
	}
	return 0, errors.New("no MemTotal in /proc/meminfo")
}

// readBootTime is btime of /proc/stat, in unix seconds.
func readBootTime(source SystemSource) (int64, error) {
	data, err := source.ReadFile("/proc/stat")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			return strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		}
	}
	return 0, errors.New("no btime in /proc/stat")
}
