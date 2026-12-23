# slackarr

Keep your Slack status green from a NAS, VPS, or laptop — with a built-in password-protected Web UI and CLI/TUI.

Auth tokens stay local and private. Nothing is sent to a third-party service.

## Docker / NAS (Web UI)

See [DOCKER.md](DOCKER.md) for the full Docker Compose setup. Set `SLACKARR_WEB_PASSWORD` and `TZ` in `compose.yaml`, deploy, and open:

```
http://<your-nas-ip>:8787
```

Includes a workspace dashboard, recurring schedules, one-click **Stay Online** overrides, and a Google Calendar-style **Calendar** tab to navigate weeks and click-and-drag **Keep Online** and **Keep Offline** blocks directly into the live daemon.

## Local Build & Usage

```bash
make build
./slackarr
```

On first run, pick how to add your session:

1. Slack desktop app (reads Keychain; skip this on MDM-locked Macs)
2. Paste from Chrome (default)

The daemon starts **always on**. Close the terminal; it keeps running.

```
slackarr status
slackarr stop
slackarr tui            # terminal dashboard (schedules, pause, add)
slackarr web            # password-protected Web UI (requires SLACKARR_WEB_PASSWORD)
slackarr reauth         # refresh tokens Slack has expired
slackarr autostart off  # stop launching at login
slackarr snippet        # Chrome console helper for xoxc
```

## Launch at login

Set up automatically on first run, so a reboot does not quietly leave you
offline. It is a per-user login item, no sudo and nothing outside your home
directory: a LaunchAgent on macOS, a systemd user unit on Linux.

```
slackarr autostart status
slackarr autostart off
slackarr autostart on
```

Starting at login is not the same as staying started: `slackarr stop`
stays stopped until you start it again. `slackarr uninstall` removes
the login item along with the daemon.

Your choice is remembered: once you run `autostart off`, a plain
`slackarr` will not turn login start back on for you.

## When tokens expire

Slack hands out two credentials, and they do not expire together:

- the `d` cookie (`xoxd-`) is the real session, and lasts months
- the `xoxc` token is minted from it and rotates every few days

slackarr refreshes the short-lived half on its own, so a rotation costs you
nothing. Workspaces from the **Slack desktop app** re-read the app. Workspaces
**pasted from Chrome** mint a new `xoxc` from the saved `d` cookie.

You only get involved when the `d` cookie itself expires, which normally means
you signed out, changed your password, or an admin ended the session. Then
you get a desktop notification, `slackarr status` exits non-zero, and the Web UI
prompts you to paste fresh tokens (or run `slackarr reauth` in a terminal).

## Chrome tokens

No extension.

1. Open [app.slack.com](https://app.slack.com) and sign in
2. DevTools → Console, paste `slackarr snippet` (or click **Copy Console Snippet** in the Web UI), Enter (copies `xoxc`)
3. DevTools → Application → Cookies → `https://app.slack.com` → cookie `d` (starts with `xoxd-`)

The `d` cookie is HttpOnly, so JavaScript cannot read it.

Both are saved encrypted under `~/.slackarr`, along with your workspace
domain, which is what lets slackarr mint a replacement `xoxc` later without
asking you again.

## License

[MIT](LICENSE)
