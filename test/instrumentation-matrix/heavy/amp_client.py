"""Client for agent-manager-service REST API — used by the heavy-tier driver
and the sample smoke tests to register external agents against a running
Agent Manager, and by the heavy tier to find where their traces are read.

The flow mirrors the Go e2e suite (`test/e2e/framework/` +
`test/e2e/operations/`), which is the authoritative reference for the real
endpoints and payloads:
  1. OAuth2 client_credentials grant against Thunder IDP        (auth.go)
     or file sign-in as a user                                  (POST /auth/login)
  2. POST create project                                        (project/create_project.go)
  3. POST create external agent                                 (agent/create_agent.go)
  4. POST get the agent's span key                              (POST /api/v1/observability/agents/{agent}/span-key)
"""
from __future__ import annotations

import hashlib
import time
from dataclasses import dataclass

import requests

_HTTP_TIMEOUT_S = 30
_TOKEN_REFRESH_SKEW_S = 30

# OAuth2 scopes requested in the client_credentials grant. The service authorizes
# every route against the token's scopes, and Thunder only
# puts a scope in a client_credentials token when it is *explicitly requested*
# (and the app is registered for it + assigned a role that grants it — both done
# for amp-api-client in the Thunder bootstrap). Omitting `scope` yields a token
# with no scope claim, so every call 403s. Request exactly the permissions the
# provisioning flow exercises: create project/agent, mint the agent's trace
# token, teardown deletes. Mirrors how the console requests its scope list.
# Unauthorised/unknown scopes are silently filtered by Thunder, so this stays a
# tight, intention-revealing set.
#
# Thunder v0.45 namespaces every AMP scope with the `amp:` resource-server
# handle (permissions are built as <resource-server>:<resource>:<action>; see
# agent-manager-service rbac.Permission.Scope). The service enforces the
# prefixed names, and Thunder filters the old bare names, so these MUST carry
# the `amp:` prefix or every call 403s.
_TOKEN_SCOPES = (
    "amp:project:create amp:project:read amp:project:delete "
    "amp:agent:create amp:agent:read amp:agent:delete amp:agent:token_manage"
)

# AMP caps resource names at 25 chars (utils.MaxResourceNameLength); when a
# cell id exceeds it, _safe_name keeps a prefix plus this many hash chars.
_MAX_NAME_LEN = 25
_HASH_LEN = 6


def _safe_name(cell_id: str) -> str:
    """Coerce a cell id into an AMP project/agent name.

    AMP enforces RFC 1035 DNS labels (agent-manager-service
    utils.ValidateResourceName): at most 25 chars, only `[a-z0-9-]`, starts
    with a letter, ends alphanumeric. Cell ids carry dotted versions and run
    ~47 chars, so fold non-alnum to `-` and, when too long, keep a readable
    prefix plus a short stable hash — deterministic so teardown reuses the
    same name, and collision-resistant when prefixes coincide."""
    slug = "".join(ch if (ch.isalnum() or ch == "-") else "-" for ch in cell_id.lower()).strip("-")
    if len(slug) <= _MAX_NAME_LEN:
        return slug
    digest = hashlib.sha1(cell_id.encode()).hexdigest()[:_HASH_LEN]
    prefix = slug[: _MAX_NAME_LEN - _HASH_LEN - 1].strip("-")
    return f"{prefix}-{digest}"


@dataclass
class IdpCredentials:
    """Thunder OAuth2 client_credentials grant inputs."""

    token_url: str  # e.g. http://thunder.amp.localhost:8080/oauth2/token
    client_id: str  # e.g. amp-api-client
    client_secret: str


@dataclass
class UserCredentials:
    """A user's file sign-in (POST /auth/login). observability-controller reads
    traces only with a signed-in user's token."""

    username: str
    password: str


@dataclass
class DeployedAgent:
    """An agent registered for a run, by name."""
    org: str
    project_name: str
    agent_name: str
    environment: str
    endpoint_url: str = ""
    api_key: str = ""


class AmpError(RuntimeError):
    """Raised when an AMP API call returns an unexpected status."""


class AmpClient:
    """REST client for agent-manager-service.

    Signs in as a machine client against Thunder IDP via OAuth2
    `client_credentials`, or as a user with file sign-in, and attaches
    `Authorization: Bearer <token>` to every call, refreshing the token
    proactively before expiry.
    """

    def __init__(self, base_url: str, credentials: IdpCredentials | UserCredentials, *,
                 org: str = "default", environment: str = "default"):
        self.base_url = base_url.rstrip("/")
        self.credentials = credentials
        self.org = org
        self.environment = environment
        self._token: str | None = None
        self._token_expires_at: float = 0.0
        self._session = requests.Session()

    # ── auth ────────────────────────────────────────────────────────────

    def access_token(self) -> str:
        """Return a current access token, refreshing within 30s of expiry.

        With IdpCredentials, follows test/e2e/framework/auth.go: POST the token
        endpoint with `grant_type=client_credentials` and HTTP Basic client
        credentials, plus an explicit `scope` (see _TOKEN_SCOPES) so the token
        carries the permissions RBAC checks against. With UserCredentials,
        signs in with POST /auth/login, whose token carries the user's
        permissions.
        """
        if self._token and time.monotonic() < self._token_expires_at - _TOKEN_REFRESH_SKEW_S:
            return self._token

        c = self.credentials
        if isinstance(c, UserCredentials):
            resp = self._session.post(
                f"{self.base_url}/auth/login",
                json={"username": c.username, "password": c.password},
                timeout=_HTTP_TIMEOUT_S,
            )
        else:
            resp = self._session.post(
                c.token_url,
                data={"grant_type": "client_credentials", "scope": _TOKEN_SCOPES},
                auth=(c.client_id, c.client_secret),
                headers={"Content-Type": "application/x-www-form-urlencoded"},
                timeout=_HTTP_TIMEOUT_S,
            )
        if resp.status_code != 200:
            raise AmpError(
                f"token fetch failed: {resp.status_code} {resp.text[:200]}"
            )
        body = resp.json()
        self._token = body["access_token"]
        # expires_in is seconds-from-now; track an absolute monotonic deadline.
        self._token_expires_at = time.monotonic() + int(body.get("expires_in", 3600))
        return self._token

    def _headers(self, *, json_body: bool = False) -> dict[str, str]:
        h = {"Authorization": f"Bearer {self.access_token()}"}
        if json_body:
            h["Content-Type"] = "application/json"
        return h

    def _request(self, method: str, path: str, *, json=None, expect: tuple[int, ...]):
        url = f"{self.base_url}{path}"
        resp = self._session.request(
            method, url, json=json,
            headers=self._headers(json_body=json is not None),
            timeout=_HTTP_TIMEOUT_S,
        )
        if resp.status_code not in expect:
            raise AmpError(
                f"{method} {path} → {resp.status_code} (expected {expect}): "
                f"{resp.text[:300]}"
            )
        return resp

    # ── provisioning ────────────────────────────────────────────────────

    def register_external_agent(self, org: str, name: str) -> None:
        """Create project `name` with an external agent of the same name.

        An external agent runs wherever its owner runs it; Agent Manager only
        registers it."""
        self._request(
            "POST", "/api/v1/projects",
            json={
                "apiVersion": "ai-control-plane.choreolabs.com/v1",
                "kind": "Project",
                "metadata": {"name": name},
                "spec": {"displayName": name},
            },
            expect=(202,),
        )
        self._request(
            "POST", "/api/v1/agents",
            json={
                "apiVersion": "ai-control-plane.choreolabs.com/v1",
                "kind": "Agent",
                "metadata": {
                    "name": name,
                    "annotations": {"ai-control-plane.choreolabs.com/project-id": name},
                },
                "spec": {
                    "displayName": name,
                    "provisioning": {"type": "external"},
                    "agentType": {"type": "external-agent-api", "subType": "custom-api"},
                },
            },
            expect=(202,),
        )

    def span_key(self, name: str) -> str:
        """Return a span key for agent `name` of project `name`, sent as
        AMP_AGENT_API_KEY. 501 means the observability module is off."""
        resp = self._request(
            "POST", f"/api/v1/observability/agents/{name}/span-key?project={name}",
            json={"expires_in": "24h"}, expect=(200,),
        )
        return resp.json()["token"]

    def observability_setup(self) -> tuple[str, str]:
        """Return where agents send spans (the OTLP/HTTP base URL) and where
        traces are read (observability-controller's URL). 501 means the
        observability module is off."""
        body = self._request("GET", "/api/v1/observability/setup", expect=(200,)).json()
        return body["otlpEndpoint"], body["queryUrl"]

    def resource_ids(self, project: str, agent: str) -> tuple[str, str]:
        """Return the IDs of the project and the agent, which
        observability-controller names them by."""
        project_doc = self._request("GET", f"/api/v1/projects/{project}", expect=(200,)).json()
        agent_doc = self._request(
            "GET", f"/api/v1/agents/{agent}?project={project}", expect=(200,),
        ).json()
        return project_doc["metadata"]["uid"], agent_doc["metadata"]["uid"]

    def teardown_agent(self, deployed: DeployedAgent) -> None:
        """Best-effort delete of the agent + project. Never raises — teardown
        runs in a finally block and a failure here shouldn't mask the cell's
        actual result."""
        for path in (
            f"/api/v1/agents/{deployed.agent_name}?project={deployed.project_name}",
            f"/api/v1/projects/{deployed.project_name}",
        ):
            try:
                self._request("DELETE", path, expect=(200, 202, 204, 404))
            except Exception:  # noqa: BLE001 - teardown is best-effort
                pass
