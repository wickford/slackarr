package store

import (
	"testing"
	"time"

	"github.com/wickford/slackarr/internal/schedule"
)

func TestEligibleRejectsInvalidTokens(t *testing.T) {
	now := time.Now()
	ws := Workspace{}
	if !ws.Eligible(now, "UTC") {
		t.Fatal("a plain workspace with no schedule should be eligible")
	}
	ws.TokenInvalid = true
	if ws.Eligible(now, "UTC") {
		t.Fatal("expired tokens must not be scheduled")
	}
}

func TestKeepOnlineDoesNotOverrideInvalidTokens(t *testing.T) {
	now := time.Now()
	ws := Workspace{
		TokenInvalid:    true,
		KeepOnlineUntil: now.Add(time.Hour).UTC().Format(time.RFC3339),
	}
	if ws.Eligible(now, "UTC") {
		t.Fatal("stay-online must not resurrect a workspace with dead tokens")
	}
}

func TestEligibleStillHonoursSchedule(t *testing.T) {
	loc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 31, 3, 0, 0, 0, loc) // Monday 03:00
	ws := Workspace{Schedule: &schedule.Window{
		ActiveDays: []string{"monday"},
		StartTime:  "09:00",
		EndTime:    "17:00",
	}}
	if ws.Eligible(now, "UTC") {
		t.Fatal("03:00 is outside a 09:00-17:00 window")
	}
}

func TestEligibleHonoursCalendarBlocks(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 23, 12, 30, 0, 0, loc) // Wednesday 12:30 UTC

	// Offline calendar block overrides recurring window
	ws := Workspace{
		Schedule: &schedule.Window{
			ActiveDays: []string{"wednesday"},
			StartTime:  "09:00",
			EndTime:    "17:00",
		},
		Calendar: []schedule.CalendarBlock{
			{ID: "off1", Date: "2026-12-23", Start: "12:00", End: "13:00", Type: schedule.BlockOffline, Note: "Lunch"},
		},
	}
	if ws.Eligible(now, "UTC") {
		t.Fatal("offline calendar block must override recurring window")
	}
	// Immediate Stay Online overrides offline calendar block
	ws.KeepOnlineUntil = now.Add(time.Hour).Format(time.RFC3339)
	if !ws.Eligible(now, "UTC") {
		t.Fatal("Stay Online override must take precedence over offline calendar block")
	}

	// Online calendar block overrides ManualOnly
	wsManual := Workspace{
		Schedule: &schedule.Window{ManualOnly: true},
		Calendar: []schedule.CalendarBlock{
			{ID: "on1", Date: "2026-12-23", Start: "12:00", End: "13:00", Type: schedule.BlockOnline},
		},
	}
	if !wsManual.Eligible(now, "UTC") {
		t.Fatal("online calendar block must make ManualOnly workspace eligible")
	}
	// Paused overrides online calendar block
	wsManual.Paused = true
	if wsManual.Eligible(now, "UTC") {
		t.Fatal("paused workspace must not be eligible even during online calendar block")
	}
}

func TestSaveWorkspacePreservesCalendar(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	orig := Workspace{
		Name:   "Acme",
		TeamID: "T1",
		UserID: "U1",
		Xoxc:   "xoxc-old",
		Xoxd:   "xoxd-old",
		Calendar: []schedule.CalendarBlock{
			{ID: "b1", Date: "2026-12-23", Start: "09:00", End: "17:00", Type: schedule.BlockOnline},
		},
	}
	if err := st.SaveWorkspace(orig); err != nil {
		t.Fatalf("SaveWorkspace orig: %v", err)
	}
	// Simulate reauth saving fresh tokens without Calendar populated
	if err := st.SaveWorkspace(Workspace{
		Name:   "Acme",
		TeamID: "T1",
		UserID: "U1",
		Xoxc:   "xoxc-new",
		Xoxd:   "xoxd-new",
	}); err != nil {
		t.Fatalf("SaveWorkspace reauth: %v", err)
	}
	got, ok := st.Workspace("T1")
	if !ok {
		t.Fatal("workspace T1 not found")
	}
	if len(got.Calendar) != 1 || got.Calendar[0].ID != "b1" {
		t.Fatalf("expected calendar to survive reauth, got %+v", got.Calendar)
	}
}
