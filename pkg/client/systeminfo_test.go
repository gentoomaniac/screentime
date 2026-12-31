package client

import (
	"errors"
	"io/fs"
	"runtime"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
)

// fakeMachine serves files from a map; a file not in it does not exist.
type fakeMachine struct {
	files       map[string]string
	hostname    string
	hostnameErr error
}

func (f fakeMachine) ReadFile(name string) ([]byte, error) {
	content, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(content), nil
}

func (f fakeMachine) Hostname() (string, error) {
	if f.hostnameErr != nil {
		return "", f.hostnameErr
	}
	return f.hostname, nil
}

func healthyMachine() fakeMachine {
	return fakeMachine{
		hostname: "kid-laptop",
		files: map[string]string{
			"/etc/os-release":            "NAME=Gentoo\nPRETTY_NAME=\"Gentoo Linux\"\nID=gentoo\n",
			"/proc/sys/kernel/osrelease": "6.18.63-gentoo\n",
			"/proc/cpuinfo":              "processor\t: 0\nmodel name\t: AMD Ryzen 5 5600\nflags\t: fpu\n\nprocessor\t: 1\nmodel name\t: AMD Ryzen 5 5600\n",
			"/proc/meminfo":              "MemTotal:       16384000 kB\nMemFree:         1000 kB\n",
			"/proc/stat":                 "cpu  1 2 3\nbtime 1767000000\nprocesses 5\n",
		},
	}
}

func TestGatherSystemInfoReadsEveryField(t *testing.T) {
	captureLogs(t)

	got := GatherSystemInfo(healthyMachine(), "v1.2.3")

	want := &screentimev1.SystemInfo{
		Hostname:      "kid-laptop",
		OsName:        "Gentoo Linux",
		Kernel:        "6.18.63-gentoo",
		Architecture:  runtime.GOARCH,
		CpuModel:      "AMD Ryzen 5 5600",
		CpuCores:      2,
		MemoryBytes:   16384000 * 1024,
		BootTime:      1767000000,
		ClientVersion: "v1.2.3",
	}
	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("system info differs (-want +got):\n%s", diff)
	}
}

func TestGatherSystemInfoLeavesWhatItCannotReadEmptyAndLogsEachOnce(t *testing.T) {
	captureLogs(t, "could not read system information", "could not read system information", "could not read system information")
	machine := healthyMachine()
	machine.hostnameErr = errors.New("no hostname")
	delete(machine.files, "/etc/os-release")
	machine.files["/proc/meminfo"] = "MemFree: 1 kB\n"

	got := GatherSystemInfo(machine, "v1")

	want := &screentimev1.SystemInfo{
		Kernel: "6.18.63-gentoo", Architecture: runtime.GOARCH, CpuModel: "AMD Ryzen 5 5600", CpuCores: 2,
		BootTime: 1767000000, ClientVersion: "v1",
	}
	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("system info differs (-want +got):\n%s", diff)
	}
}

func TestGatherSystemInfoKeepsTheCoresOfACPUWithoutModelName(t *testing.T) {
	captureLogs(t, "could not read system information")
	machine := healthyMachine()
	machine.files["/proc/cpuinfo"] = "processor\t: 0\nprocessor\t: 1\nprocessor\t: 2\nHardware\t: BCM2835\n"

	got := GatherSystemInfo(machine, "v1")

	if got.CpuModel != "" || got.CpuCores != 3 {
		t.Errorf("cpu %q with %d cores, want none with 3 cores", got.CpuModel, got.CpuCores)
	}
}

func TestGatherSystemInfoUnquotesTheOSName(t *testing.T) {
	captureLogs(t)
	machine := healthyMachine()
	machine.files["/etc/os-release"] = "PRETTY_NAME='Debian GNU/Linux 12 (bookworm)'\n"

	if got := GatherSystemInfo(machine, "v1").OsName; got != "Debian GNU/Linux 12 (bookworm)" {
		t.Errorf("os name %q", got)
	}
}
