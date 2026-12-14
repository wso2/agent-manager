<!--
Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).

Choreo Labs LLC licenses this file to you under the Apache License,
Version 2.0 (the "License"); you may not use this file except
in compliance with the License.
You may obtain a copy of the License at

http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing,
software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
KIND, either express or implied.  See the License for the
specific language governing permissions and limitations
under the License.
-->

# Your own AI Gateway on Docker

This folder runs one AI Gateway on any machine with Docker, connected to a Choreo AI Management Platform that runs elsewhere. It uses the same gateway configuration as the bundled gateway (`../gateway`), so keep it beside that folder, as the release's Compose bundle ships it.

1. In the console, add a self-hosted gateway. The console shows its registration token, Agent Manager's internal URL and its key set URL.
2. Copy `.env.example` to `.env` and set `GATEWAY_CONTROLPLANE_URL`, `GATEWAY_TOKEN`, `GATEWAY_AMP_JWKS_URL` and `GATEWAY_HOST`.
3. Start it:

   ```bash
   docker compose up -d --wait
   ```

The console shows the gateway as active once its controller connects. Agents call it on port `GATEWAY_PORT` (19080) of this machine.

## Settings

| Setting | Meaning |
|---|---|
| `GATEWAY_CONTROLPLANE_URL` | Agent Manager's internal server, `https://<host>:<port>`. Required. |
| `GATEWAY_TOKEN` | The registration token. Required. |
| `GATEWAY_AMP_JWKS_URL` | Agent Manager's key set, `<public URL>/auth/external/jwks.json`. Required. |
| `GATEWAY_HOST` | The host name agents call the gateway at; the listener certificate is issued for it. Required. |
| `GATEWAY_PORT` | The port agents reach the gateway on (19080). |
| `GATEWAY_CONTROLPLANE_CA_DIR` | A folder with the PEM file of the CA that signed Agent Manager's internal certificate, for a private CA. Unset: the system's trusted CAs. |
| `GATEWAY_CONTROLPLANE_INSECURE` | `true` skips verifying Agent Manager's certificates; only for a self-signed one you cannot replace. |
| `GATEWAY_THUNDER_ISSUER`, `GATEWAY_THUNDER_JWKS_URL` | Also trust a ThunderID's agent tokens. Both or neither. |
| `GATEWAY_CONTROLLER_IMAGE`, `GATEWAY_RUNTIME_IMAGE` | The gateway images, for a mirror. |

One copy of this folder runs one gateway, as the Compose project `amp-gateway`. For a second gateway on the same machine, use another copy with its own `.env`, and set `COMPOSE_PROJECT_NAME` and `GATEWAY_PORT` there: otherwise it takes over the first one's containers and volumes. A Compose stack on the same machine already uses port 19080 for its bundled gateway.

The gateway's encryption key, listener certificate and admin password are generated on the first start and kept in the `gateway-config` volume; `docker compose down -v` deletes them. A new token takes effect with `docker compose up -d --force-recreate`.
