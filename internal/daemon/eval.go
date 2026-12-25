package daemon

import (
	"time"

	"github.com/wickford/slackarr/internal/schedule"
	"github.com/wickford/slackarr/internal/slackx"
	"github.com/wickford/slackarr/internal/store"
)

// WorkspaceView holds the unified badge, semantic tone, human-readable status,
// and single-pass schedule inspection shared by the Web UI and TUI.
type WorkspaceView struct {
	Badge      string
	Tone       string // "success", "info", "warning", "error", "offline", "muted"
	StatusText string
	Schedule   schedule.State
}

// EvaluateWorkspace computes a workspace's live badge, tone, and status text
// in a single pass over its recurring schedule and calendar blocks.
func EvaluateWorkspace(ws store.Workspace, dws WorkspaceStatus, p slackx.Presence, now time.Time, tz string, daemonRunning bool) WorkspaceView {
	sched := schedule.Inspect(ws.Schedule, ws.Calendar, now, tz)
	tokenDead := ws.TokenInvalid || p.Presence == "invalid" || (!dws.TokenValid && dws.TeamID != "")
	if tokenDead {
		return WorkspaceView{
			Badge:      "Expired",
			Tone:       "error",
			StatusText: "Session expired — paste fresh tokens to resume",
			Schedule:   sched,
		}
	}

	var badge, tone string
	keepActive := ws.KeepOnlineActive(now)
	switch {
	case keepActive:
		badge, tone = "Stay online", "info"
	case ws.Paused:
		badge, tone = "Paused", "warning"
	case sched.ActiveBlock != nil && sched.ActiveBlock.Type == schedule.BlockOffline:
		badge, tone = "Calendar offline", "offline"
	case sched.ActiveBlock != nil:
		badge, tone = "Calendar online", "success"
	case sched.ManualOnly:
		badge, tone = "Manual", "muted"
	case !sched.InWindow:
		badge, tone = "Outside hours", "muted"
	default:
		badge, tone = "Active", "success"
	}

	if !daemonRunning {
		return WorkspaceView{
			Badge:      badge,
			Tone:       tone,
			StatusText: "Daemon is not running",
			Schedule:   sched,
		}
	}

	var statusText string
	switch {
	case keepActive:
		switch {
		case p.Presence == "away" && p.ManualAway:
			statusText = "You set yourself Away in Slack"
		case p.Presence == "away":
			statusText = "Showing away, reconnecting"
		default:
			if until, err := time.Parse(time.RFC3339, ws.KeepOnlineUntil); err == nil {
				statusText = "Staying online until " + until.In(schedule.LoadLocation(tz)).Format("3:04 PM")
			} else {
				statusText = "Staying online"
			}
		}
	case ws.Paused:
		statusText = "Paused manually"
	case sched.ActiveBlock != nil && sched.ActiveBlock.Type == schedule.BlockOffline:
		statusText = "Calendar offline until " + schedule.FormatCalendarClock(sched.ActiveBlock.End)
		if sched.ActiveBlock.Note != "" {
			statusText += " (" + sched.ActiveBlock.Note + ")"
		}
	case sched.ActiveBlock == nil && sched.ManualOnly:
		if sched.UpcomingCount > 0 {
			statusText = "Off until next scheduled calendar block"
		} else {
			statusText = "Off (manual only — use Calendar or Stay Online)"
		}
	case sched.ActiveBlock == nil && !sched.InWindow:
		statusText = "Outside scheduled hours"
	case !dws.Connected:
		statusText = "Connecting to Slack..."
	case p.Presence == "away" && p.ManualAway:
		statusText = "You set yourself Away in Slack"
	case p.Presence == "away":
		statusText = "Showing away, reconnecting"
	case sched.ActiveBlock != nil && sched.ActiveBlock.Type == schedule.BlockOnline:
		statusText = "Keeping you green · calendar until " + schedule.FormatCalendarClock(sched.ActiveBlock.End)
		if sched.ActiveBlock.Note != "" {
			statusText += " (" + sched.ActiveBlock.Note + ")"
		}
	case p.Presence == "active":
		statusText = "Keeping you green"
	default:
		statusText = "Connected"
	}

	return WorkspaceView{
		Badge:      badge,
		Tone:       tone,
		StatusText: statusText,
		Schedule:   sched,
	}
}
