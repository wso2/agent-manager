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

This chart runs one AI Gateway of the Choreo AI Management Platform: a gateway controller that connects to Agent Manager and takes its configuration from there, and a gateway runtime (router and policy engine) that serves agents' traffic. The product chart ([`deployments/helm/amp`](../amp/README.md)) bundles it as its default gateway; on its own it runs your own gateways, in another namespace or cluster.

Every name the chart uses follows the release: a release `edge` creates `edge-gateway-controller`, `edge-gateway-runtime`, the Secrets `edge-gateway-*`, and so on (`fullnameOverride` replaces `edge-gateway`). Several gateways can share a namespace.

## Installing

Add the gateway in the console, which shows its registration token. Put the token in a Secret, then install the chart with Agent Manager's addresses and the host name agents call the gateway at:

```bash
kubectl create secret generic edge-token -n gateways --from-literal=token=<token>
helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/gateway --version <version> -n gateways \
  --set controlPlane.url=https://amp.example.com:9243 \
  --set controlPlane.token.existingSecret=edge-token \
  --set amp.jwksUrl=https://amp.example.com/auth/external/jwks.json \
  --set listener.host=gw.example.com
```

`<version>` is the Agent Manager release. The controller connects to `controlPlane.url`, Agent Manager's internal server, over verified TLS: the certificate must be trusted by the system store, or by the CA in `controlPlane.caSecret`.

## Settings

The first settings in `values.yaml` are the ones a gateway needs; the rest tune the controller and runtime and are described in place.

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

## The gateway's Secrets

A hook Job runs before every install and upgrade (weight 5, after a parent chart's own hooks) and writes, in the release namespace:

- `<fullname>-encryption-key`, the AES-256 key the controller encrypts its stored data with, and `<fullname>-listener-tls`, a self-signed certificate for `listener.host` and `localhost` (unless `listener.tls.existingSecret` or `certManager.enabled`). Each is written only while it is missing, so an upgrade never replaces them.
- `<fullname>-token`, from `controlPlane.token.value`, rewritten whenever the value changes; the controller restarts with it. With `controlPlane.token.existingSecret` the Job only checks that Secret exists, and fails naming it when it does not.

The Secrets do not belong to the release: `helm uninstall` leaves them, and a reinstall picks them up again. The Job's ServiceAccount may read and update only these Secrets (and create Secrets). With `existingSecret`, a changed token takes effect after `kubectl rollout restart deployment/<fullname>-controller`.
