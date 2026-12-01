# Install AMP Lite on a VM or a Mac

`install.sh` installs AMP Lite with one command on Linux, macOS and Windows (through WSL2). `amp` runs as a service on the machine itself; the AI Gateway's controller and runtime run next to it in Docker. For the all-in-Docker setup, see [deployments/standalone](../standalone).

## Requirements

- Linux (amd64 or arm64) with systemd, macOS (Intel or Apple silicon), or Windows with WSL2.
- Docker with Compose v2, running: Docker Engine on Linux, Docker Desktop or Colima on macOS, Docker Desktop with WSL integration on Windows. AMP needs the AI Gateway to route agent traffic, and the gateway runs in Docker.
- `curl` or `wget`, and `tar`.
- Free ports: 9000 (console and API), 9243 (gateway control plane) and 19080 (agent traffic through the gateway).
- On Linux, root (`sudo`). On macOS, your own user: no `sudo`.

## Install

Linux and WSL2:

```bash
curl -fsSL https://github.com/wso2/agent-manager/releases/latest/download/install.sh | sudo sh
```

macOS:

```bash
curl -fsSL https://github.com/wso2/agent-manager/releases/latest/download/install.sh | sh
```

To install a given release, use that release's copy, `https://github.com/wso2/agent-manager/releases/download/amp/v<version>/install.sh`, or set `AMP_VERSION`.

The installer checks every requirement before it changes anything. It then downloads the release's `amp` archive and checks it against the release's `checksums.txt`, writes `amp.yaml`, generates the secrets and the gateway's configuration with `amp init`, starts `amp` as a service, and starts the gateway. When it finishes it prints the console's address and the command that shows the admin password.

Sign in to the console as `admin`. A new install has no projects; create one with **Add project**, then register agents as the [user guide](../../docs/user-guide.md#register-an-agent) describes.

### Installer settings

Set these in the environment, for example `curl … | sudo AMP_API_PORT=9100 sh`:

| Setting | Default | What it changes |
| --- | --- | --- |
| `AMP_VERSION` | the release the script came from, else the latest | The version to install |
| `AMP_API_PORT` | `9000` | The console and API port |
| `AMP_INTERNAL_PORT` | `9243` | The port the gateway connects to |
| `AMP_GATEWAY_PORT` | `19080` | The port agents send traffic to |
| `AMP_PUBLIC_URL` | `http://<this machine's IP>:<API port>` on Linux, `http://localhost:<API port>` on macOS and WSL2 | The address people open the console at; written into `amp.yaml` on the first run. A later run with a different value stops and asks you to change `server.public_url` in `amp.yaml` first |
| `AMP_INSTALL_DIR` | `/usr/local/bin` (Linux), `~/.local/bin` (macOS) | Where the `amp` binary goes |
| `AMP_DOWNLOAD_BASE` | the release on GitHub | A URL or a local folder holding the archives, `checksums.txt` and the release's Compose bundle, for machines without access to GitHub |

## What it installs

| | Linux and WSL2 | macOS |
| --- | --- | --- |
| Binary | `/usr/local/bin/amp` | `~/.local/bin/amp` |
| Settings | `/etc/amp/amp.yaml` (yours) and `/etc/amp/amp.env` (the installer's) | `~/Library/Application Support/amp/amp.yaml` and `amp.env` |
| Data | `/var/lib/amp`: the SQLite database, generated secrets, certificates, the sign-in users file | `~/Library/Application Support/amp/data` |
| Gateway | `/var/lib/amp/gateway`: its configuration, keys and `compose.yaml` | `…/amp/data/gateway` |
| Service | systemd unit `amp.service`, running as the `amp` user | launchd agent `com.wso2.amp` |
| Logs | `journalctl -u amp` | `~/Library/Logs/amp.log` |

`amp.yaml` holds the settings you change: sign-in, the database, the public URL and anything else in the [configuration reference](../../docs/amp-lite/configuration.md). The installer writes it on the first run and never touches it again. `amp.env` holds what the installer manages (ports and the gateway connection) and is rewritten on every run, so don't edit it.

## Everyday operations

The `amp` commands below read the same settings as the service. On Linux, run them as the `amp` user:

```bash
sudo -u amp env AMP_CONFIG=/etc/amp/amp.yaml AMP_DATA_DIR=/var/lib/amp amp secret show admin-password
```

On macOS:

```bash
env AMP_CONFIG="$HOME/Library/Application Support/amp/amp.yaml" AMP_DATA_DIR="$HOME/Library/Application Support/amp/data" ~/.local/bin/amp secret show admin-password
```

| Task | Linux and WSL2 | macOS |
| --- | --- | --- |
| Status | `systemctl status amp` | `launchctl print gui/$(id -u)/com.wso2.amp` |
| Restart after editing `amp.yaml` | `sudo systemctl restart amp` | `launchctl kickstart -k gui/$(id -u)/com.wso2.amp` |
| Follow the log | `journalctl -u amp -f` | `tail -f ~/Library/Logs/amp.log` |
| Gateway status | `amp module health ai-gateway` (as above) | the same |
| Gateway containers | `docker compose -f /var/lib/amp/gateway/compose.yaml ps` | `docker compose -f "$HOME/Library/Application Support/amp/data/gateway/compose.yaml" ps` |

Users are set in `amp.yaml` (`amp.default_users`, see the [user guide](../../docs/user-guide.md#adding-users)). Run the installer again after changing them: it rewrites the sign-in users file from `amp.yaml`.

## Upgrade

Run the installer again. It replaces the binary, restarts `amp` (which migrates the database as it starts) and restarts the gateway with the release's images. `amp.yaml`, the data, the generated secrets and the gateway's registration token are kept.

Changing a port later: run the installer with the new `AMP_*_PORT`, and update `server.public_url` in `amp.yaml` to match, because the installer writes that only once.

## Windows (WSL2)

Install inside a WSL2 Linux distribution, such as Ubuntu, with the Linux command above.

1. In Docker Desktop, turn on **Settings → Resources → WSL integration** for the distribution, so `docker` works inside it.
2. Turn on systemd in the distribution: add these lines to `/etc/wsl.conf`, then run `wsl --shutdown` in Windows and open the distribution again.

   ```ini
   [boot]
   systemd=true
   ```

3. Run the installer. Open the console from Windows at http://localhost:9000.

The installer stops and repeats step 2 if systemd isn't running.

## Uninstall

Linux and WSL2:

```bash
sudo systemctl disable --now amp
sudo docker compose -f /var/lib/amp/gateway/compose.yaml down -v
sudo rm -rf /etc/amp /var/lib/amp /usr/local/bin/amp /etc/systemd/system/amp.service
sudo systemctl daemon-reload
sudo userdel amp
```

macOS:

```bash
launchctl bootout gui/$(id -u)/com.wso2.amp
docker compose -f "$HOME/Library/Application Support/amp/data/gateway/compose.yaml" down -v
rm -rf "$HOME/Library/Application Support/amp" ~/Library/LaunchAgents/com.wso2.amp.plist ~/Library/Logs/amp.log ~/.local/bin/amp
```

If you installed with `AMP_INSTALL_DIR`, remove `amp` from that folder instead of the default one. This deletes everything, including the database and the generated secrets.

## Troubleshooting

- **"Docker is installed but not running":** start Docker (or Colima) and run the installer again. On Linux, the installer runs as root, so root must be able to reach Docker.
- **"amp did not start … within 60 seconds":** check the log. The installer refuses ports that are already in use, so this is usually something else, such as a setting in `amp.yaml`. If you then run the installer with a different `AMP_API_PORT`, also update `server.public_url` in `amp.yaml`: the first run already wrote it with the old port.
- **The gateway shows as not connected:** check `docker compose … ps` (above) and the controller's log (`docker compose … logs gateway-controller`). On Linux, a firewall that blocks containers from reaching the host's port 9243 stops the gateway connecting.
- **The console opens but sign-in fails from another machine:** `server.public_url` in `amp.yaml` must be the address people use; edit it and restart `amp`.
