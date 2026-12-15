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

> Derived from the gateway Helm chart in [wso2/api-platform](https://github.com/wso2/api-platform) (`kubernetes/helm/gateway-helm-chart`, chart `2026.11.29-r1`, commit `792993c94bf5`) and changed; see [NOTICE](../../../NOTICE).

# AI Gateway on Kubernetes

This chart runs one AI Gateway of the Choreo AI Management Platform: a gateway controller that connects to Agent Manager and takes its configuration from there, and a gateway runtime (router and policy engine) that serves agents' traffic. It is not released on its own: the product chart ([`deployments/helm/amp`](../amp/README.md)) carries it, as the bundled gateway in mode `full` and as the only thing installed in mode `gateway`, for gateways of your own in another namespace or cluster. Its values sit under `gateway.` in the product chart.

Every name the chart uses follows the release: a release `edge` creates `edge-gateway-controller`, `edge-gateway-runtime`, the Secrets `edge-gateway-*`, and so on (`fullnameOverride` replaces `edge-gateway`). Several gateways can share a namespace.

## Installing

Add the gateway in the console, which shows its registration token. Put the token in a Secret, then install the product chart in mode `gateway` with Agent Manager's addresses and the host name agents call the gateway at:

```bash
kubectl create namespace gateways
kubectl create secret generic edge-token -n gateways --from-literal=token=<token>
helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n gateways \
  --set mode=gateway \
  --set gateway.controlPlane.url=https://amp.example.com:9243 \
  --set gateway.controlPlane.token.existingSecret=edge-token \
  --set gateway.amp.jwksUrl=https://amp.example.com/auth/external/jwks.json \
  --set gateway.listener.host=gw.example.com
```

`<version>` is the Agent Manager release. The controller connects to `controlPlane.url`, Agent Manager's internal server, over verified TLS: the certificate must be trusted by the system store, or by the CA in `controlPlane.caSecret`.

## Settings

The first settings in `values.yaml` are the ones a gateway needs; the rest tune the controller and runtime and are described in place. In the product chart each one is under `gateway.`: `gateway.controlPlane.url`, and so on.

| Value | Default | Meaning |
|---|---|---|
| `controlPlane.url` | | Agent Manager's internal server, `https://<host>:<port>`. Required. |
| `controlPlane.token.existingSecret` | | The Secret holding the registration token. |
| `controlPlane.token.key` | `token` | Its key. |
| `controlPlane.token.value` | | The token itself, for a quick start: it is kept in the Helm release record. |
| `controlPlane.caSecret` | | A Secret (key `ca.crt`) with the CA that signed Agent Manager's certificate, for a private CA. |
| `controlPlane.insecureSkipVerify` | `false` | Skip verifying Agent Manager's certificates. |
| `amp.jwksUrl` | | Agent Manager's key set, `<public URL>/auth/external/jwks.json`. Required. |
| `thunder.issuer`, `thunder.jwksUrl` | | Also trust a ThunderID's agent tokens. Both or neither. |
| `listener.host` | | The host name agents call the gateway at. Required. |
| `listener.tls.existingSecret` | | Your own listener certificate (a `kubernetes.io/tls` Secret). |
| `certManager.enabled` | `false` | Issue the listener certificate with cert-manager. |
| `runtime.service.type` | `ClusterIP` | The runtime Service; `LoadBalancer` or `NodePort` to expose it. |
| `controller.image`, `runtime.image` | the release's gateway images | Repository, tag and pull policy. |
| `config` | | The gateway's `config.toml`, as structured values. |
| `configToml` | | Raw TOML added at the top of `config.toml`. |

Values that hold a name or a URL are rendered as templates, so a parent chart can set them from its release (`https://{{ .Release.Name }}:9243`).

## Trusting Agent Manager

The controller connects to `controlPlane.url` over TLS and verifies Agent Manager's certificate; the runtime fetches `amp.jwksUrl` (and `thunder.jwksUrl`) the same way:

- A publicly trusted certificate needs nothing more: the system's CAs verify it.
- For a private CA, put the CA certificate in a Secret with the key `ca.crt`, in the release namespace, and set `controlPlane.caSecret` to its name. The chart adds it to the system's CAs in the controller and the runtime (`SSL_CERT_DIR`). A CA Secret always turns verification on.
- `controlPlane.insecureSkipVerify: true` skips verification, for a self-signed certificate you cannot replace. Agent Manager's own certificate is self-signed for `localhost` until it is given one: see "Gateways outside the cluster" in [the product chart's README](../amp/README.md#gateways-outside-the-cluster).

## Another namespace or cluster

The gateway needs to reach two addresses of Agent Manager: its internal server (port 9243 of the `<release>` Service in its namespace, or wherever you expose it, for example with the product chart's `ingress.internal`) and its public key set. In the same cluster, use the Service names, for example `https://amp.amp.svc:9243` and `http://amp.amp.svc:8080/auth/external/jwks.json`, with a certificate that names `amp.amp.svc`. From another cluster, use the addresses you exposed.

## Exposing the runtime

Agents call the runtime's Service, `<fullname>-runtime`, on port 8080 (HTTP) or 8443 (HTTPS, with the listener certificate). In the cluster that is `http://<fullname>-runtime.<namespace>.svc:8080`. To reach it from outside, set `runtime.service.type` to `LoadBalancer` (or `NodePort`), or put an Ingress in front of the Service, and set `listener.host` to the host agents use. Register the same address as the gateway's endpoint in the console.

## A new token

When you reconfigure the gateway in the console, it revokes the old token and shows a new one. With `controlPlane.token.existingSecret`, update the Secret and restart the controller:

```bash
kubectl -n gateways create secret generic edge-token --from-literal=token=<new token> --dry-run=client -o yaml | kubectl -n gateways apply -f -
kubectl -n gateways rollout restart deployment/edge-gateway-controller
```

With `controlPlane.token.value`, run `helm upgrade` with the new value: the hook rewrites the Secret and the controller restarts.

## The gateway's Secrets

A hook Job runs before every install and upgrade (weight 5, after a parent chart's own hooks) and writes, in the release namespace:

- `<fullname>-encryption-key`, the AES-256 key the controller encrypts its stored data with, and `<fullname>-listener-tls`, a self-signed certificate for `listener.host` and `localhost` (unless `listener.tls.existingSecret` or `certManager.enabled`). Each is written only while it is missing, so an upgrade never replaces them.
- `<fullname>-token`, from `controlPlane.token.value`, rewritten whenever the value changes; the controller restarts with it. With `controlPlane.token.existingSecret` the Job only checks that Secret exists, and fails naming it when it does not.

The Job runs `docker.io/alpine/k8s` for kubectl and the controller image for openssl; for a private registry, set `secretsJob.image` as well as the gateway images.

The Secrets do not belong to the release: `helm uninstall` leaves them, and a reinstall picks them up again. The Job's ServiceAccount may read and update only these Secrets (and create Secrets). With `existingSecret`, a changed token takes effect after `kubectl rollout restart deployment/<fullname>-controller`.

## Testing

`.github/scripts/test-gateway-chart.sh` renders the chart and checks names, the settings it refuses, trust and the Secrets hook. `.github/scripts/helm-smoke.sh` installs two gateways from this chart beside the product chart on k3d and checks they connect over verified TLS, before and after an upgrade.
