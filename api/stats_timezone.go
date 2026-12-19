package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	// Browsers send IANA zone names. Minimal Linux images (containers,
	// chroots) often ship without /usr/share/zoneinfo; the embedded database
	// is what time.LoadLocation falls back to there.
	_ "time/tzdata"

	"github.com/gin-gonic/gin"
)

const (
	maxStatsTimeZoneNameLength    = 64
	maxStatsTimeZoneOffsetMinutes = 14 * 60
)

// statsRequestLocation returns the zone the requester counts days and hours
// in: the IANA name in ?tz= (Intl.DateTimeFormat().resolvedOptions().timeZone),
// else the fixed offset in ?tzOffset= (minutes east of UTC, that is
// -Date.getTimezoneOffset()), else the server's zone. Unusable values fall
// back silently: a browser setting must never make the stats page fail.
func statsRequestLocation(c *gin.Context) *time.Location {
	return resolveStatsLocation(c.Query("tz"), c.Query("tzOffset"))
}

func resolveStatsLocation(name, offsetMinutes string) *time.Location {
	if location, ok := loadStatsTimeZone(name); ok {
		return location
	}
	if location, ok := parseStatsTimeZoneOffset(offsetMinutes); ok {
		return location
	}
	return time.Local
}

func loadStatsTimeZone(name string) (*time.Location, bool) {
	name = strings.TrimSpace(name)
	if name == "" || name == "Local" || len(name) > maxStatsTimeZoneNameLength {
		return nil, false
	}
	// IANA names are ASCII letters, digits and "/_+-". Refusing anything else,
	// and absolute or parent paths, keeps the name inside the zone database.
	if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return nil, false
	}
	for _, r := range name {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("/_+-", r)) {
			return nil, false
		}
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, false
	}
	return location, true
}

func parseStatsTimeZoneOffset(raw string) (*time.Location, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes < -maxStatsTimeZoneOffsetMinutes || minutes > maxStatsTimeZoneOffsetMinutes {
		return nil, false
	}
	if minutes == 0 {
		return time.UTC, true
	}
	sign, absolute := '+', minutes
	if minutes < 0 {
		sign, absolute = '-', -minutes
	}
	return time.FixedZone(fmt.Sprintf("UTC%c%02d:%02d", sign, absolute/60, absolute%60), minutes*60), true
}
