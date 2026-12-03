package triggers

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MatchCron reports whether a standard 5-field cron expression matches t
// (minute precision). Supported field syntax: *, lists (a,b), ranges (a-b),
// steps (*/n, a-b/n, a/n), and numeric values.
func MatchCron(expr string, t time.Time) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return false, fmt.Errorf("cron: expected 5 fields, got %d", len(fields))
	}
	values := [5]int{t.Minute(), t.Hour(), t.Day(), int(t.Month()), int(t.Weekday())}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}
	for i, field := range fields {
		ok, err := matchField(field, values[i], bounds[i][0], bounds[i][1])
		if err != nil {
			return false, fmt.Errorf("cron: field %d: %w", i+1, err)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func matchField(field string, value, min, max int) (bool, error) {
	if strings.TrimSpace(field) == "" {
		return false, fmt.Errorf("empty field")
	}
	for _, part := range strings.Split(field, ",") {
		ok, err := matchPart(strings.TrimSpace(part), value, min, max)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func matchPart(part string, value, min, max int) (bool, error) {
	if part == "" {
		return false, fmt.Errorf("empty list entry")
	}
	step := 1
	base := part
	if slash := strings.IndexByte(part, '/'); slash >= 0 {
		base = part[:slash]
		n, err := strconv.Atoi(part[slash+1:])
		if err != nil || n <= 0 {
			return false, fmt.Errorf("bad step %q", part)
		}
		step = n
	}

	if base == "*" || base == "?" {
		return (value-min)%step == 0, nil
	}
	if dash := strings.IndexByte(base, '-'); dash > 0 {
		lo, err := strconv.Atoi(base[:dash])
		if err != nil {
			return false, fmt.Errorf("bad range start %q", base)
		}
		hi, err := strconv.Atoi(base[dash+1:])
		if err != nil {
			return false, fmt.Errorf("bad range end %q", base)
		}
		if hi == 7 && max == 6 {
			hi = 6
		}
		if lo > hi {
			return false, fmt.Errorf("bad range %q", base)
		}
		if value < lo || value > hi {
			return false, nil
		}
		return (value-lo)%step == 0, nil
	}
	n, err := strconv.Atoi(base)
	if err != nil {
		return false, fmt.Errorf("bad value %q", base)
	}
	if n == 7 && max == 6 {
		n = 0
	}
	if n < min || n > max {
		return false, fmt.Errorf("value %d outside [%d,%d]", n, min, max)
	}
	if step > 1 {
		return value >= n && (value-n)%step == 0, nil
	}
	return value == n, nil
}
