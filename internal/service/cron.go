package service

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type cronSchedule struct {
	min, hour, dom, mon, dow [64]bool
	interval                 time.Duration
}

// ParseCronExpr parses standard 5-field cron expressions ("min hour dom month dow")
// as well as @hourly, @daily, @weekly, and "@every <duration>".
func ParseCronExpr(raw string) (*cronSchedule, error) {
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return nil, fmt.Errorf("cron expression is required")
	}
	low := strings.ToLower(expr)
	if strings.HasPrefix(low, "@every ") {
		d, err := time.ParseDuration(strings.TrimSpace(expr[len("@every "):]))
		if err != nil || d < time.Minute {
			return nil, fmt.Errorf("@every duration must be valid and >= 1m")
		}
		return &cronSchedule{interval: d}, nil
	}
	switch low {
	case "@hourly":
		expr = "0 * * * *"
	case "@daily", "@midnight":
		expr = "0 0 * * *"
	case "@weekly":
		expr = "0 0 * * 0"
	case "@monthly":
		expr = "0 0 1 * *"
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields (minute hour dom month dow)")
	}
	sc := &cronSchedule{}
	var err error
	if err = parseCronField(fields[0], 0, 59, &sc.min); err != nil {
		return nil, fmt.Errorf("minute field: %w", err)
	}
	if err = parseCronField(fields[1], 0, 23, &sc.hour); err != nil {
		return nil, fmt.Errorf("hour field: %w", err)
	}
	if err = parseCronField(fields[2], 1, 31, &sc.dom); err != nil {
		return nil, fmt.Errorf("day-of-month field: %w", err)
	}
	if err = parseCronField(fields[3], 1, 12, &sc.mon); err != nil {
		return nil, fmt.Errorf("month field: %w", err)
	}
	if err = parseCronField(fields[4], 0, 7, &sc.dow); err != nil {
		return nil, fmt.Errorf("day-of-week field: %w", err)
	}
	if sc.dow[7] {
		sc.dow[0] = true
	}
	return sc, nil
}

func parseCronField(field string, minV, maxV int, out *[64]bool) error {
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty cron segment")
		}
		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			base, stepStr, _ := strings.Cut(part, "/")
			s, err := strconv.Atoi(strings.TrimSpace(stepStr))
			if err != nil || s <= 0 {
				return fmt.Errorf("invalid step %q", part)
			}
			step = s
			rangePart = strings.TrimSpace(base)
		}
		lo, hi := minV, maxV
		if rangePart != "*" {
			if strings.Contains(rangePart, "-") {
				aStr, bStr, _ := strings.Cut(rangePart, "-")
				a, err1 := strconv.Atoi(strings.TrimSpace(aStr))
				b, err2 := strconv.Atoi(strings.TrimSpace(bStr))
				if err1 != nil || err2 != nil || a < minV || b > maxV || a > b {
					return fmt.Errorf("invalid range %q", part)
				}
				lo, hi = a, b
			} else {
				v, err := strconv.Atoi(rangePart)
				if err != nil || v < minV || v > maxV {
					return fmt.Errorf("invalid value %q", part)
				}
				lo = v
				if !strings.Contains(part, "/") {
					hi = v
				}
			}
		}
		for v := lo; v <= hi; v += step {
			out[v] = true
		}
	}
	return nil
}

// NextCronTime computes the next firing time strictly after `after` in the requested IANA timezone.
func NextCronTime(expr, tz string, after time.Time) (time.Time, error) {
	sc, err := ParseCronExpr(expr)
	if err != nil {
		return time.Time{}, err
	}
	if sc.interval > 0 {
		return after.UTC().Add(sc.interval).Truncate(time.Second), nil
	}
	loc := time.UTC
	if strings.TrimSpace(tz) != "" {
		l, lerr := time.LoadLocation(strings.TrimSpace(tz))
		if lerr != nil {
			return time.Time{}, fmt.Errorf("invalid timezone %q: %w", tz, lerr)
		}
		loc = l
	}
	t := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(2, 0, 0)
	for t.Before(limit) {
		if !sc.mon[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !sc.dom[t.Day()] || !sc.dow[int(t.Weekday())] {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if !sc.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if !sc.min[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("no matching schedule time within 2 years for %q", expr)
}
