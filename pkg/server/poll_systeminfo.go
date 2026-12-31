package server

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// What a client may claim about its computer; more than this is not believed.
const (
	maxInfoTextBytes = 200
	maxCPUCores      = 4096
	maxMemoryBytes   = 1 << 50 // 1 PiB
)

// minBootTime is 2000-01-01: a computer booted before that has a clock that is wrong.
const minBootTime = 946684800

// systemInfoFromPoll turns what a client sent into what is stored: text cut to a sane length and
// stripped of anything that is not printable, numbers outside what a real computer has taken as
// unknown (0). It returns nil for a client that sent none.
func systemInfoFromPoll(sent *screentimev1.SystemInfo, now time.Time) *store.SystemInfo {
	if sent == nil {
		return nil
	}
	info := &store.SystemInfo{
		Hostname:      cleanText(sent.Hostname),
		OSName:        cleanText(sent.OsName),
		Kernel:        cleanText(sent.Kernel),
		Architecture:  cleanText(sent.Architecture),
		CPUModel:      cleanText(sent.CpuModel),
		ClientVersion: cleanText(sent.ClientVersion),
	}
	if sent.CpuCores <= maxCPUCores {
		info.CPUCores = int(sent.CpuCores)
	}
	if sent.MemoryBytes <= maxMemoryBytes {
		info.MemoryBytes = int64(sent.MemoryBytes)
	}
	if sent.BootTime >= minBootTime && sent.BootTime <= now.Add(24*time.Hour).Unix() {
		info.BootTime = sent.BootTime
	}
	return info
}

// cleanText drops unprintable characters, then cuts the text to at most
// maxInfoTextBytes without splitting a character. Invalid UTF-8 never gets here: the protobuf
// decoder refuses it.
func cleanText(text string) string {
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)
	if len(text) <= maxInfoTextBytes {
		return text
	}
	cut := maxInfoTextBytes
	for !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
