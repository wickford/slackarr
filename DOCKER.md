# Docker on an x86-64 NAS

This image builds **slackarr** from the source in this repository. It does not
contain a Slack account, credentials or personal NAS configuration. The Docker
workflow tests the app and container before publishing an image to GitHub
Container Registry.

## First deployment

1. Wait for the **Docker image** workflow to pass. Images use `latest` and a
   `sha-<full commit>` tag. The GitHub package may initially be private. Make
   the package public for anonymous NAS pulls, or authenticate the NAS to GHCR
   with a read-only package credential kept on the NAS. Do not put it in this
   repository or paste it into a support chat.
2. In UGREEN Docker, create a Project and paste `compose.yaml` into its Compose
   editor. Choose a project name you can keep for future updates.
3. Set two environment variables in the NAS editor (or in a local `.env` file
   beside `compose.yaml`):
   - `TZ` (or `SLACKARR_TZ`) to your IANA timezone (e.g. `America/Los_Angeles`).
   - `SLACKARR_WEB_PASSWORD` to a strong password to protect the Web UI.
     Without this password set, the Web UI stays locked and refuses API access.
   - Optionally change `SLACKARR_WEB_PORT` if port `8787` is already in use
     on your NAS.
4. Deploy. Open a browser on any device on your home network and go to:

   ```
   http://<your-nas-ip>:8787
   ```

   Sign in with your `SLACKARR_WEB_PASSWORD`.
5. Click **+ Add Workspace**, copy the Chrome console snippet to grab your
   `xoxc` token and `d` cookie (`xoxd-...`), and save. Then configure your
   schedule, pause/resume, or set temporary "Stay Online" overrides directly
   from the browser. Enter session credentials only in your private Web UI (or
   container terminal), never into GitHub, workflow secrets, build arguments,
   this document, or chat.

The terminal dashboard (`slackarr tui`) is still available inside the
container if you ever prefer SSH:

```sh
sudo docker exec -it --user slackarr slackarr slackarr tui
```

Keep port `8787` restricted to your private LAN or VPN (such as Tailscale or
WireGuard) — do not port-forward it to the public internet. To disable the Web
UI completely, set `SLACKARR_WEB_ADDR` to an empty string and remove the
`ports:` section from `compose.yaml`. This setup does not provide or guarantee
undetectability by Slack or an employer.

## Updates

1. Wait for **Docker image** to pass for the new commit. If no run starts,
   use **Actions > Docker image > Run workflow** on `master`.
2. In the NAS project, pull the updated image and recreate the container while
   keeping the same project name and data volume. SSH equivalent, from the
   directory containing `compose.yaml`:

   ```sh
   sudo docker compose pull
   sudo docker compose up -d
   ```

The workflow builds source from the checked-out commit. Pulling source alone
does not update a running Docker container.

For rollback, replace `:latest` in the NAS Compose editor with the previously
working `:sha-<full commit>` tag, then pull and recreate. Back up the data volume
before upgrades; older code may not understand data changed by newer code.

## Existing installation

Keep the existing project name and the `slackarr_data` volume declaration
when replacing its Compose configuration. Never delete the volume during an
update. If the project name changes, Docker may create a new empty volume and
the app will look unconfigured even though the old volume still exists.

## Privacy and storage

- Runtime credentials and workspace information stay in the NAS Docker volume
  mounted at `/home/slackarr/.slackarr`. Treat the entire volume as sensitive:
  the encryption key is stored alongside the encrypted files.
- Image builds only receive the Go source and module files. The Docker build
  allowlist excludes local environment files, runtime data and Git history.
- The container runs as UID 10001, with a read-only root filesystem, no Linux
  capabilities, a small temporary directory, and the password-protected Web UI
  on port `8787` (write-only for Slack tokens — tokens are never returned to the
  browser).
- The Docker health check indicates daemon liveness, not successful Slack
  authentication or presence. Check the dashboard for workspace health.
- The app writes its own `daemon.log` inside the data volume. Docker's log
  limits do not rotate that file. Inspect its size periodically on the NAS;
  do not upload logs without reviewing them for account information.
- Public GitHub activity identifies the repository owner by username. Existing
  public profile information remains accessible from that username. Container
  labels contain only the repository URL, revision and license.

## Building locally instead

From a clone of this repository, run:

```sh
docker build --platform linux/amd64 -t slackarr-local:dev .
SLACKARR_IMAGE=slackarr-local:dev docker compose up -d
```

This requires Docker and builds on your machine. Windows with Docker Desktop
using Linux containers and x86-64 Linux hosts can use the same image. The image
published by this workflow targets `linux/amd64`.
