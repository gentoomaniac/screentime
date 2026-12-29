package server

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// LoadLocation returns the time zone with that IANA name. With an empty name it takes the
// machine's own zone, which must have a name because the clients get it by name.
func LoadLocation(name string) (*time.Location, error) {
	if name == "" {
		name = zoneName(os.Getenv("TZ"), localtimeTarget())
		if name == "" {
			return nil, fmt.Errorf("the machine's time zone has no IANA name (TZ and /etc/localtime don't give one); set --time-zone")
		}
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("time zone %q: %w", name, err)
	}
	return location, nil
}

func localtimeTarget() string {
	target, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	return target
}

// zoneName finds the IANA name from the TZ variable, or else from where /etc/localtime points
// ("../usr/share/zoneinfo/Europe/Berlin"). It returns "" if neither names a zone.
func zoneName(tz, localtimeTarget string) string {
	if tz = strings.TrimPrefix(tz, ":"); tz != "" {
		return tz
	}
	_, name, found := strings.Cut(localtimeTarget, "zoneinfo/")
	if !found {
		return ""
	}
	return name
}
