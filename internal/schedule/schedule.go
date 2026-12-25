package schedule

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	BlockOnline  = "online"
	BlockOffline = "offline"

	MaxCalendarBlocks = 2000
)

// CalendarBlock schedules a specific calendar date and time range to keep a
// workspace online or offline, taking precedence over the recurring Window.
type CalendarBlock struct {
	ID    string `json:"id"`
	Date  string `json:"date"`           // YYYY-MM-DD in schedule timezone
	Start string `json:"start"`          // HH:MM (00:00..23:59)
	End   string `json:"end"`            // HH:MM (00:01..24:00)
	Type  string `json:"type"`           // "online" or "offline"
	Note  string `json:"note,omitempty"` // optional user label
}

var DayIDs = []string{
	"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday",
}

var DayShort = map[string]string{
	"monday": "Mon", "tuesday": "Tue", "wednesday": "Wed",
	"thursday": "Thu", "friday": "Fri", "saturday": "Sat", "sunday": "Sun",
}

var weekdays = map[string]struct{}{
	"monday": {}, "tuesday": {}, "wednesday": {}, "thursday": {}, "friday": {},
}

type Window struct {
	ActiveDays []string `json:"active_days,omitempty"`
	StartTime  string   `json:"start_time,omitempty"`
	EndTime    string   `json:"end_time,omitempty"`
	Timezone   string   `json:"timezone,omitempty"`
	ManualOnly bool     `json:"manual_only,omitempty"`
}

func ParseClock(text string) (hour, minute int, ok bool) {
	raw := strings.TrimSpace(strings.ToLower(text))
	if raw == "" {
		return 0, 0, false
	}

	pm := strings.HasSuffix(raw, "pm") || strings.HasSuffix(raw, "p")
	am := strings.HasSuffix(raw, "am") || strings.HasSuffix(raw, "a")
	switch {
	case strings.HasSuffix(raw, "pm"), strings.HasSuffix(raw, "am"):
		raw = strings.TrimSpace(raw[:len(raw)-2])
	case strings.HasSuffix(raw, "p"), strings.HasSuffix(raw, "a"):
		raw = strings.TrimSpace(raw[:len(raw)-1])
	}

	var h, m int
	var err error
	if strings.Contains(raw, ":") {
		bits := strings.Split(raw, ":")
		if len(bits) != 2 {
			return 0, 0, false
		}
		h, err = strconv.Atoi(bits[0])
		if err != nil {
			return 0, 0, false
		}
		m, err = strconv.Atoi(bits[1])
		if err != nil {
			return 0, 0, false
		}
	} else {
		h, err = strconv.Atoi(raw)
		if err != nil {
			return 0, 0, false
		}
	}

	// validate before the am/pm shift: afterwards a negative hour would have
	// been folded into a legal-looking one ("-1:30pm" reading as 11:30)
	if m < 0 || m > 59 {
		return 0, 0, false
	}
	if am || pm {
		if h < 1 || h > 12 {
			return 0, 0, false
		}
		if pm && h < 12 {
			h += 12
		} else if am && h == 12 {
			h = 0
		}
	}
	if h < 0 || h > 23 {
		return 0, 0, false
	}
	return h, m, true
}

func Clock12h(hour, minute int) string {
	suffix := "AM"
	if hour >= 12 {
		suffix = "PM"
	}
	h12 := hour % 12
	if h12 == 0 {
		h12 = 12
	}
	return fmt.Sprintf("%d:%02d %s", h12, minute, suffix)
}

func Clock24h(hour, minute int) string {
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

func NudgeClock(text string, deltaMinutes int) string {
	h, m, ok := ParseClock(text)
	if !ok {
		h, m = 9, 0
	}
	total := (h*60 + m + deltaMinutes) % (24 * 60)
	if total < 0 {
		total += 24 * 60
	}
	return Clock12h(total/60, total%60)
}

var locCache sync.Map // map[string]*time.Location

// TryLoadLocation loads and caches an IANA timezone location.
func TryLoadLocation(tzName string) (*time.Location, error) {
	if tzName == "" || tzName == "UTC" {
		return time.UTC, nil
	}
	if v, ok := locCache.Load(tzName); ok {
		return v.(*time.Location), nil
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return nil, err
	}
	locCache.Store(tzName, loc)
	return loc, nil
}

// LoadLocation returns the cached *time.Location for tzName, falling back to UTC.
func LoadLocation(tzName string) *time.Location {
	loc, err := TryLoadLocation(tzName)
	if err != nil {
		return time.UTC
	}
	return loc
}

func DetectTimezone() string {
	if loc := time.Local; loc != nil && loc != time.UTC && loc.String() != "Local" {
		return loc.String()
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(link, "zoneinfo/"); i >= 0 {
			tz := link[i+len("zoneinfo/"):]
			if _, err := TryLoadLocation(tz); err == nil {
				return tz
			}
		}
	}
	return "UTC"
}

func InWindow(w *Window, now time.Time, tzName string) bool {
	if w != nil && w.ManualOnly {
		return false
	}
	if w == nil || (len(w.ActiveDays) == 0 && w.StartTime == "" && w.EndTime == "") {
		return true
	}
	if tzName == "" {
		tzName = w.Timezone
	}
	return inWindowLocal(w, now.In(LoadLocation(tzName)))
}

func inWindowLocal(w *Window, localNow time.Time) bool {
	if w != nil && w.ManualOnly {
		return false
	}
	if w == nil || (len(w.ActiveDays) == 0 && w.StartTime == "" && w.EndTime == "") {
		return true
	}

	start := w.StartTime
	end := w.EndTime
	if start == "" {
		start = "00:00"
	}
	if end == "" {
		end = "23:59"
	}
	sh, sm, ok1 := ParseClock(start)
	eh, em, ok2 := ParseClock(end)
	if !ok1 || !ok2 {
		return dayAllowed(w.ActiveDays, localNow.Weekday())
	}
	cur := localNow.Hour()*60 + localNow.Minute()
	startM := sh*60 + sm
	endM := eh*60 + em
	if endM < startM {
		if cur >= startM {
			return dayAllowed(w.ActiveDays, localNow.Weekday())
		}
		if cur < endM {
			return dayAllowed(w.ActiveDays, localNow.AddDate(0, 0, -1).Weekday())
		}
		return false
	}
	if !dayAllowed(w.ActiveDays, localNow.Weekday()) {
		return false
	}
	return cur >= startM && cur < endM
}

func dayAllowed(days []string, wd time.Weekday) bool {
	if len(days) == 0 {
		return true
	}
	name := strings.ToLower(wd.String())
	for _, d := range days {
		if d == name {
			return true
		}
	}
	return false
}

func Format(w *Window) string {
	if w != nil && w.ManualOnly {
		return "Manual only (no schedule)"
	}
	if w == nil || (len(w.ActiveDays) == 0 && w.StartTime == "" && w.EndTime == "") {
		return "Always on"
	}
	start := w.StartTime
	end := w.EndTime
	if start == "" {
		start = "09:00"
	}
	if end == "" {
		end = "17:00"
	}
	days := w.ActiveDays
	if len(days) == 0 {
		return "Always on"
	}
	set := map[string]struct{}{}
	for _, d := range days {
		set[d] = struct{}{}
	}
	label := ""
	switch {
	case len(set) == 7:
		label = "every day"
	case sameDaySet(set, weekdays):
		label = "Mon-Fri"
	case len(set) == 2 && has(set, "saturday") && has(set, "sunday"):
		label = "Sat-Sun"
	default:
		var parts []string
		for _, id := range DayIDs {
			if _, ok := set[id]; ok {
				parts = append(parts, DayShort[id])
			}
		}
		label = strings.Join(parts, ", ")
	}
	return fmt.Sprintf("%s to %s, %s", start, end, label)
}

func sameDaySet(a, b map[string]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func has(set map[string]struct{}, k string) bool {
	_, ok := set[k]
	return ok
}

// ParseCalendarMinutes parses a 24-hour HH:MM string for calendar blocks.
// When allowEndOfDay is true, "24:00" is accepted and returns 1440.
func ParseCalendarMinutes(text string, allowEndOfDay bool) (int, bool) {
	raw := strings.TrimSpace(text)
	bits := strings.Split(raw, ":")
	if len(bits) != 2 || len(bits[0]) == 0 || len(bits[1]) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(bits[0])
	m, err2 := strconv.Atoi(bits[1])
	if err1 != nil || err2 != nil || m < 0 || m > 59 {
		return 0, false
	}
	if h == 24 && m == 0 && allowEndOfDay {
		return 24 * 60, true
	}
	if h < 0 || h > 23 {
		return 0, false
	}
	return h*60 + m, true
}

func formatCalendarMinutes(total int) string {
	if total == 24*60 {
		return "24:00"
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

// FormatCalendarClock formats a calendar HH:MM timestamp (including "24:00") for display.
func FormatCalendarClock(hhmm string) string {
	mins, ok := ParseCalendarMinutes(hhmm, true)
	if !ok {
		return hhmm
	}
	if mins == 24*60 {
		return "12:00 AM"
	}
	return Clock12h(mins/60, mins%60)
}

// NormalizeCalendarBlocks validates, canonicalizes, and sorts calendar blocks.
func NormalizeCalendarBlocks(blocks []CalendarBlock) ([]CalendarBlock, error) {
	if len(blocks) > MaxCalendarBlocks {
		return nil, fmt.Errorf("too many calendar blocks (max %d)", MaxCalendarBlocks)
	}
	out := make([]CalendarBlock, 0, len(blocks))
	seenIDs := make(map[string]bool, len(blocks))
	for i, b := range blocks {
		dateStr := strings.TrimSpace(b.Date)
		parsedDate, err := time.Parse("2006-01-02", dateStr)
		if err != nil || parsedDate.Format("2006-01-02") != dateStr {
			return nil, fmt.Errorf("block %d: invalid date %q (expected YYYY-MM-DD)", i+1, b.Date)
		}
		typ := strings.ToLower(strings.TrimSpace(b.Type))
		if typ != BlockOnline && typ != BlockOffline {
			return nil, fmt.Errorf("block %d: invalid type %q (expected online or offline)", i+1, b.Type)
		}
		startMin, ok1 := ParseCalendarMinutes(b.Start, false)
		endMin, ok2 := ParseCalendarMinutes(b.End, true)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("block %d: invalid time range %q - %q", i+1, b.Start, b.End)
		}
		if startMin >= endMin {
			return nil, fmt.Errorf("block %d: start time %q must be before end time %q", i+1, b.Start, b.End)
		}

		note := strings.TrimSpace(b.Note)
		if runes := []rune(note); len(runes) > 120 {
			note = strings.TrimSpace(string(runes[:120]))
		}

		id := strings.TrimSpace(b.ID)
		if len(id) > 64 {
			id = id[:64]
		}
		if id == "" || seenIDs[id] {
			id = fmt.Sprintf("blk-%s-%04d-%04d-%d", dateStr, startMin, endMin, i)
			for seenIDs[id] {
				id += "x"
			}
		}
		seenIDs[id] = true

		out = append(out, CalendarBlock{
			ID:    id,
			Date:  dateStr,
			Start: formatCalendarMinutes(startMin),
			End:   formatCalendarMinutes(endMin),
			Type:  typ,
			Note:  note,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		if out[i].End != out[j].End {
			return out[i].End < out[j].End
		}
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// State summarizes a workspace's schedule and calendar evaluation at a single instant.
type State struct {
	ActiveBlock   *CalendarBlock
	InWindow      bool
	ManualOnly    bool
	UpcomingCount int
}

// Inspect evaluates active calendar blocks, upcoming block count, and the
// recurring Window in a single pass with one timezone lookup.
func Inspect(w *Window, blocks []CalendarBlock, now time.Time, tzName string) State {
	if tzName == "" && w != nil && w.Timezone != "" {
		tzName = w.Timezone
	}
	localNow := now.In(LoadLocation(tzName))
	today := localNow.Format("2006-01-02")
	curMin := localNow.Hour()*60 + localNow.Minute()

	var offlineMatch, onlineMatch *CalendarBlock
	upcoming := 0
	for i := range blocks {
		b := blocks[i]
		if b.Date > today {
			upcoming++
			continue
		}
		if b.Date != today {
			continue
		}
		startMin, ok1 := ParseCalendarMinutes(b.Start, false)
		endMin, ok2 := ParseCalendarMinutes(b.End, true)
		if !ok1 || !ok2 || startMin >= endMin {
			continue
		}
		if endMin > curMin {
			upcoming++
		}
		if curMin >= startMin && curMin < endMin {
			if b.Type == BlockOffline && offlineMatch == nil {
				cp := b
				offlineMatch = &cp
			} else if b.Type == BlockOnline && onlineMatch == nil {
				cp := b
				onlineMatch = &cp
			}
		}
	}

	active := offlineMatch
	if active == nil {
		active = onlineMatch
	}
	manualOnly := w != nil && w.ManualOnly
	inWin := inWindowLocal(w, localNow)
	return State{
		ActiveBlock:   active,
		InWindow:      inWin,
		ManualOnly:    manualOnly,
		UpcomingCount: upcoming,
	}
}

// EvaluateCalendar returns the active calendar block covering now (in tzName),
// if any. Offline blocks take precedence over online blocks when overlapping.
func EvaluateCalendar(blocks []CalendarBlock, now time.Time, tzName string) (*CalendarBlock, bool) {
	if len(blocks) == 0 {
		return nil, false
	}
	localNow := now.In(LoadLocation(tzName))
	today := localNow.Format("2006-01-02")
	curMin := localNow.Hour()*60 + localNow.Minute()

	var onlineMatch *CalendarBlock
	for i := range blocks {
		b := blocks[i]
		if b.Date != today {
			continue
		}
		startMin, ok1 := ParseCalendarMinutes(b.Start, false)
		endMin, ok2 := ParseCalendarMinutes(b.End, true)
		if !ok1 || !ok2 || startMin >= endMin {
			continue
		}
		if curMin >= startMin && curMin < endMin {
			if b.Type == BlockOffline {
				cp := b
				return &cp, true
			}
			if b.Type == BlockOnline && onlineMatch == nil {
				cp := b
				onlineMatch = &cp
			}
		}
	}
	if onlineMatch != nil {
		return onlineMatch, true
	}
	return nil, false
}

// InWindowWithCalendar evaluates calendar blocks first (specific date overrides)
// and falls back to the recurring Window when no calendar block covers now.
func InWindowWithCalendar(w *Window, blocks []CalendarBlock, now time.Time, tzName string) bool {
	if tzName == "" && w != nil && w.Timezone != "" {
		tzName = w.Timezone
	}
	if blk, ok := EvaluateCalendar(blocks, now, tzName); ok {
		return blk.Type == BlockOnline
	}
	return InWindow(w, now, tzName)
}

// CountUpcomingBlocks returns the number of calendar blocks active right now or
// scheduled for later today / future dates in tzName.
func CountUpcomingBlocks(blocks []CalendarBlock, now time.Time, tzName string) int {
	if len(blocks) == 0 {
		return 0
	}
	localNow := now.In(LoadLocation(tzName))
	today := localNow.Format("2006-01-02")
	curMin := localNow.Hour()*60 + localNow.Minute()

	count := 0
	for _, b := range blocks {
		if b.Date > today {
			count++
			continue
		}
		if b.Date == today {
			if endMin, ok := ParseCalendarMinutes(b.End, true); ok && endMin > curMin {
				count++
			}
		}
	}
	return count
}

