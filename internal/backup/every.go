package backup

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Frequencies are typed by a person into a form, so the accepted spellings are
// the ones people reach for — "1d", "12h", "2w" — rather than Go's, which has
// no day and no week. Go's own forms still parse, so "36h" works too.
const (
	// MinEvery bounds how often a schedule may fire. A snapshot is a full copy
	// of every sync database; under five minutes the disk fills with copies of
	// nothing new, and the scheduler only looks once a minute anyway.
	MinEvery = 5 * time.Minute
	// MaxEvery is a year. Beyond that the schedule is a file somebody forgot.
	MaxEvery = 365 * 24 * time.Hour
)

var everyRe = regexp.MustCompile(`^(\d+)\s*([mhdw]|min|mins|minute|minutes|hr|hrs|hour|hours|day|days|wk|wks|week|weeks)$`)

// ParseEvery reads a frequency as typed: a number and a unit, where the unit is
// minutes, hours, days or weeks in any common spelling, or a plain Go duration.
// The result is bounded to [MinEvery, MaxEvery], and the error names the rule
// rather than the parser.
func ParseEvery(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, fmt.Errorf("a frequency is required — write it like 12h, 1d or 2w")
	}
	var d time.Duration
	if m := everyRe.FindStringSubmatch(s); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("%q is not a frequency — write it like 12h, 1d or 2w", s)
		}
		switch m[2][0] {
		case 'm':
			d = time.Duration(n) * time.Minute
		case 'h':
			d = time.Duration(n) * time.Hour
		case 'd':
			d = time.Duration(n) * 24 * time.Hour
		case 'w':
			d = time.Duration(n) * 7 * 24 * time.Hour
		}
	} else {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("%q is not a frequency — write it like 12h, 1d or 2w", s)
		}
		d = parsed
	}
	if d < MinEvery {
		return 0, fmt.Errorf("the shortest frequency is %s", FormatEvery(MinEvery))
	}
	if d > MaxEvery {
		return 0, fmt.Errorf("the longest frequency is %s", FormatEvery(MaxEvery))
	}
	return d, nil
}

// FormatEvery spells a frequency the way a person would: "every day", "every
// 2 weeks", "every 6 hours". Round multiples collapse upward — 168h is a week —
// and anything else is said in the largest unit that divides it.
func FormatEvery(d time.Duration) string {
	const (
		day  = 24 * time.Hour
		week = 7 * day
	)
	n, unit := int64(0), ""
	switch {
	case d >= week && d%week == 0:
		n, unit = int64(d/week), "week"
	case d >= day && d%day == 0:
		n, unit = int64(d/day), "day"
	case d >= time.Hour && d%time.Hour == 0:
		n, unit = int64(d/time.Hour), "hour"
	default:
		n, unit = int64(d/time.Minute), "minute"
	}
	if n == 1 {
		return "every " + unit
	}
	return fmt.Sprintf("every %d %ss", n, unit)
}

// ShortEvery is the compact form for a table cell: "1d", "2w", "6h", "30m".
func ShortEvery(d time.Duration) string {
	const (
		day  = 24 * time.Hour
		week = 7 * day
	)
	switch {
	case d >= week && d%week == 0:
		return fmt.Sprintf("%dw", d/week)
	case d >= day && d%day == 0:
		return fmt.Sprintf("%dd", d/day)
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	default:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
}
