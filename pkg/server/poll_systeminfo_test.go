package server

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

func (e *env) computer(name string) store.Computer {
	e.t.Helper()
	var found store.Computer
	e.inTx(func(tx *store.Tx) error {
		computers, err := tx.Computers()
		for _, c := range computers {
			if c.Name == name {
				found = c
			}
		}
		return err
	})
	return found
}

func (e *env) pollWithInfo(computer string, info *screentimev1.SystemInfo) {
	e.t.Helper()
	if _, err := e.callWithInfo(computer, info); err != nil {
		e.t.Fatalf("Poll(%s): %v", computer, err)
	}
}

func TestPollStoresTheSystemInfoAndWhenThePollCame(t *testing.T) {
	e := newEnv(t)
	boot := e.now.Add(-5 * time.Hour).Unix()

	e.pollWithInfo("desktop", &screentimev1.SystemInfo{
		Hostname: "kid-pc", OsName: "Gentoo Linux", Kernel: "6.18", Architecture: "amd64",
		CpuModel: "AMD Ryzen 5", CpuCores: 12, MemoryBytes: 16 << 30, BootTime: boot, ClientVersion: "v1",
	})

	want := store.Computer{
		ID: 1, Name: "desktop", LastPoll: e.now,
		System: store.SystemInfo{
			Hostname: "kid-pc", OSName: "Gentoo Linux", Kernel: "6.18", Architecture: "amd64",
			CPUModel: "AMD Ryzen 5", CPUCores: 12, MemoryBytes: 16 << 30, BootTime: boot, ClientVersion: "v1",
		},
	}
	if diff := cmp.Diff(want, e.computer("desktop")); diff != "" {
		t.Errorf("desktop differs (-want +got):\n%s", diff)
	}
	if got := e.computer("laptop"); got.System.Reported() || !got.LastPoll.IsZero() {
		t.Errorf("laptop never polled but has %+v, polled %v", got.System, got.LastPoll)
	}
}

func TestPollOfAnOlderClientKeepsTheStoredInfoAndNotesThePoll(t *testing.T) {
	e := newEnv(t)
	e.pollWithInfo("desktop", &screentimev1.SystemInfo{Hostname: "kid-pc", ClientVersion: "v1"})
	e.now = e.now.Add(time.Minute)

	e.pollWithInfo("desktop", nil)

	got := e.computer("desktop")
	if got.System.Hostname != "kid-pc" || !got.LastPoll.Equal(e.now) {
		t.Errorf("after a poll without info: %+v, polled %v; want the kept info, polled %v", got.System, got.LastPoll, e.now)
	}
}

func TestPollDoesNotBelieveWhatAClientClaimsAboutItsComputer(t *testing.T) {
	e := newEnv(t)
	tooLong := "a" + strings.Repeat("é", 150) // 301 bytes; byte 200 is the middle of an "é"
	e.pollWithInfo("desktop", &screentimev1.SystemInfo{
		Hostname:      tooLong,
		OsName:        "Evil\x00\nLinux",
		Kernel:        "6.18",
		CpuCores:      1 << 30,
		MemoryBytes:   1 << 60,
		BootTime:      e.now.Add(48 * time.Hour).Unix(),
		ClientVersion: "v1",
	})

	got := e.computer("desktop").System

	if len(got.Hostname) != 199 || !utf8.ValidString(got.Hostname) {
		t.Errorf("hostname is %d bytes, valid %v; want 199 bytes, cut before the split character", len(got.Hostname), utf8.ValidString(got.Hostname))
	}
	if got.OSName != "EvilLinux" {
		t.Errorf("os name %q, want %q", got.OSName, "EvilLinux")
	}
	if got.CPUCores != 0 || got.MemoryBytes != 0 || got.BootTime != 0 {
		t.Errorf("implausible numbers kept: cores %d, memory %d, boot %d; want 0", got.CPUCores, got.MemoryBytes, got.BootTime)
	}
	if got.Kernel != "6.18" {
		t.Errorf("a sane value was changed to %q", got.Kernel)
	}
}

func TestABootTimeBefore2000IsNotBelieved(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	for _, boot := range []int64{-1, 1, minBootTime - 1} {
		if got := systemInfoFromPoll(&screentimev1.SystemInfo{BootTime: boot}, now).BootTime; got != 0 {
			t.Errorf("boot time %d kept as %d, want 0", boot, got)
		}
	}
	if got := systemInfoFromPoll(&screentimev1.SystemInfo{BootTime: minBootTime}, now).BootTime; got != minBootTime {
		t.Errorf("boot time 2000-01-01 became %d, want it kept", got)
	}
}
