package schedule

import (
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	cases := []struct {
		in     string
		h, m   int
		wantOK bool
	}{
		{"9am", 9, 0, true},
		{"9:30", 9, 30, true},
		{"14:00", 14, 0, true},
		{"2pm", 14, 0, true},
		{"12am", 0, 0, true},
		{"12pm", 12, 0, true},
		{"9", 9, 0, true},
		{"25:00", 0, 0, false},
		{"nope", 0, 0, false},
	}
	for _, tc := range cases {
		h, m, ok := ParseClock(tc.in)
		if ok != tc.wantOK || (ok && (h != tc.h || m != tc.m)) {
			t.Fatalf("%q -> %d:%d ok=%v, want %d:%d ok=%v", tc.in, h, m, ok, tc.h, tc.m, tc.wantOK)
		}
	}
}

func TestInWindowWeekdays(t *testing.T) {
	loc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatal(err)
	}
	w := &Window{
		ActiveDays: []string{"monday", "tuesday", "wednesday", "thursday", "friday"},
		StartTime:  "09:00",
		EndTime:    "17:00",
		Timezone:   "UTC",
	}
	// Monday 10:00 UTC (2026-08-31 is a Monday)
	mon := time.Date(2026, 8, 31, 10, 0, 0, 0, loc)
	if !InWindow(w, mon, "UTC") {
		t.Fatal("expected Monday 10:00 inside window")
	}
	sat := time.Date(2026, 8, 29, 10, 0, 0, 0, loc)
	if InWindow(w, sat, "UTC") {
		t.Fatal("expected Saturday outside window")
	}
	early := time.Date(2026, 8, 31, 8, 0, 0, 0, loc)
	if InWindow(w, early, "UTC") {
		t.Fatal("expected 08:00 outside window")
	}
}

func TestInWindowOvernight(t *testing.T) {
	loc := time.UTC
	w := &Window{
		ActiveDays: []string{"monday"},
		StartTime:  "22:00",
		EndTime:    "06:00",
		Timezone:   "UTC",
	}
	late := time.Date(2026, 8, 31, 23, 0, 0, 0, loc)
	if !InWindow(w, late, "UTC") {
		t.Fatal("expected Monday 23:00 inside overnight window")
	}
	morning := time.Date(2026, 9, 1, 2, 0, 0, 0, loc)
	if !InWindow(w, morning, "UTC") {
		t.Fatal("expected Tuesday 02:00 inside Monday overnight window")
	}
	sunNight := time.Date(2026, 8, 31, 2, 0, 0, 0, loc)
	if InWindow(w, sunNight, "UTC") {
		t.Fatal("expected Monday 02:00 outside (that is Sunday night)")
	}
	mid := time.Date(2026, 8, 31, 12, 0, 0, 0, loc)
	if InWindow(w, mid, "UTC") {
		t.Fatal("expected noon outside overnight window")
	}
}

func TestFormat(t *testing.T) {
	if Format(nil) != "Always on" {
		t.Fatal(Format(nil))
	}
	got := Format(&Window{
		ActiveDays: []string{"monday", "tuesday", "wednesday", "thursday", "friday"},
		StartTime:  "09:00",
		EndTime:    "17:00",
	})
	if got != "09:00 to 17:00, Mon-Fri" {
		t.Fatalf("got %q", got)
	}
}

func TestNudgeClock(t *testing.T) {
	if got := NudgeClock("9:00 AM", 30); got != "9:30 AM" {
		t.Fatalf("got %q", got)
	}
	if got := NudgeClock("11:45 PM", 30); got != "12:15 AM" {
		t.Fatalf("got %q", got)
	}
}

// A negative hour used to be folded into a legal one by the pm shift, so a
// corrupt schedule string was accepted as a real time instead of rejected
func TestParseClockRejectsNegativeAndOutOfRange(t *testing.T) {
	for _, in := range []string{
		"-1:30pm", "-12:00pm", "-13:00pm", "-1", "-1:00",
		"13am", "18am", "0pm", "13pm", "24:00", "25", "9:60", "9:-5",
		"", "   ", "abc", "9:00:00", "::", "9:",
	} {
		if h, m, ok := ParseClock(in); ok {
			t.Errorf("ParseClock(%q) accepted as %02d:%02d, want rejected", in, h, m)
		}
	}
}

func TestParseClockAccepts(t *testing.T) {
	for _, tc := range []struct {
		in    string
		wantH int
		wantM int
	}{
		{"9", 9, 0},
		{"09:30", 9, 30},
		{"9:00 AM", 9, 0},
		{"12am", 0, 0},
		{"12:30am", 0, 30},
		{"12pm", 12, 0},
		{"12:30pm", 12, 30},
		{"5pm", 17, 0},
		{"5:45 p", 17, 45},
		{"0:00", 0, 0},
		{"23:59", 23, 59},
		{"  7:05  ", 7, 5},
	} {
		h, m, ok := ParseClock(tc.in)
		if !ok || h != tc.wantH || m != tc.wantM {
			t.Errorf("ParseClock(%q) = %02d:%02d ok=%v, want %02d:%02d", tc.in, h, m, ok, tc.wantH, tc.wantM)
		}
	}
}

func TestDetectTimezoneReturnsLoadableZone(t *testing.T) {
	tz := DetectTimezone()
	if tz == "" {
		t.Fatal("timezone must never be empty")
	}
	if _, err := time.LoadLocation(tz); err != nil {
		t.Fatalf("DetectTimezone returned %q which does not load: %v", tz, err)
	}
}

func TestManualOnlyNeverInWindow(t *testing.T) {
	w := &Window{ManualOnly: true}
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	if InWindow(w, now, "UTC") {
		t.Fatal("ManualOnly window must never be active on its own")
	}
	if got := Format(w); got != "Manual only (no schedule)" {
		t.Fatalf("Format(ManualOnly) = %q", got)
	}
}

func TestNormalizeCalendarBlocks(t *testing.T) {
	got, err := NormalizeCalendarBlocks([]CalendarBlock{
		{Date: "2026-12-24", Start: "13:00", End: "17:00", Type: "online", Note: "  Afternoon  "},
		{Date: "2026-12-24", Start: "9:00", End: "12:00", Type: "ONLINE"},
		{Date: "2026-12-23", Start: "00:00", End: "24:00", Type: "offline", Note: "PTO"},
	})
	if err != nil {
		t.Fatalf("NormalizeCalendarBlocks: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[0].Date != "2026-12-23" || got[0].End != "24:00" || got[0].Type != BlockOffline {
		t.Fatalf("unexpected first sorted block: %+v", got[0])
	}
	if got[1].Start != "09:00" || got[1].Type != BlockOnline {
		t.Fatalf("unexpected second sorted block: %+v", got[1])
	}
	if got[2].Note != "Afternoon" || got[2].ID == "" {
		t.Fatalf("unexpected third sorted block: %+v", got[2])
	}

	// Invalid cases
	invalid := [][]CalendarBlock{
		{{Date: "2026-13-01", Start: "09:00", End: "10:00", Type: "online"}},
		{{Date: "2026-12-23", Start: "10:00", End: "09:00", Type: "online"}},
		{{Date: "2026-12-23", Start: "10:00", End: "10:00", Type: "online"}},
		{{Date: "2026-12-23", Start: "24:00", End: "24:00", Type: "online"}},
		{{Date: "2026-12-23", Start: "09:00", End: "10:00", Type: "maybe"}},
	}
	for i, tc := range invalid {
		if _, err := NormalizeCalendarBlocks(tc); err == nil {
			t.Errorf("case %d (%+v): expected error, got nil", i, tc)
		}
	}
}

func TestInWindowWithCalendarPrecedenceAndTimezone(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	recurring := &Window{
		ActiveDays: []string{"monday", "tuesday", "wednesday", "thursday", "friday"},
		StartTime:  "09:00",
		EndTime:    "17:00",
	}
	blocks := []CalendarBlock{
		// Offline lunch inside Mon-Fri 9-5 recurring window (Wednesday 2026-12-23)
		{ID: "b1", Date: "2026-12-23", Start: "12:00", End: "13:00", Type: BlockOffline, Note: "Lunch"},
		// Online overtime outside recurring window
		{ID: "b2", Date: "2026-12-23", Start: "18:00", End: "20:00", Type: BlockOnline, Note: "Deploy"},
		// All-day end-of-day boundary test on Saturday 2026-12-26
		{ID: "b3", Date: "2026-12-26", Start: "22:00", End: "24:00", Type: BlockOnline},
		// Overlapping online + offline: offline must win
		{ID: "b4", Date: "2026-12-24", Start: "09:00", End: "17:00", Type: BlockOnline},
		{ID: "b5", Date: "2026-12-24", Start: "14:00", End: "15:00", Type: BlockOffline, Note: "Dentist"},
	}

	// 10:00 AM ET -> falls back to recurring window (online)
	if !InWindowWithCalendar(recurring, blocks, time.Date(2026, 12, 23, 10, 0, 0, 0, ny), "America/New_York") {
		t.Fatal("expected 10:00 ET to be online via recurring window")
	}
	// 12:30 PM ET -> offline block overrides recurring window
	if InWindowWithCalendar(recurring, blocks, time.Date(2026, 12, 23, 12, 30, 0, 0, ny), "America/New_York") {
		t.Fatal("expected 12:30 ET to be offline due to calendar offline block")
	}
	// 18:30 ET -> online block overrides outside-hours recurring window (pass UTC equivalent 23:30 UTC!)
	utc1830ET := time.Date(2026, 12, 23, 23, 30, 0, 0, time.UTC)
	if !InWindowWithCalendar(recurring, blocks, utc1830ET, "America/New_York") {
		t.Fatal("expected 23:30 UTC (18:30 ET) to be online via calendar online block")
	}
	// Saturday 23:59 ET -> inside 22:00-24:00 online block even with ManualOnly base window
	satLate := time.Date(2026, 12, 26, 23, 59, 0, 0, ny)
	if !InWindowWithCalendar(&Window{ManualOnly: true}, blocks, satLate, "America/New_York") {
		t.Fatal("expected Saturday 23:59 ET to be online in 22:00-24:00 block")
	}
	// Overlap on Dec 24 at 14:30 -> offline must win over online
	overlap := time.Date(2026, 12, 24, 14, 30, 0, 0, ny)
	blk, ok := EvaluateCalendar(blocks, overlap, "America/New_York")
	if !ok || blk.Type != BlockOffline || blk.Note != "Dentist" {
		t.Fatalf("expected offline Dentist block to win overlap, got %+v ok=%v", blk, ok)
	}
	if InWindowWithCalendar(recurring, blocks, overlap, "America/New_York") {
		t.Fatal("expected overlap to resolve offline")
	}
	// Upcoming count at 2026-12-23 13:00 ET: b1 ended at 13:00 (not upcoming), b2/b3/b4/b5 upcoming = 4
	if got := CountUpcomingBlocks(blocks, time.Date(2026, 12, 23, 13, 0, 0, 0, ny), "America/New_York"); got != 4 {
		t.Fatalf("CountUpcomingBlocks = %d, want 4", got)
	}
	if got := FormatCalendarClock("24:00"); got != "12:00 AM" {
		t.Fatalf("FormatCalendarClock(24:00) = %q", got)
	}
}

func TestInspectAndLoadLocationCache(t *testing.T) {
	loc1 := LoadLocation("America/New_York")
	loc2 := LoadLocation("America/New_York")
	if loc1 != loc2 || loc1.String() != "America/New_York" {
		t.Fatalf("expected cached location pointer, got %p vs %p (%q)", loc1, loc2, loc1)
	}
	if LoadLocation("Invalid/Zone") != time.UTC {
		t.Fatal("invalid zone must fall back to UTC")
	}

	recurring := &Window{ActiveDays: []string{"wednesday"}, StartTime: "09:00", EndTime: "17:00"}
	blocks := []CalendarBlock{
		{ID: "past", Date: "2026-12-23", Start: "08:00", End: "09:00", Type: BlockOnline},
		{ID: "now", Date: "2026-12-23", Start: "12:00", End: "13:00", Type: BlockOffline, Note: "Lunch"},
		{ID: "future", Date: "2026-12-24", Start: "09:00", End: "17:00", Type: BlockOnline},
	}
	st := Inspect(recurring, blocks, time.Date(2026, 12, 23, 12, 15, 0, 0, loc1), "America/New_York")
	if st.ActiveBlock == nil || st.ActiveBlock.ID != "now" || !st.InWindow || st.ManualOnly || st.UpcomingCount != 2 {
		t.Fatalf("unexpected Inspect result: %+v", st)
	}
}
