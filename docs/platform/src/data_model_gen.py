#!/usr/bin/env python3
"""Generates the ACP data-model diagram (HTML with inline SVG).

Usage: python3 data_model_gen.py <out.html> [<crops dir>]
       python3 data_model_gen.py --tables   (prints the tables the cards show, for render.sh --check)
"""
import html
import os
import sys

OUT = sys.argv[1]
CROPS = sys.argv[2] if len(sys.argv) > 2 else None

W, H = 2880, 1720

AREAS = {
    "tenancy": dict(name="Tenancy", color="#2563eb", fill="#eff6ff"),
    "agents": dict(name="Agents and identity", color="#059669", fill="#ecfdf5"),
    "providers": dict(name="LLM providers, MCP servers, plans", color="#be185d", fill="#fdf2f8"),
    "gateway": dict(name="Gateway module: gateways, artifacts, LLM, MCP, budgets and cost", color="#7c3aed", fill="#f5f3ff",
                    module="ai_gateway"),
    "secrets": dict(name="Secrets and identity providers", color="#dc2626", fill="#fef2f2"),
    "events": dict(name="Events and webhooks", color="#0891b2", fill="#ecfeff"),
    "audit": dict(name="Audit log and console usage", color="#b45309", fill="#fffbeb"),
    "internal": dict(name="Internals (workers)", color="#475569", fill="#f8fafc"),
    "hub": dict(name="AI Hub module: subscriptions, API portals and portal webhooks", color="#c2410c", fill="#fff7ed",
                module="ai_hub"),
    "obs": dict(name="Observability module: control part", color="#4d7c0f", fill="#f7fee7",
                module="observability"),
    "shadow": dict(name="Agent Discovery module: platform connections, scans and found agents", color="#0369a1",
                   fill="#f0f9ff", module="shadow_ai_discovery"),
    "modules": dict(name="Module host", color="#0f766e", fill="#f0fdfa"),
    "deferred": dict(name="Not in ACP yet, or kept outside this database", color="#64748b", fill="#ffffff"),
}

CHIPS = {
    "env": ("per environment", "#e2e8f0", "#334155"),
    "secret": ("uses a secret", "#fee2e2", "#991b1b"),
    "queue": ("worker queue", "#e0e7ff", "#3730a3"),
    "artifact": ("gateway artifact", "#ede9fe", "#5b21b6"),
    "gwmod": ("gateway module", "#f5f3ff", "#6d28d9"),
}

# How each core card's tables carry org_id; core cards not listed have none.
# Module cards get theirs in Card unless listed here with "".
ORG_ID = {
    "project": "org's id, no FK", "env": "org's id, no FK", "secret": "org's id, no FK",
    "cprov": "org's id, no FK", "ctmpl": "org's id, no FK", "cmcp": "org's id, no FK",
    "dest": "org's id, no FK", "outbox": "org's id, no FK", "modev": "org's id, no FK",
    "wlcred": "org's id, optional", "idp": "org's id, no FK", "okey": "org's id, no FK",
    "agent": "same org as its parent", "labels": "same org as its parent",
    "identity": "same org as its parent", "sub": "same org as its parent",
    "subfilt": "same org as its parent", "destproj": "same org as its parent",
    "delivery": "same org as its parent",
    "audit": "no FK, empty if none", "usage": "no FK, empty if none",
    "obsdel": "", "obsrep": "",
}

PURPOSE_CW = 6.25
FIELD_KCW = 6.75
FIELD_NCW = 5.9


def esc(s):
    return html.escape(s, quote=False)


def wrap(text, width_px, cw):
    maxc = max(8, int(width_px / cw))
    words, lines, cur = text.split(), [], ""
    for w in words:
        if cur and len(cur) + 1 + len(w) > maxc:
            lines.append(cur)
            cur = w
        else:
            cur = (cur + " " + w) if cur else w
    if cur:
        lines.append(cur)
    return lines


class Card:
    def __init__(self, key, area, x, y, w, title, table, purpose, fields=(), chips=(), rel=None,
                 hidden=False, deferred=False, token=False, columns=False):
        self.key, self.area, self.x, self.y, self.w = key, area, x, y, w
        # A module card shows its tables without the mod_<module>_ prefix.
        self.module = AREAS[area].get("module") or ("ai_gateway" if "gwmod" in chips else None)
        self.columns = columns
        self.title, self.table, self.purpose = title, table, purpose
        self.fields, self.chips, self.rel = list(fields), list(chips), rel
        org = ORG_ID.get(key)
        if org is None and self.module:
            # Module tables hold the org's id with no foreign key to it.
            org = "org's id, no FK"
        if org:
            self.fields.insert(0, ("org_id", org))
        self.hidden, self.deferred, self.token = hidden or token, deferred, token
        self.layout()

    def layout(self):
        inner = self.w - 24
        self.table_lines = []
        if self.table:
            maxc = int(inner / 6.8)
            cur = ""
            for part in self.table.split(", "):
                piece = part if not cur else cur + ", " + part
                if cur and len(piece) + 1 > maxc:
                    self.table_lines.append(cur + ",")
                    cur = part
                else:
                    cur = piece
            if cur:
                self.table_lines.append(cur)
            self.table_lines = [ln if len(ln) <= maxc else ln for ln in self.table_lines]
        # chip rows
        self.chip_rows, row, used = [], [], 0
        for ch in self.chips:
            cw = len(CHIPS[ch][0]) * 6.1 + 16
            if row and used + cw > inner:
                self.chip_rows.append(row)
                row, used = [], 0
            row.append(ch)
            used += cw + 6
        if row:
            self.chip_rows.append(row)
        self.purpose_lines = wrap(self.purpose, inner, PURPOSE_CW)
        self.rel_lines = wrap(self.rel, inner, 5.9) if self.rel else []
        self.field_rows = []
        for f in self.fields:
            k, n = (f if isinstance(f, tuple) else (f, ""))
            width = len(k) * FIELD_KCW + (len(n) * FIELD_NCW + 8 if n else 0)
            if width <= inner - 10:
                self.field_rows.append((k, n, False))
            else:
                self.field_rows.append((k, "", False))
                if n:
                    for ln in wrap(n, inner - 22, FIELD_NCW):
                        self.field_rows.append(("", ln, True))
        h = 12 + 18 + 14 * len(self.table_lines) + 6
        h += 16 * len(self.purpose_lines) + 4
        if self.rel_lines:
            h += 14 * len(self.rel_lines) + 2
        if self.field_rows:
            h += 8 + 16 * len(self.field_rows)
        if self.chips:
            h += 6 + 22 * len(self.chip_rows)
        h += 10
        self.h = h

    def tables(self):
        """The schema tables this card shows, with their module prefix."""
        if self.deferred or self.columns or not self.table:
            return []
        names = self.table.split(", ")
        if self.module:
            names = [n if n.startswith("mod_") else f"mod_{self.module}_{n}" for n in names]
        return names

    def top(self, dx=None):
        return (self.x + (self.w / 2 if dx is None else dx), self.y)

    def bottom(self, dx=None):
        return (self.x + (self.w / 2 if dx is None else dx), self.y + self.h)

    def left(self, dy=None):
        return (self.x, self.y + (self.h / 2 if dy is None else dy))

    def right(self, dy=None):
        return (self.x + self.w, self.y + (self.h / 2 if dy is None else dy))

    def svg(self):
        a = AREAS[self.area]
        col = a["color"]
        out = []
        dash = ' stroke-dasharray="7 5"' if (self.hidden or self.deferred) else ""
        fill = "#f8fafc" if self.hidden else ("#ffffff" if not self.deferred else "#fafafa")
        stroke = "#64748b" if self.hidden else ("#94a3b8" if self.deferred else col)
        out.append(f'<g class="card" id="card-{self.key}">')
        out.append(f'<rect x="{self.x}" y="{self.y}" width="{self.w}" height="{self.h}" rx="9" '
                   f'fill="{fill}" stroke="{stroke}" stroke-width="1.6"{dash} filter="url(#shadow)"/>')
        if not (self.hidden or self.deferred):
            out.append(f'<rect x="{self.x}" y="{self.y}" width="6" height="{self.h}" rx="3" fill="{col}"/>')
        tcol = "#64748b" if self.deferred else ("#334155" if self.hidden else "#0f172a")
        y = self.y + 24
        out.append(f'<text x="{self.x + 14}" y="{y}" class="ctitle" fill="{tcol}">{esc(self.title)}</text>')
        if self.hidden:
            bx = self.x + self.w - 82
            out.append(f'<rect x="{bx}" y="{self.y + 9}" width="70" height="20" rx="10" fill="#334155"/>')
            badge = "TOKEN" if self.token else "HIDDEN"
            out.append(f'<text x="{bx + 35}" y="{self.y + 23}" class="badge" text-anchor="middle">{badge}</text>')
        for ln in self.table_lines:
            y += 14
            out.append(f'<text x="{self.x + 14}" y="{y}" class="ctable">{esc(ln)}</text>')
        y += 6
        for ln in self.purpose_lines:
            y += 16
            out.append(f'<text x="{self.x + 14}" y="{y}" class="cpurpose" fill="{tcol}">{esc(ln)}</text>')
        y += 4
        if self.rel_lines:
            for ln in self.rel_lines:
                y += 14
                out.append(f'<text x="{self.x + 14}" y="{y}" class="crel" fill="{col if not self.deferred else "#64748b"}">{esc(ln)}</text>')
            y += 2
        if self.field_rows:
            y += 6
            out.append(f'<line x1="{self.x + 14}" y1="{y - 1}" x2="{self.x + self.w - 12}" y2="{y - 1}" stroke="#e2e8f0"/>')
            for k, n, cont in self.field_rows:
                y += 16
                if cont:
                    out.append(f'<text x="{self.x + 30}" y="{y}" class="fnote">{esc(n)}</text>')
                else:
                    out.append(f'<text x="{self.x + 14}" y="{y}"><tspan class="fkey">{esc(k)}</tspan>'
                               + (f'<tspan class="fnote" dx="7">{esc(n)}</tspan>' if n else "") + '</text>')
        if self.chips:
            y += 10
            for row in self.chip_rows:
                cx = self.x + 14
                for c in row:
                    label, bg, fg = CHIPS[c]
                    cw = len(label) * 6.1 + 16
                    out.append(f'<rect x="{cx}" y="{y}" width="{cw:.0f}" height="18" rx="9" fill="{bg}"/>')
                    out.append(f'<text x="{cx + cw / 2:.0f}" y="{y + 13}" class="chip" fill="{fg}" text-anchor="middle">{esc(label)}</text>')
                    cx += cw + 6
                y += 22
        out.append('</g>')
        return "\n".join(out)


cards = {}


def card(*a, **kw):
    c = Card(*a, **kw)
    cards[c.key] = c
    return c


# ---------------------------------------------------------------- Tenancy
TOP = 190
card("project", "tenancy", 50, TOP, 230, "Project", "projects",
     "Groups an org's agents and the LLM and MCP proxies they use.",
     [("name", "URL name, immutable"), ("display_name", ""), ("description", "")],
     rel="Can't be deleted while it has agents, LLM proxies or MCP proxies.")
card("org", "tenancy", 350, TOP, 240, "Organization", "",
     "Not stored: the caller's token names it. Every tenant-owned row holds its id as org_id.",
     [("id", "the token's ouId"), ("handle", "the token's ouHandle")], token=True)
card("env", "tenancy", 660, TOP, 230, "Environment", "environments",
     "Exactly one per org, named default; it is what makes the org exist here. Created at startup for the file sign-in trial org, else on the org's first request. Never shown in or accepted by the API or console.",
     [("name", "always 'default'"), ("is_production", "no")],
     rel="Kept so more environments can come later with no table changes.", hidden=True)

# ---------------------------------------------------------------- Agents
AY = 640
card("agent", "agents", 60, AY, 250, "Agent", "agents",
     "An external agent registered with ACP. ACP connects agents; it doesn't build or run them.",
     [("name", "unique per org"), ("display_name", ""), ("provisioning_type", "external")])
card("labels", "agents", 360, AY, 240, "Agent label", "agent_labels",
     "Key/value tags for filtering agents.",
     [("label_key", ""), ("label_value", "")], rel="Up to 10 per agent.")
card("identity", "agents", 360, 0, 240, "Agent identity",
     "agent_identities, agent_external_identities, agent_external_identity_issuers",
     "The agent's identity in Thunder and the queue that provisions it, or the identity it has in a trusted IdP.",
     [("source", "trusted IdP"), ("issuer", "token issuer"), ("claims", "agent identifiers"),
      ("thunder_agent_id", "Thunder binding"), ("thunder_client_id", "Thunder binding"),
      ("status", "pending ... completed | failed"), ("next_retry_at", "")],
     rel="Client secrets are never stored.", chips=["env", "queue"])
card("gwset", "agents", 360, 0, 240, "Agent gateway settings", "agent_gateway_settings",
     "How the gateway protects calls to this agent.",
     [("api_key_security", ""), ("oauth_*", "issuers, audiences"), ("cors_*", "origins, methods"),
      ("timeout_seconds", "")], chips=["env", "gwmod"])
card("aiapp", "agents", 640, AY, 250, "AI application", "ai_applications",
     "The agent's application record on the gateway.",
     [("handle", ""), ("name", "")], chips=["env", "gwmod"])
card("exposure", "agents", 640, 0, 250, "Agent exposure", "agent_exposures",
     "Publishes the agent through the gateway.",
     [("protocol", "a2a | rest"), ("artifact_id", "its gateway artifact")], chips=["env", "artifact", "gwmod"])
card("acard", "agents", 640, 0, 250, "Agent card", "agent_cards",
     "Cached A2A agent card, fetched and refreshed by a worker.",
     [("source_url", ""), ("card", "JSON"), ("card_hash", ""), ("status", "")], chips=["env", "queue", "gwmod"])
card("a2a", "agents", 640, 0, 250, "A2A proxy", "a2a_proxies",
     "Gateway route to an A2A agent's upstream.",
     [("upstream_auth_header", "")], chips=["env", "secret", "gwmod"])
card("mconf", "agents", 60, 0, 250, "Agent model config", "agent_model_configs, agent_teardowns",
     "A named LLM or MCP connection the agent uses.",
     [("name", "unique per agent"), ("type", "llm | mcp | agent")],
     rel="agent_teardowns holds a deleted agent until cleanup.",
     chips=["gwmod"])
card("mlinks", "agents", 60, 0, 250, "Config bindings",
     "agent_model_config_llm, agent_model_config_mcp, agent_model_config_mcp_envs, agent_model_config_vars",
     "Which proxy each config points at, and the env-var names given to the agent.",
     [("llm_proxy_id", "+ policy settings"), ("mcp_proxy_id", "+ excluded / mapping"),
      ("variable_key", "-> variable_name")], chips=["env", "gwmod"])


def stack(keys, y0, gap=24):
    y = y0
    for k in keys:
        cards[k].y = y
        y += cards[k].h + gap


stack(["labels", "identity", "gwset"], AY)
stack(["aiapp", "exposure", "acard", "a2a"], AY)
stack(["agent", "mconf", "mlinks"], AY, gap=56)

# ---------------------------------------------------------------- LLM providers and MCP servers (core)
PY = max(cards[k].y + cards[k].h for k in cards if cards[k].area == "agents") + 22 + 30 + 58
card("cmcp", "providers", 420, PY, 220, "MCP server", "mcp_servers",
     "An MCP server's upstream and what it offers. Fronted by the gateway's MCP proxies.",
     [("handle", "unique per org"), ("url", ""), ("secret_id", "its credential"), ("tools", "JSON, discovered")],
     rel="Can't be deleted while an MCP proxy fronts it.", chips=["secret"])
card("cprov", "providers", 670, PY, 220, "LLM provider", "llm_providers",
     "An org-wide connection to an LLM service. Served by the gateway through its gateway config.",
     [("handle", "unique per org"), ("template_handle", ""), ("upstream", "JSON, main and sandbox"),
      ("model_providers", "JSON")],
     rel="Can't be deleted while an LLM proxy uses it.", chips=["secret"])
card("ctmpl", "providers", 670, 0, 220, "LLM provider template", "llm_provider_templates",
     "An org's own provider template. Built-ins ship in code.",
     [("handle", "unique per org"), ("metadata", "endpoint, auth")],
     rel="Can't be deleted while a provider is built from it.")
cards["ctmpl"].y = cards["cprov"].y + cards["cprov"].h + 70
card("cmodel", "providers", 670, 0, 220, "Model", "models, model_targets, model_endpoint_refs, model_endpoints",
     "A model name clients send, routed to LLM providers' models, and the endpoints that serve Models.",
     [("handle", "unique per org"), ("model_name", "unique per org"), ("provider_id", "target: core provider"),
      ("context", "endpoint: unique per org")],
     rel="A provider can't be deleted while a Model targets it.")
cards["cmodel"].y = cards["ctmpl"].y + cards["ctmpl"].h + 70
card("cmanaged", "providers", 420, 0, 220, "Managed resource", "managed_resources",
     "Which module manages a core row it imports from an outside system.",
     [("kind", "+ resource_id, the row"), ("manager", "the module"), ("revision", "last applied")],
     rel="Locks the row for users until it is detached.")
cards["cmanaged"].y = cards["cmcp"].y + cards["cmcp"].h + 70
card("cplan", "providers", 420, 0, 220, "Subscription plan", "subscription_plans, subscription_plan_conditions",
     "An org's plans for MCP proxies, with their conditions in order. A developer portal's are copied in by the AI Hub.",
     [("handle", "unique per org"), ("status", "ACTIVE | INACTIVE"), ("origin", "here or a developer portal"),
      ("condition_type", "request, tool-call or token count | custom")],
     rel="Deprecated, or deleted if unused.")
cards["cplan"].y = cards["cmanaged"].y + cards["cmanaged"].h + 70

# ---------------------------------------------------------------- Gateway area
GY = TOP
card("gwenv", "gateway", 975, GY, 245, "Gateway placement",
     "gateway_environments, environment_default_gateways",
     "Attaches each gateway to the hidden default environment and names the default ingress and egress gateway.",
     [("gateway_id", "attached gateway"), ("role", "ingress | egress default")],
     rel="New gateways are attached automatically. A default can't be detached or deleted.", chips=["env"])
card("gateway", "gateway", 1280, GY, 250, "Gateway", "gateways",
     "An AI gateway that serves agent, LLM and MCP traffic. Any number per org.",
     [("name", "unique per org"), ("functionality_type", "ingress | egress | both"),
      ("hosting", "managed | self_hosted"), ("vhost", ""), ("runtime_url", "")])
card("gwkids", "gateway", 1590, GY, 270, "Gateway tokens and sync",
     "gateway_tokens, gateway_keys, gateway_events, gateway_event_states",
     "How the gateway authenticates, the keys it sends spans with (listed only), and the change feed it syncs from.",
     [("token_prefix", "unique"), ("status", "active | revoked"), ("sent", "gateway key sent over the connection"),
      ("seq, action", "change-feed entry")])
RY = 620
card("apikeys", "gateway", 975, RY, 245, "API key", "api_keys",
     "Keys that let clients call a deployed artifact.",
     [("name", "unique per artifact"), ("key_hash", ""), ("masked_key", ""), ("status", ""), ("expires_at", "")])
card("artifact", "gateway", 1280, RY, 250, "Artifact", "artifacts",
     "Base row for anything deployable to a gateway.",
     [("kind", "LlmProvider | LlmProxy |"), ("", "McpProxy | McpProxyMapping |"), ("", "Agent | RestApi | WebSubAPI"),
      ("handle", "unique per org"), ("name, version", "unique per org")])
card("deploy", "gateway", 1590, RY, 270, "Gateway deployment", "artifact_deployments",
     "Each rendered version of an artifact sent to a gateway.",
     [("gateway_id", ""), ("content", "rendered config"), ("base_deployment_id", "")])
card("status", "gateway", 1590, 0, 270, "Deployment status", "artifact_gateway_status",
     "Wanted vs actual state of an artifact on each gateway. The render queue.",
     [("status", "PENDING ... DEPLOYED | FAILED"), ("status_desired", ""), ("next_attempt_at", "")],
     chips=["queue"])
cards["status"].y = cards["deploy"].y + cards["deploy"].h + 22

TY = cards["status"].y + cards["status"].h + 80
TW = 215
PW = 250  # wide enough for its title
card("prov", "gateway", 975, TY, PW, "LLM provider gateway config",
     "llm_providers, llm_provider_teardowns, llm_provider_key_revocations",
     "How gateways serve a core LLM provider: its settings and placement. A deployment adds the provider's upstream when a gateway pulls it.",
     [("provider_id", "the core provider's id"), ("context, vhost", ""), ("policies, security", "JSON")],
     rel="A teardown holds a deleted provider until its gateways drop it. A key revocation holds a deleted proxy's key on the provider until it is revoked.")
card("lproxy", "gateway", 1255, TY, TW, "LLM proxy",
     "llm_proxies, llm_proxy_providers, llm_proxy_retirements",
     "A project's governed route to a provider. What agents call.",
     [("project_id", "owning project"), ("provider_id", "core LLM provider"), ("configuration", "policies")],
     rel="llm_proxy_providers lists the extra providers a multi-provider proxy routes to. A retirement holds a proxy an agent stopped using until it is deleted.",
     chips=["secret"])
card("mproxy", "gateway", 1500, TY, TW, "MCP proxy", "mcp_proxies",
     "Gateway front for a core MCP server, which gives it its upstream and tools.",
     [("project_id", "empty = org-level"), ("mcp_server_id", "core MCP server, no FK"), ("configuration", "JSON")])
card("mmap", "gateway", 1745, TY, TW, "MCP proxy mapping", "mcp_proxy_mappings",
     "An agent's own deployable mapping of an MCP proxy.",
     [("source_mcp_proxy_id", "the MCP proxy"), ("configuration", "JSON")])
BY = max(cards[k].y + cards[k].h for k in ("prov", "lproxy", "mproxy", "mmap")) + 70
card("tmpl", "gateway", 975, BY, PW, "Template settings", "llm_provider_templates",
     "The gateway settings of a core template (token extraction). Built-ins' ship in code.",
     [("template_handle", "the core template"), ("configuration", "JSON")])
card("imports", "gateway", 1255, BY, TW, "Gateway import",
     "imported_artifacts, import_claims, import_refused_templates, imported_budgets, import_refused_budgets",
     "What the module imported from gateways: marks on artifacts, claims on the core rows it applied, refused twin templates, each gateway's copy of a budget, refused budget names.",
     [("core_kind, core_id", "the core row mirrored"), ("source_label", "gateway name"),
      ("detached", "claim kept after detach")], chips=["gwmod"])
card("scopes", "gateway", 1500, BY, TW, "MCP scope", "mcp_proxy_scopes, mcp_proxy_scope_tools",
     "Named permission on an MCP proxy, covering a set of tools.",
     [("action", "unique per proxy"), ("tool_name", "one row per tool")])
card("endpoint", "gateway", 1745, BY, 232, "MCP endpoint", "mcp_proxy_endpoints, mcp_proxy_endpoint_environments",
     "Where and how the proxy's MCP server is served. One per proxy in ACP, placed in the default environment.",
     [("configuration", "policies, security"), ("artifact_id", "per env")],
     chips=["env"])

UY = max(cards[k].y + cards[k].h for k in ("tmpl", "scopes", "endpoint")) + 70
card("budget", "gateway", 975, UY, PW, "Budget", "budgets",
     "A limit on LLM spend in a period: what it covers, who is exempt, and who is warned.",
     [("name", "unique per org"), ("budget_key", "unique per org; gateways count under it"),
      ("limit_config", "amount, period, action; JSON"), ("filters, exemptions", "JSON"),
      ("thresholds, channels", "warnings; JSON")])
card("busage", "gateway", 975, 0, PW, "Budget usage", "budget_usage",
     "What gateways report a budget has spent in a period, one row per source.",
     [("budget_id", "the budget"), ("budget_usage_id", "what is counted"), ("period_start", ""),
      ("source", "a gateway's counter"), ("spent", "USD, as text")])
cards["busage"].y = cards["budget"].y + cards["budget"].h + 60
card("cost", "gateway", 1500, UY, TW, "Cost usage", "cost_usage",
     "What LLM traffic cost per month and combination, as gateways report it. Kept 3 months.",
     [("month", ""), ("cost_key", "the combination"), ("source", "a gateway's counter"),
      ("dimensions", "JSON: project, user, model"), ("cost", "USD, as text")])
card("gmodel", "gateway", 1255, UY, TW, "Model gateway config", "models, model_endpoints, model_teardowns",
     "How gateways serve a core Model or model endpoint: policies, security, transformers and placement.",
     [("model_id, endpoint_id", "the core row's id"), ("configuration", "JSON")],
     rel="A teardown holds a deleted one until its gateways drop it.")
card("prices", "gateway", 1745, UY, 232, "Model price", "model_prices",
     "The org's catalog of model prices, filled from the price files gateways post. Read-only in the API.",
     [("model", "unique per org"), ("provider", ""), ("*_per_million", "input, output, cached input; USD")])
card("missuer", "gateway", 1500, 0, 477, "MCP proxy issuer", "mcp_proxy_issuers, mcp_proxy_tool_rules, mcp_proxy_external_auth",
     "An external issuer a proxy accepts, with its optional audience, and the claim rules that gate its tools.",
     [("issuer", "unique per proxy"), ("audience", "empty = the proxy's URL"), ("tool_name", "one rule per tool"),
      ("claims", "JSON")])
cards["missuer"].y = max(cards[k].y + cards[k].h for k in ("cost", "prices")) + 70

# ---------------------------------------------------------------- Right column
RX = 2050
card("secret", "secrets", RX, TOP, 300, "Secret", "secrets, secret_jobs",
     "Every credential, encrypted in this database or held in an external vault, and the vault work waiting on a commit.",
     [("owner_kind, owner_id", "who uses it; mod:<module> for modules"), ("provider", "db | vault name"),
      ("ciphertext", "AES-256-GCM"), ("key_id", "for key rotation"), ("external_ref", "vault path"),
      ("action", "job: promote | destroy")], chips=["queue"])
SY2 = cards["secret"].y + cards["secret"].h + 40
card("idp", "secrets", RX, SY2, 300, "Identity provider", "identity_providers",
     "An OAuth2 server that issues the org's tokens. The platform registers clients on it, or records ones made there.",
     [("name", "unique per org"), ("type", "fixed once created"), ("config", "JSON: endpoints, issuer, JWKS URI"),
      ("credential_ref", "its provisioning credential's secret")], chips=["secret"])
card("okey", "secrets", RX + 400, SY2, 300, "OAuth2 key", "oauth2_keys",
     "An OAuth2 client on an identity provider. Its consumer secret is never stored.",
     [("name", "unique per org"), ("consumer_key", "unique per identity provider"),
      ("registration_token_ref", "its RFC 7592 token's secret")],
     rel="Its identity provider can't be deleted while it has keys.", chips=["secret"])
SECRET_CARDS = ["secret", "idp", "okey"]

EY = max(cards[k].y + cards[k].h for k in SECRET_CARDS) + 36 + 22 + 58 + 40
ECW, ESP = 240, 265
card("sub", "events", RX, EY, ECW, "Event subscription", "event_subscriptions",
     "Which events to send where, for the org, a project or an agent.",
     [("scope", "org | project | agent"), ("project_id, agent_id", ""), ("enabled", "")],
     rel="Deleted with its agent.")
card("dest", "events", RX + ESP, EY, ECW, "Event destination", "event_destinations",
     "A webhook or other target for events.",
     [("handle", "unique per org"), ("name", "unique per org"), ("kind", ""), ("config", "JSON"),
      ("availability", "all | org | projects")],
     chips=["secret"])
card("delivery", "events", RX + 2 * ESP, EY, ECW, "Event delivery", "event_deliveries, event_delivery_subscriptions",
     "One event sent to one destination, with retries. Outlives deleted agents.",
     [("event_type", ""), ("status, attempts", ""), ("response_code", "")], chips=["queue"])
card("subfilt", "events", RX, 0, ECW, "Subscription filters",
     "event_subscription_types, event_subscription_environments",
     "Event types to match, and environments (always empty in ACP = all).",
     [("event_type", "one row per type"), ("environment_id", "")])
card("destproj", "events", RX + ESP, 0, ECW, "Destination projects", "event_destination_projects",
     "The projects a destination is limited to.",
     [("project_id", "")])
card("outbox", "events", RX + 2 * ESP, 0, ECW, "Event outbox", "event_outbox",
     "Events waiting to be turned into deliveries.",
     [("body", "JSON"), ("available_at", "")], chips=["queue"])
y2 = max(cards[k].y + cards[k].h for k in ("sub", "dest", "delivery")) + 60
for k in ("subfilt", "destproj", "outbox"):
    cards[k].y = y2

card("audit", "audit", RX, 0, 360, "Audit event", "audit_events",
     "One row per console or API action. Insert only; old rows aged out.",
     [("occurred_at", ""), ("action", "e.g. agent.delete"), ("actor_id", "username"),
      ("resource_type, resource_id", ""), ("outcome", "success | failure | deny")])
card("usage", "audit", RX + 390, 0, 380, "Usage event", "usage_events",
     "Console and API feature usage. Store and export only.",
     [("occurred_at", ""), ("source", "api | console"), ("feature_code", ""), ("username", ""),
      ("dimensions", "JSON")])
card("locks", "internal", RX, 0, 360, "Lock", "locks, mod_ai_gateway_locks",
     "A lease that lets only one instance run a singleton worker.",
     [("name", "e.g. agent_identity.reconciler"), ("owner", "empty = free"), ("expires_at", "")],
     rel="The gateway module keeps its drift-scan lease in its own table, same columns.")
card("queues", "internal", RX + 390, 0, 380, "Queue columns", "claimed_by, claimed_until",
     "Rows a worker claims carry a lease instead of a lock: agent identities, agent cards, deployment status, secret jobs, event outbox, event deliveries, module event deliveries.",
     [], chips=["queue"], columns=True)

card("modules", "modules", RX, 0, 240, "Applied migration", "schema_migrations",
     "The core's and each module's applied migrations. Which modules are on comes from config.yaml. Module tables are named mod_<module>_<table>.",
     [("component, version", ""), ("checksum", "sha256")])
card("modev", "modules", RX + 265, 0, 240, "Module event", "module_events, module_event_deliveries",
     "Events for modules, one delivery per subscribing module, retried with backoff.",
     [("type", "e.g. agent.created"), ("source", "core or a module"), ("attempts", "")], chips=["queue"])
card("wlcred", "modules", RX, 0, 240, "Workload credential", "workload_credentials, workload_instances",
     "A module workload's credential, presented in heartbeats for short-lived tokens, and the instances that heartbeat. Only a hash is kept.",
     [("module, workload", ""), ("subject", ""), ("revoked_at", ""), ("last_seen", "per instance")])

# ---------------------------------------------------------------- Deferred strip
DW = 360
dx = 60
deferred = [
    ("d_eval", "Evaluation runs and scores", "runs, scores",
     "Runs and their totals are kept in observability-controller's own database and the scores in ClickHouse beside the spans, not here. Evaluators, monitors with their alert rules and the judge connection are the observability module's tables."),
    ("d_host", "Hosted-agent runtime", "builds, deployments, env vars, resources, git credentials, agent kinds",
     "ACP only connects external agents. Added if hosted agents come to ACP."),
    ("d_pmcp", "Project MCP proxies", "mcp_proxies.project_id",
     "Exposing a hosted agent's own MCP endpoint. ACP can read and delete one, but nothing creates one."),
    ("d_envs", "More environments", "environment rows, deployment pipeline, per-env Thunder",
     "Full product only. Per-environment tables already carry environment_id."),
]
for key, t, tb, p in deferred:
    card(key, "deferred", dx, 0, DW, t, tb, p, deferred=True)
    dx += DW + 24
outside = [
    ("o_thunder", "Identity provider", "its own database",
     "Agent identities come from an identity provider an organization registers; ours stores only their IDs and claims. The stack runs none."),
    ("o_obs", "Traces", "observability module's trace store",
     "Span content is in ClickHouse, written by the OTel collector and read by observability-controller. Logs and metrics are not stored."),
    ("o_users", "Users and roles", "config file",
     "Console sign-in and role mapping come from a file. Tables refer to users by username."),
]
dx += 30
for key, t, tb, p in outside:
    card(key, "deferred", dx, 0, DW, t, tb, p, deferred=True)
    dx += DW + 24

# ---------------------------------------------------------------- AI Hub and observability modules
# Placed in their own row, below the areas above, in the Areas section.
HW = 300
card("hsub", "hub", 60, 0, HW, "Subscription", "subscriptions",
     "A subscriber's subscription to an MCP proxy on a plan, copied in from a developer portal.",
     [("source_id", "its id at the portal"), ("artifact_handle", "the MCP proxy"), ("plan_id", "the plan"),
      ("subscriber_id", "")], chips=["secret"])
card("hwhs", "hub", 400, 0, HW, "Webhook secret", "webhook_secrets, webhook_secret_versions",
     "What developer portals sign their webhook deliveries with, and the versions still accepted.",
     [("handle", "unique per org"), ("type", "PORTAL"), ("secret_hash", "names the secret in a delivery"),
      ("version", "a few kept per secret")], chips=["secret"])
card("hportal", "hub", 740, 0, HW, "API portal", "portals",
     "An API Portal & AI Hub instance the org publishes to: its address and its connection status.",
     [("handle", "unique per org"), ("url", "unique per org"), ("public_url", "shown to developers"),
      ("status", "pending | active | failed")])
card("hpub", "hub", 740, 0, HW, "Listing", "publications, publication_contents, publication_plan_mappings",
     "An MCP proxy's or agent's draft or live listing on a portal, with what it holds and the plans it offers.",
     [("item_id", "the MCP proxy or agent"), ("is_draft", "one draft, one live"), ("status", "PUBLISHED | DEPRECATED")])
OW = 360
card("obsdel", "obs", 1760, 0, OW, "Plane message", "plane_messages, plane_states",
     "A message that waits for observability-controller to confirm it on its WebSocket, such as a deleted agent. A plane's row numbers its messages.",
     [("plane_id", "shared"), ("seq", "the order sent"), ("kind", "agent.deleted | key.sign | key.cancel"), ("expires_at", "dropped unsent after")])
card("obsrep", "obs", 2150, 0, OW, "Trace store health", "reports",
     "observability-controller's last report of the trace store's health, one row per instance. Aggregates only.",
     [("instance", "PK"), ("store_reachable", ""), ("newest_span", ""), ("reported_at", "")])
card("obskey", "obs", 2540, 0, 280, "Key request", "key_requests",
     "A call waiting for an agent's span key or a gateway's key, which observability-controller signs and seals to the call's one-time key.",
     [("slot", "caps waiting calls per org"), ("sealed_key", "the signed key, sealed"), ("created_at", "dropped after a minute")])
# Evaluation's settings, in a second row.
EW = 320
card("obseval", "obs", 1760, 0, EW, "Custom evaluator", "evaluators",
     "An LLM judge's prompt or Python code, by the identifier monitors name it with. Built-in evaluators are compiled in.",
     [("identifier", "unique per org"), ("kind", "code | llm_judge"), ("level", "trace | agent | llm")])
card("obsmon", "obs", 2120, 0, EW, "Monitor", "monitors, monitor_evaluators, last_runs",
     "A saved choice of evaluators for one agent, with their settings, for every interval or for a past window, and the last run observability-controller reported for it.",
     [("agent_id", "the agent's id, no FK"), ("name", "unique per agent"), ("kind", "future | past"),
      ("started", "false while stopped")])
card("obsjudge", "obs", 2480, 0, EW, "Judge connection", "judge_connections",
     "The address and model an organization's LLM judges call, one row per organization. Its key is in Secrets, never here.",
     [("base_url", ""), ("model", ""), ("has_api_key", "")], chips=["secret"])
card("obsplane", "obs", 1760, 0, OW, "Connected plane", "planes, plane_orgs",
     "An observability plane an organization's admin connected, and which organizations it serves. The shared plane has no row.",
     [("subject", "its credential's; the credential by ID only"), ("owner_org_id", "one plane per owner"),
      ("first_opened_at", "moves the owner onto it"), ("plane_orgs.org_id", "PK: one plane per organization")])
# Agent Discovery, in a row of its own below.
SW = 360
card("sconn", "shadow", 60, 0, SW, "Platform connection", "connections",
     "An AI platform, a source code account or an uploaded inventory the org scans. Its credential is in Secrets, by path.",
     [("name_key", "the name in lower case, unique per org"), ("provider", "openai | bedrock | github | ..."),
      ("config", "settings, no credential")], chips=["secret"])
card("sscan", "shadow", 470, 0, SW, "Scan", "scans, scan_connections, active_scans",
     "A scan of one or more connections, run by a worker or, for source code, by a command that uploads its results. "
     "An org's active scan has a row in active_scans, so only one runs at a time.",
     [("status", "pending | queued | running | succeeded | partial | failed"), ("claimed_until", "the worker's lease"),
      ("scan_connections.position", "the order connections run in")], chips=["queue"])
card("sfind", "shadow", 920, 0, SW, "Found agent", "findings, finding_signals, scan_findings",
     "An agent a scan found, with the evidence for it and the scans that saw it. Onboarding links it to a core agent.",
     [("external_id", "its id at the platform, unique per connection and kind"), ("present", "seen by the last scan"),
      ("linked_agent_id", "the core agent, no FK")])

if OUT == "--tables":
    for name in sorted({t for cd in cards.values() for t in cd.tables()}):
        print(name)
    sys.exit(0)

# ---------------------------------------------------------------- Areas


def bbox(keys, pad=30, top=58):
    xs = [cards[k].x for k in keys]
    ys = [cards[k].y for k in keys]
    xe = [cards[k].x + cards[k].w for k in keys]
    ye = [cards[k].y + cards[k].h for k in keys]
    return [min(xs) - pad, min(ys) - top, max(xe) + pad, max(ye) + pad]


area_boxes = {}
LEFT_X0, LEFT_X1 = 30, 915
GW_X0, GW_X1 = 945, 2002
R_X0, R_X1 = 2022, 2850
t_b = bbox(["project", "org", "env"])
area_boxes["tenancy"] = [LEFT_X0, t_b[1], LEFT_X1, t_b[3] + 104]
ag_b = bbox(["agent", "labels", "identity", "gwset", "aiapp", "exposure", "acard", "a2a", "mconf", "mlinks"])
gw_b = bbox(["gwenv", "gateway", "gwkids", "apikeys", "artifact", "deploy", "status", "prov", "lproxy",
             "mproxy", "mmap", "tmpl", "scopes", "endpoint", "budget", "busage", "cost", "prices", "gmodel"])
p_b = bbox(["cmcp", "cprov", "ctmpl", "cplan", "cmodel"])
MID_BOTTOM = max(p_b[3] + 70, gw_b[3]) + 70
area_boxes["agents"] = [LEFT_X0, area_boxes["tenancy"][3] + 22, LEFT_X1, ag_b[3] + 30]
area_boxes["providers"] = [LEFT_X0, area_boxes["agents"][3] + 22, LEFT_X1, MID_BOTTOM]
area_boxes["gateway"] = [GW_X0, area_boxes["tenancy"][1], GW_X1, MID_BOTTOM]
s_b = bbox(SECRET_CARDS)
area_boxes["secrets"] = [R_X0, s_b[1], R_X1, s_b[3] + 6]
e_b = bbox(["sub", "dest", "delivery", "subfilt", "destproj", "outbox"])
area_boxes["events"] = [R_X0, area_boxes["secrets"][3] + 22, R_X1, e_b[3]]
for k in ("audit", "usage"):
    cards[k].y = area_boxes["events"][3] + 22 + 58
a_b = bbox(["audit", "usage"])
area_boxes["audit"] = [R_X0, a_b[1], R_X1, a_b[3]]
for k in ("locks", "queues"):
    cards[k].y = area_boxes["audit"][3] + 22 + 58
i_b = bbox(["locks", "queues"])
area_boxes["internal"] = [R_X0, i_b[1], R_X1, i_b[3]]
for k in ("modules", "modev"):
    cards[k].y = area_boxes["internal"][3] + 22 + 58
cards["wlcred"].y = max(cards[k].y + cards[k].h for k in ("modules", "modev")) + 24
m_b = bbox(["modules", "modev", "wlcred"])
bottom = max(m_b[3], MID_BOTTOM)
area_boxes["modules"] = [R_X0, m_b[1], R_X1, bottom]
area_boxes["providers"][3] = area_boxes["gateway"][3] = bottom
MID_BOTTOM = bottom
HY = bottom + 22 + 58
for k in ("hsub", "hwhs", "hportal", "obsdel", "obsrep", "obskey"):
    cards[k].y = HY
cards["hpub"].y = HY + cards["hportal"].h + 44
OY = HY + max(cards[k].h for k in ("obsdel", "obsrep", "obskey")) + 44
for k in ("obseval", "obsmon", "obsjudge"):
    cards[k].y = OY
cards["obsplane"].y = OY + max(cards[k].h for k in ("obseval", "obsmon", "obsjudge")) + 44
h_b = bbox(["hsub", "hwhs", "hportal", "hpub", "obsdel", "obsrep", "obskey", "obseval", "obsmon", "obsjudge", "obsplane"])
area_boxes["hub"] = [LEFT_X0, h_b[1], 1700, h_b[3]]
area_boxes["obs"] = [1730, h_b[1], R_X1, h_b[3]]
SY = h_b[3] + 22 + 58
for k in ("sconn", "sscan", "sfind"):
    cards[k].y = SY
s_b = bbox(["sconn", "sscan", "sfind"])
area_boxes["shadow"] = [LEFT_X0, s_b[1], R_X1, s_b[3]]
DY = s_b[3] + 22 + 58
dh = max(c.h for c in cards.values() if c.area == "deferred")
for c in cards.values():
    if c.area == "deferred":
        c.y = DY
        c.h = dh
area_boxes["deferred"] = [LEFT_X0, DY - 58, R_X1, DY + dh + 30]
H = int(area_boxes["deferred"][3] + 30)

# ---------------------------------------------------------------- Arrows
arrows = []


def arrow(points, label=None, lpos=None, style="own", head=True):
    arrows.append((points, label, lpos, style, head))


c = cards
# tenancy
oy = c["org"].y + c["org"].h / 2
arrow([(c["org"].x, oy), (c["project"].x + c["project"].w, oy)], "has many",
      ((c["org"].x + c["project"].x + c["project"].w) / 2, oy - 8, "middle"), "ref")
ey0 = c["org"].y + 50
arrow([(c["org"].x + c["org"].w, ey0), (c["env"].x, ey0)], "has one",
      ((c["org"].x + c["org"].w + c["env"].x) / 2, ey0 - 8, "middle"), "ref")
ox = c["org"].x + c["org"].w / 2
gy = c["org"].y - 16
arrow([(ox, c["org"].y), (ox, gy), (c["gateway"].x + 60, gy), (c["gateway"].x + 60, c["gateway"].y)],
      "an organization has many gateways", (775, gy - 7, "middle"), "ref")
ey = c["env"].y + 40
arrow([(c["gwenv"].x, ey), (c["env"].x + c["env"].w, ey)], "attached to",
      ((c["gwenv"].x + c["env"].x + c["env"].w) / 2, ey - 8, "middle"), "ref")
gwy = c["gwenv"].y + 40
arrow([(c["gateway"].x, gwy), (c["gwenv"].x + c["gwenv"].w, gwy)], "has",
      ((c["gwenv"].x + c["gwenv"].w + c["gateway"].x) / 2, gwy - 8, "middle"), "own")
# project -> agent
px = c["project"].x + 210
arrow([(px, c["project"].y + c["project"].h), (px, c["agent"].y)], "has many agents",
      (px - 8, c["project"].y + c["project"].h + 30, "end"), "ref")
# agent -> model config -> bindings
arrow([c["agent"].bottom(), c["mconf"].top()], "has many",
      (c["agent"].x + c["agent"].w / 2 + 8, c["agent"].y + c["agent"].h + 32, "start"), "ref")
arrow([c["mconf"].bottom(), c["mlinks"].top()], "binds",
      (c["mconf"].x + c["mconf"].w / 2 + 8, c["mconf"].y + c["mconf"].h + 32, "start"), "own")
# agent bus
T1, T2 = 335, 620
BUS_TOP = c["agent"].y - 18
bus_end1 = c["gwset"].y + c["gwset"].h / 2
bus_end2 = c["a2a"].y + c["a2a"].h / 2
arrow([(c["agent"].x + c["agent"].w, c["agent"].y + 40), (T1, c["agent"].y + 40)], head=False)
arrow([(T1, BUS_TOP), (T1, bus_end1)], head=False)
arrow([(T1, BUS_TOP), (T2, BUS_TOP), (T2, bus_end2)], style="ref", head=False)
for k in ("labels", "identity", "gwset"):
    yy = c[k].y + c[k].h / 2
    arrow([(T1, yy), (c[k].x, yy)], style="ref" if k == "gwset" else "own")
for k in ("aiapp", "exposure", "acard", "a2a"):
    yy = c[k].y + c[k].h / 2
    arrow([(T2, yy), (c[k].x, yy)], style="ref")
# gateway -> kids
kids_y = c["gateway"].y + 50
arrow([(c["gateway"].x + c["gateway"].w, kids_y), (c["gwkids"].x, kids_y)], "has",
      ((c["gateway"].x + c["gateway"].w + c["gwkids"].x) / 2, kids_y - 8, "middle"), "own")
# gateway -> deployments
gx = c["gateway"].x + c["gateway"].w - 40
mid_y = max((c["gateway"].y + c["gateway"].h + c["deploy"].y) / 2, c["gwkids"].y + c["gwkids"].h + 16)
dxp = c["deploy"].x + c["deploy"].w / 2
arrow([(gx, c["gateway"].y + c["gateway"].h), (gx, mid_y), (dxp, mid_y), (dxp, c["deploy"].y)],
      "receives deployments", (dxp + 8, mid_y + (c["deploy"].y - mid_y) / 2 + 4, "start"), "ref")
# artifact -> deploy, status, api keys
ay = c["deploy"].y + 40
arrow([(c["artifact"].x + c["artifact"].w, ay), (c["deploy"].x, ay)], "has",
      ((c["artifact"].x + c["artifact"].w + c["deploy"].x) / 2, ay - 8, "middle"), "own")
sy = c["status"].y + 40
sx = c["artifact"].x + c["artifact"].w + 30
ay2 = c["artifact"].y + c["artifact"].h - 40
arrow([(c["artifact"].x + c["artifact"].w, ay2), (sx, ay2), (sx, sy), (c["status"].x, sy)])
ky = c["apikeys"].y + 40
arrow([(c["artifact"].x, ky), (c["apikeys"].x + c["apikeys"].w, ky)], "has",
      ((c["artifact"].x + c["apikeys"].x + c["apikeys"].w) / 2, ky - 8, "middle"), "own")
# typed bus -> artifact
TB = c["prov"].y - 34
acx = c["artifact"].x + c["artifact"].w / 2
art_bottom = c["artifact"].y + c["artifact"].h
for k in ("prov", "lproxy", "mproxy", "mmap"):
    kx = c[k].x + c[k].w / 2
    arrow([(kx, c[k].y), (kx, TB)], style="isa", head=False)
arrow([(c["prov"].x + c["prov"].w / 2, TB), (c["mmap"].x + c["mmap"].w / 2, TB)], style="isa", head=False)
arrow([(acx, TB), (acx, art_bottom)], "each is an artifact (same id), deleted with it",
      (acx - 10, TB - 10, "end"), "isa")
# lproxy -> prov
ly = c["lproxy"].y + c["lproxy"].h - 40
arrow([(c["lproxy"].x, ly), (c["prov"].x + c["prov"].w, ly)], style="ref")
# core provider -> template
tx = c["cprov"].x + c["cprov"].w / 2
arrow([(tx, c["cprov"].y + c["cprov"].h), (tx, c["ctmpl"].y)], "built from (by handle)",
      (tx + 8, (c["cprov"].y + c["cprov"].h + c["ctmpl"].y) / 2 + 4, "start"), "ref")
# mmap -> mproxy
my = c["mmap"].y + c["mmap"].h - 30
arrow([(c["mmap"].x, my), (c["mproxy"].x + c["mproxy"].w, my)], style="ref")
# mproxy -> scopes / endpoint
sxx = c["mproxy"].x + 70
arrow([(sxx, c["mproxy"].y + c["mproxy"].h), (sxx, c["scopes"].y)], "has",
      (sxx + 8, (c["mproxy"].y + c["mproxy"].h + c["scopes"].y) / 2 + 4, "start"), "own")
exx = c["mproxy"].x + c["mproxy"].w - 30
emid = c["scopes"].y - 22
enx = c["endpoint"].x + 60
arrow([(exx, c["mproxy"].y + c["mproxy"].h), (exx, emid), (enx, emid), (enx, c["endpoint"].y)])
# budget -> usage
bux = c["budget"].x + 70
arrow([(bux, c["budget"].y + c["budget"].h), (bux, c["busage"].y)], "has",
      (bux + 8, (c["budget"].y + c["budget"].h + c["busage"].y) / 2 + 4, "start"), "own")
# config bindings -> proxies (bottom route)
R1 = MID_BOTTOM - 46
R2 = MID_BOTTOM - 24
m = c["mlinks"]
lpx = c["lproxy"].x + 40
arrow([(m.x + 90, m.y + m.h), (m.x + 90, R1), (lpx, R1), (lpx, c["lproxy"].y + c["lproxy"].h)],
      "an LLM config uses an LLM proxy", (650, R1 - 7, "middle"), "ref")
gapx = (c["lproxy"].x + c["lproxy"].w + c["mproxy"].x) / 2
mpy = c["mproxy"].y + c["mproxy"].h - 26
arrow([(m.x + 160, m.y + m.h), (m.x + 160, R2), (gapx, R2), (gapx, mpy), (c["mproxy"].x, mpy)],
      "an MCP config uses an MCP proxy", (650, R2 + 15, "middle"), "ref")
# events (routed above the cards so labels have room)
for a_, b_, lab, st, off in (("sub", "dest", "sends to; in-use can't be deleted", "ref", 30),
                             ("dest", "delivery", "keeps delivery history", "own", 30)):
    x1 = c[a_].x + c[a_].w - 60
    x2 = c[b_].x + 60
    yt = c[a_].y - off
    arrow([(x1, c[a_].y), (x1, yt), (x2, yt), (x2, c[b_].y)], lab, ((x1 + x2) / 2, yt - 8, "middle"), st)
for a_, b_, lab in (("sub", "subfilt", "filtered by"), ("dest", "destproj", "limited to")):
    xx = c[a_].x + 50
    arrow([(xx, c[a_].y + c[a_].h), (xx, c[b_].y)], lab,
          (xx + 8, (c[a_].y + c[a_].h + c[b_].y) / 2 + 4, "start"), "own")
ox_ = c["outbox"].x + 50
arrow([(ox_, c["outbox"].y), (ox_, c["delivery"].y + c["delivery"].h)], "becomes",
      (ox_ + 8, (c["delivery"].y + c["delivery"].h + c["outbox"].y) / 2 + 4, "start"), "flow")

# AI Hub: a portal's listings
px = c["hportal"].x + 50
arrow([(px, c["hportal"].y + c["hportal"].h), (px, c["hpub"].y)], "lists",
      (px + 8, (c["hportal"].y + c["hportal"].h + c["hpub"].y) / 2 + 4, "start"), "ref")

# Agent Discovery: a found agent is on a connection, and a scan sees found agents
fy = c["sfind"].y + 50
arrow([(c["sfind"].x, fy), (c["sscan"].x + c["sscan"].w, fy)], "seen by",
      ((c["sfind"].x + c["sscan"].x + c["sscan"].w) / 2, fy - 8, "middle"), "ref")
sy_ = c["sconn"].y + c["sconn"].h + 24
fx_, cx_ = c["sfind"].x + 60, c["sconn"].x + 60
arrow([(fx_, c["sfind"].y + c["sfind"].h), (fx_, sy_), (cx_, sy_), (cx_, c["sconn"].y + c["sconn"].h)], "found in",
      ((fx_ + cx_) / 2, sy_ - 6, "middle"), "own")

# Observability: a monitor names evaluators
ey = c["obsmon"].y + 50
arrow([(c["obsmon"].x, ey), (c["obseval"].x + c["obseval"].w, ey)], "uses",
      ((c["obsmon"].x + c["obseval"].x + c["obseval"].w) / 2, ey - 8, "middle"), "ref")

# OAuth2 key -> its identity provider
ky = c["okey"].y + 60
arrow([(c["okey"].x, ky), (c["idp"].x + c["idp"].w, ky)], "on",
      ((c["okey"].x + c["idp"].x + c["idp"].w) / 2, ky - 8, "middle"), "ref")

# AI Hub: a subscription is on the core's plan (plan_id, no FK)
sx_, px_ = c["hsub"].x + c["hsub"].w - 50, c["cplan"].x + 50
my_ = c["cplan"].y + c["cplan"].h + 24
arrow([(sx_, c["hsub"].y), (sx_, my_), (px_, my_), (px_, c["cplan"].y + c["cplan"].h)], "on",
      (px_ + 8, my_ - 6, "start"), "ref")

# ---------------------------------------------------------------- Render
STYLE = {
    "own": dict(dash="", color="#334155", marker="arrow"),
    "ref": dict(dash="6 4", color="#64748b", marker="arrowg"),
    "isa": dict(dash="", color="#7c3aed", marker="arrowp"),
    "flow": dict(dash="2 4", color="#0891b2", marker="arrowc"),
}


def path_d(points):
    return "M " + " L ".join(f"{x:.1f} {y:.1f}" for x, y in points)


def render_svg(viewbox=None, width=None):
    vb = viewbox or (0, 0, W, H)
    out = [f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{vb[0]} {vb[1]} {vb[2]} {vb[3]}" '
           f'width="{width or "100%"}" role="img" aria-labelledby="dtitle ddesc">']
    out.append('<title id="dtitle">ACP data model</title>')
    out.append('<desc id="ddesc">Main tables of ACP grouped into tenancy, agents, LLM providers and MCP servers, AI gateway, secrets, '
               'events, audit, internals, and the AI Hub and observability modules, with labelled relationships.</desc>')
    out.append("""<defs>
<filter id="shadow" x="-5%" y="-5%" width="110%" height="115%"><feDropShadow dx="0" dy="1" stdDeviation="1.4" flood-color="#0f172a" flood-opacity="0.10"/></filter>
<marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="#334155"/></marker>
<marker id="arrowg" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="#64748b"/></marker>
<marker id="arrowp" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="9" markerHeight="9" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="#ffffff" stroke="#7c3aed" stroke-width="1.5"/></marker>
<marker id="arrowc" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="#0891b2"/></marker>
</defs>""")
    out.append(f'<rect x="0" y="0" width="{W}" height="{H}" fill="#ffffff"/>')
    out.append('<text x="30" y="52" class="title">ACP data model</text>')
    out.append('<text x="32" y="80" class="subtitle">ACP without OpenChoreo. One database holds '
               'everything the control plane manages; environments exist but stay hidden.</text>')
    # legend
    lx, ly0 = 1560, 14
    out.append(f'<rect x="{lx}" y="{ly0}" width="1290" height="112" rx="8" fill="#f8fafc" stroke="#cbd5e1"/>')
    out.append(f'<text x="{lx + 14}" y="{ly0 + 22}" class="legtitle">Legend</text>')
    items = [
        ("own", "owns: child is deleted with its parent (cascade)"),
        ("ref", "refers to: no cascade; delete is blocked or done by the service"),
        ("isa", "is a: typed row shares its artifact's id"),
        ("flow", "a worker turns one into the other"),
    ]
    for i, (st, txt) in enumerate(items):
        col_x = lx + 14 + (i % 2) * 400
        yy = ly0 + 50 + (i // 2) * 28
        s = STYLE[st]
        dash = f' stroke-dasharray="{s["dash"]}"' if s["dash"] else ""
        out.append(f'<path d="M {col_x} {yy - 4} L {col_x + 44} {yy - 4}" stroke="{s["color"]}" stroke-width="1.8" '
                   f'fill="none"{dash} marker-end="url(#{s["marker"]})"/>')
        out.append(f'<text x="{col_x + 54}" y="{yy}" class="legtext">{esc(txt)}</text>')
    chip_x = lx + 830
    for i, (key, desc) in enumerate([("env", "one row per environment; in ACP always the hidden default"),
                                     ("secret", "credential lives in Secrets, not in this row"),
                                     ("queue", "workers claim rows with a lease"),
                                     ("gwmod", "belongs to the gateway module (mod_ai_gateway_ table)")]):
        label, bg, fg = CHIPS[key]
        yy = ly0 + 10 + i * 22
        cw = len(label) * 6.1 + 16
        out.append(f'<rect x="{chip_x}" y="{yy}" width="{cw:.0f}" height="18" rx="9" fill="{bg}"/>')
        out.append(f'<text x="{chip_x + cw / 2:.0f}" y="{yy + 13}" class="chip" fill="{fg}" text-anchor="middle">{esc(label)}</text>')
        out.append(f'<text x="{chip_x + 118}" y="{yy + 13}" class="legtext">{esc(desc)}</text>')
    yy = ly0 + 50 + 2 * 28 - 12
    out.append(f'<rect x="{lx + 14}" y="{yy}" width="44" height="16" rx="4" fill="#ffffff" stroke="#94a3b8" stroke-dasharray="5 4"/>')
    out.append(f'<text x="{lx + 68}" y="{yy + 12}" class="legtext">dashed card: hidden, deferred, or outside this database</text>')
    # areas
    for key, box in area_boxes.items():
        a = AREAS[key]
        x0, y0, x1, y1 = box
        dash = ' stroke-dasharray="8 6"' if key == "deferred" else ""
        out.append(f'<rect x="{x0}" y="{y0}" width="{x1 - x0}" height="{y1 - y0}" rx="14" fill="{a["fill"]}" '
                   f'stroke="{a["color"]}" stroke-opacity="0.45" stroke-width="1.5"{dash}/>')
        out.append(f'<text x="{x0 + 18}" y="{y0 + 30}" class="aname" fill="{a["color"]}">{esc(a["name"].upper())}</text>')
    tb = area_boxes["tenancy"]
    tnotes = ["With file sign-in, core creates the trial org's default environment at startup;",
              "the gateway module seeds the bundled gateway and its token."]
    for i, ln in enumerate(tnotes):
        out.append(f'<text x="{tb[0] + 290}" y="{tb[3] - 40 + i * 18}" class="anote">{esc(ln)}</text>')
    gb = area_boxes["gateway"]
    for i, ln in enumerate(["config.yaml turns the gateway module on by default; acp-core lacks it.",
                            "Its tables are named mod_ai_gateway_<table>."]):
        out.append(f'<text x="{gb[0] + 30}" y="{cards["apikeys"].y - 110 + i * 18}" class="anote">{esc(ln)}</text>')
    mb = area_boxes["modules"]
    out.append(f'<text x="{mb[0] + 180}" y="{mb[1] + 30}" class="anote">Core tables; module-owned tables are mod_&lt;module&gt;_&lt;table&gt;.</text>')
    notes = [(cards["hportal"], area_boxes["hub"], ["Its tables are named mod_ai_hub_<table>.",
                                                 "Subscription keys and webhook secret",
                                                 "values are in Secrets, by path."])]
    for last, box, lines in notes:
        for i, ln in enumerate(lines):
            out.append(f'<text x="{last.x + last.w + 40}" y="{box[1] + 90 + i * 18}" class="anote">{esc(ln)}</text>')
    sb = area_boxes["shadow"]
    for i, ln in enumerate(["Its tables are named mod_shadow_ai_discovery_<table>.",
                            "Connection credentials are in Secrets (connections/<id>/secret).",
                            "Found agents name core agents by id, with no foreign key into the core."]):
        out.append(f'<text x="{cards["sfind"].x + cards["sfind"].w + 60}" y="{sb[1] + 90 + i * 18}" class="anote">{esc(ln)}</text>')
    ob = area_boxes["obs"]
    out.append(f'<text x="{ob[0] + 370}" y="{ob[1] + 30}" class="anote">Its tables are named mod_observability_&lt;table&gt;. Spans and scores are in the trace store, outside this database.</text>')
    ab = area_boxes["audit"]
    out.append(f'<text x="{ab[0] + 380}" y="{ab[1] + 30}" class="anote">No foreign keys: rows outlive what they describe.</text>')
    sc = cards["secret"]
    notes = ["Referenced by secret_id from event",
             "destinations, LLM providers and MCP servers",
             "(owner kind llm_provider, mcp_server). Modules",
             "keep theirs by path (the AI Gateway's LLM",
             "proxies and A2A proxies, owner kind",
             "mod:ai-gateway), deleted with the owning row.",
             "",
             "Production can keep values in an external",
             "vault instead (provider + external_ref)."]
    for i, ln in enumerate(notes):
        out.append(f'<text x="{sc.x + sc.w + 30}" y="{sc.y + 24 + i * 19}" class="anote2">{esc(ln)}</text>')
    out.append(f'<text x="{T1 + 12}" y="{BUS_TOP - 8}" class="alabel">labels and identity go with the agent; dashed gateway rows go when the gateway tears the agent down</text>')
    for pts, label, lpos, style, head in arrows:
        s = STYLE[style]
        dash = f' stroke-dasharray="{s["dash"]}"' if s["dash"] else ""
        mk = f' marker-end="url(#{s["marker"]})"' if head else ""
        out.append(f'<path d="{path_d(pts)}" fill="none" stroke="{s["color"]}" stroke-width="1.7"{dash}{mk}/>')
    for pts, label, lpos, style, head in arrows:
        if label and lpos:
            x, y, anc = lpos
            out.append(f'<text x="{x:.1f}" y="{y:.1f}" text-anchor="{anc}" class="alabel">{esc(label)}</text>')
    for cd in cards.values():
        out.append(cd.svg())
    out.append("</svg>")
    return "\n".join(out)


CSS = """
:root { color-scheme: light; }
html, body { margin: 0; background: #ffffff; }
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; }
svg { display: block; height: auto; }
svg text { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; }
.title { font-size: 30px; font-weight: 700; fill: #0f172a; }
.subtitle { font-size: 15px; fill: #475569; }
.aname { font-size: 13px; font-weight: 700; letter-spacing: 0.08em; }
.anote { font-size: 12.5px; fill: #475569; font-style: italic; }
.anote2 { font-size: 13px; fill: #7f1d1d; }
.ctitle { font-size: 15px; font-weight: 700; }
svg .ctable { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; fill: #64748b; }
.cpurpose { font-size: 12.5px; }
.crel { font-size: 11.5px; font-style: italic; }
.fkey { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; fill: #1e293b; }
.fnote { font-size: 11.5px; fill: #64748b; }
.chip { font-size: 10.5px; font-weight: 600; }
.badge { font-size: 10.5px; font-weight: 700; fill: #ffffff; letter-spacing: 0.06em; }
.alabel { font-size: 11.5px; fill: #334155; font-weight: 600; paint-order: stroke; stroke: #ffffff; stroke-width: 4px; stroke-linejoin: round; }
.legtitle { font-size: 13px; font-weight: 700; fill: #0f172a; }
.legtext { font-size: 12px; fill: #334155; }
"""


def page(svg, title="ACP data model"):
    return f"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{title}</title>
<style>{CSS}</style>
</head>
<body>
{svg}
</body>
</html>
"""


with open(OUT, "w") as f:
    f.write(page(render_svg()))
print(f"{W}x{H}")

if CROPS:
    os.makedirs(CROPS, exist_ok=True)
    hw = W // 2
    hh = (H + 1) // 2
    for i, (x, y) in enumerate([(0, 0), (hw, 0), (0, hh), (hw, hh)]):
        with open(os.path.join(CROPS, f"crop{i}.html"), "w") as f:
            f.write(page(render_svg((x, y, hw, hh), width=hw)))
    print(f"crop {hw}x{hh}")
