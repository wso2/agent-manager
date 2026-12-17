#!/usr/bin/env python3
"""Generate the AMP 2.x architecture diagram as draw.io XML and an HTML render.

Usage: python3 architecture_gen.py <out_dir>
Logos are base64 SVGs in logos.json next to this script.
"""
import base64
import json
import os
import html
import re
import sys

OUT_DIR = sys.argv[1]
IMG = json.load(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "logos.json")))

STACK_ICON = base64.b64encode(b'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="#1D63ED" stroke-width="1.8"><rect x="3" y="13" width="5" height="5"/><rect x="9.5" y="13" width="5" height="5"/><rect x="16" y="13" width="5" height="5"/><rect x="6.2" y="6.5" width="5" height="5"/><rect x="12.8" y="6.5" width="5" height="5"/></g></svg>''').decode()
DB_ICON = base64.b64encode(b'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="#336791" stroke-width="2"><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/></g></svg>''').decode()

W, H = 2330, 1486
FONT = "Helvetica"
cells = []   # (kind, dict)

def box(id, x, y, w, h, stroke, fill="#FFFFFF", arc=3, sw=1.5, dashed=False, dash="6 4"):
    cells.append(("box", dict(id=id, x=x, y=y, w=w, h=h, stroke=stroke, fill=fill, arc=arc, sw=sw, dashed=dashed, dash=dash)))

def text(id, x, y, w, h, value, size=11.5, color="#475569", bold=False, italic=False, align="left", valign="top", fill=None):
    cells.append(("text", dict(id=id, x=x, y=y, w=w, h=h, value=value, size=size, color=color, bold=bold, italic=italic, align=align, valign=valign, fill=fill)))

def image(id, x, y, w, h, b64):
    cells.append(("image", dict(id=id, x=x, y=y, w=w, h=h, b64=b64)))

def pill(id, x, y, w, label, fill="#334155", h=18):
    cells.append(("pill", dict(id=id, x=x, y=y, w=w, h=h, label=label, fill=fill)))

def sub(id, x, y, w, h, value, stroke, fill, color="#0f172a", dashed=False):
    cells.append(("sub", dict(id=id, x=x, y=y, w=w, h=h, value=value, stroke=stroke, fill=fill, color=color, dashed=dashed)))

GEOM = {}
def reg(id, x, y, w, h):
    GEOM[id] = (x, y, w, h)

def edge(id, pts, color, src=None, tgt=None, dashed=False, start=False):
    cells.append(("edge", dict(id=id, pts=pts, color=color, src=src, tgt=tgt, dashed=dashed, start=start)))

def label(id, x, y, w, value, color, align="left", fill=None, h=16):
    text(id, x, y, w, h, value, size=11, color=color, bold=True, align=align, valign="middle", fill=fill)

def comp(id, x, y, w, h, stroke, title, body, logos=(), prod=None, prod_color=None, title_size=14, body_h=None, logo_size=26):
    """A component card in the reference style: logo(s), bold title, optional product line, body."""
    box(id, x, y, w, h, stroke)
    reg(id, x, y, w, h)
    lx = x + 18
    for i, b in enumerate(logos):
        image(f"{id}_logo{i}", lx, y + 16, logo_size, logo_size, b)
        lx += logo_size + 8
    tx = lx + (4 if logos else 0)
    text(f"{id}_title", tx, y + 14, x + w - 10 - tx, 30, title, size=title_size, color="#0f172a", bold=True, valign="middle")
    by = y + 50
    if prod:
        text(f"{id}_prod", x + 18, by, w - 36, 16, prod, size=11, color=prod_color, bold=True)
        by += 20
    text(f"{id}_body", x + 18, by, w - 36, (y + h - 10) - by, body)

GREEN, RED, INDIGO, ORANGE, BLUE, REDIS, SLATE, GREY = "#059669", "#e11d48", "#4f46e5", "#d97706", "#336791", "#D82C20", "#334155", "#94a3b8"

# ---------------------------------------------------------------- header
image("hdr_logo", 40, 24, 260, 36, IMG["hdr_logo"])
text("hdr_title", 320, 24, 900, 36, "AMP 2.x · Architecture (development preview)", size=22, color="#0f172a", bold=True, valign="middle")
image("hdr_brand", 2096, 25, 194, 36, IMG["hdr_brand"])

# ---------------------------------------------------------------- actors
def actor(id, x, w, title, subtitle, logos=()):
    box(id, x, 110, w, 80, "#94a3b8", arc=6)
    reg(id, x, 110, w, 80)
    lx = x + 14
    for i, b in enumerate(logos):
        image(f"{id}_logo{i}", lx, 124, 22, 22, b)
        lx += 30
    text(f"{id}_t", lx + (6 if logos else 0), 122, x + w - 4 - lx - (6 if logos else 0), 26, title, size=14, color="#0f172a", bold=True, valign="middle")
    text(f"{id}_s", x + 14, 160, w - 28, 18, subtitle)

actor("a_team", 300, 720, "Platform teams &amp; developers", "Console · CLI · AI coding assistants (MCP)")
actor("a_llm", 1040, 260, "LLMs &amp; MCP", "model providers · MCP servers", logos=[IMG[f"a_llm_logo{i}"] for i in range(4)])
actor("a_cons", 1320, 220, "Agent consumers", "apps, users, other agents")
actor("a_ext", 1560, 480, "Your agents (hosted elsewhere)", "any cloud, on-prem or SaaS · registered in AMP as external agents")

# ---------------------------------------------------------------- stack + ports
box("cluster", 260, 230, 1800, 990, "#1D63ED", fill="none", arc=1, sw=2, dashed=True, dash="10 6")
image("cl_logo", 940, 242, 24, 24, STACK_ICON)
text("cl_lbl", 972, 244, 420, 20, "Docker Compose stack (docker compose up)", size=14, color="#1D63ED", valign="middle")

PILLS = (
    ("lb_cp", 330, 600, "PORTS · console + API + MCP :9000 · internal :9243 · ThunderID :8080", SLATE),
    ("egress", 1395, 90, "EGRESS", "#7f1d1d"),
    ("lb_dp", 1510, 260, "PORT :19080 · AI Gateway runtime", SLATE),
    ("lb_obs", 1790, 240, "PORTS · 127.0.0.1 · OTLP :4318 · traces :9098", SLATE),
)
for pid, x, w, lbl, fill in PILLS:
    pill(pid, x, 221, w, lbl, fill=fill)
    reg(pid, x, 221, w, 18)

# ---------------------------------------------------------------- control plane
box("cp", 280, 290, 1060, 756, GREEN, fill="#F2FBF7", arc=2)
text("cp_lbl", 300, 298, 820, 20, "CONTROL PLANE", size=13, color=GREEN, bold=True, valign="middle")

comp("amapi", 300, 330, 1020, 522, GREEN, "Agent Manager (amp-api)",
     "", logos=[IMG["amapi_logo0"]],
     prod="one image, two distributions · amp = core + ai-gateway, ai-hub, observability and shadow-ai-discovery · amp-core = core only",
     prod_color=GREEN)
sub("console", 318, 404, 190, 150,
    "<b>Embedded console</b><br/>served on :9000 with the API<br/><br/>"
    "owns its pages and reads the modules that are on from GET /api/v1/config (config.modules)<br/><br/>"
    "a module that is off keeps its pages locked",
    GREEN, "#F2FBF7")
reg("console", 318, 404, 190, 150)
sub("core", 520, 404, 290, 234,
    "<b>Core</b><br/>one REST API under /api/v1, from one OpenAPI spec, and an MCP server<br/><br/>"
    "projects, external agents and their tokens, per org (from the token)<br/>"
    "LLM providers, LLM provider templates, MCP servers and subscription plans<br/>"
    "RBAC, audit log, events, secrets<br/>"
    "a module's operations answer <b>501 module_disabled</b> while the module is off<br/>"
    "<i>provides identity.directory/v1 (the platform ThunderID) · uses subscription.plan-offers/v1, "
    "subscription.plan-subscriptions/v1</i><br/>"
    "at start on SQLite: migrates the database (one runner); with file sign-in, sets up the trial org",
    GREEN, "#F2FBF7")
reg("core", 520, 404, 290, 234)
sub("modhost", 870, 404, 432, 432,
    "<b>Modules</b> · chosen at boot: amp.yaml's modules list (in Compose, "
    "COMPOSE_PROFILES in .env decides); each module starts once<br/>"
    "reach the core only through modkit: rt.Core() (CoreAPI, ReadCredential) · rt.Secrets · "
    "delete hooks (Validate, Finalize) · events · typed capabilities",
    GREEN, "#F2FBF7")
reg("modhost", 870, 404, 432, 432)
MODS = (
    ("mod_gw", 476, "<b>ai-gateway</b> · on by default<br/>"
     "gateways, LLM and MCP proxies, A2A, agent API keys and identities, the list of gateway keys for spans; keeps each LLM provider's "
     "gateway configuration; its MCP proxies front the core's MCP servers<br/>"
     "<i>provides subscription.plan-offers/v1 · uses subscription.plans/v1, identity.directory/v1, "
     "observability.gateway-keys/v1</i>"),
    ("mod_hub", 588, "<b>ai-hub</b> · on when COMPOSE_PROFILES names it<br/>"
     "developer portal subscriptions and webhook secrets; copies portal plans into the core<br/>"
     "<i>provides subscription.plans/v1, subscription.plan-subscriptions/v1</i>"),
    ("mod_obs", 672, "<b>observability</b> · on when COMPOSE_PROFILES names it<br/>"
     "tells agents where to send spans and read traces; owns the evaluation settings; sends them, "
     "key requests, gateway key cancels and deletes to the data plane<br/>"
     "<i>provides observability.{span,gateway}-keys/v1 · never opens the trace store</i>"),
    ("mod_shadow", 756, "<b>shadow-ai-discovery</b> · on when COMPOSE_PROFILES names it<br/>"
     "finds agents run outside Agent Manager in AI platforms and GitHub repositories and onboards them as "
     "external agents; an admin runs the source code scan with the <b>amp-agent-discovery-scanner</b> image"),
)
for mid, my, mval in MODS:
    mh = 104 if mid == "mod_gw" else 68 if mid == "mod_shadow" else 76
    sub(mid, 882, my, 408, mh, mval, INDIGO, "#F5F5FF")
    reg(mid, 882, my, 408, mh)

comp("thunder", 300, 896, 1020, 130, RED, "ThunderID",
     "<b>For people and services:</b> single sign-on (console, CLI, MCP); users, roles and groups<br/>"
     "<b>For agents:</b> an agent ID and OAuth client per external agent, created by Agent Manager<br/>"
     "the only identity provider",
     logos=[IMG["thunder_logo0"]], logo_size=22,
     prod="one per install · thunder serves :8080; thunder-setup renders its own configuration and applies Agent Manager's bootstrap resources",
     prod_color=RED)

# ---------------------------------------------------------------- data plane
box("dp", 1380, 290, 620, 240, INDIGO, fill="#F5F5FF", arc=2)
text("dp_lbl", 1780, 298, 200, 20, "DATA PLANE", size=13, color=INDIGO, bold=True, align="right", valign="middle")
comp("gw", 1400, 330, 580, 180, INDIGO, "AI Gateway",
     "• inbound: entry point for agent endpoints; checks API keys and OAuth tokens<br/>"
     "• outbound: LLM and MCP proxies, guardrails, token and cost limits<br/>"
     "• gateway-controller connects to amp-api's internal port (:9243) with the registration token "
     "and receives its APIs over a WebSocket<br/>"
     "• gateway-runtime (Envoy) serves the traffic on :19080<br/>"
     "• with observability on, gateway-runtime reads gateway-runtime.toml (tracing on) and sends each LLM call's "
     "span, with the gateway key amp-api writes, to the collector",
     logos=[IMG["gw_logo0"]],
     prod="the ai-gateway module registers the default gateway at startup · more per org",
     prod_color=INDIGO)

# ---------------------------------------------------------------- observability data plane
box("obs", 1380, 590, 620, 456, ORANGE, fill="#FFFBF2", arc=2, dashed=True)
text("obs_lbl", 1400, 598, 580, 20, "OBSERVABILITY DATA PLANE", size=13, color=ORANGE, bold=True, valign="middle")
text("obs_sub", 1400, 620, 580, 18,
     "profile observability (COMPOSE_PROFILES) · also turns the module on · settings in observability.yaml", size=11)
sub("o_query", 1400, 650, 280, 120,
    "<b>observability-query</b> · :9098<br/>serves traces to signed-in users' tokens (the console reads here), "
    "with the AI Gateway's spans joined in by trace ID; "
    "signs span and gateway keys and serves their public keys at /keys; "
    "keeps a WebSocket to amp-api's internal port: told which keys to sign or cancel and whose spans to delete, reports the store's health",
    ORANGE, "#FFFFFF")
reg("o_query", 1400, 650, 280, 120)
sub("o_coll", 1700, 650, 280, 120,
    "<b>otel-collector</b> · :4318 OTLP/HTTP<br/>checks each span key against observability-query's keys URL, "
    "then writes the spans<br/><br/>"
    ":4319 OTLP/gRPC, internal: takes only gateway keys, checked against the same keys URL",
    ORANGE, "#FFFFFF")
reg("o_coll", 1700, 650, 280, 120)
comp("o_ch", 1400, 800, 580, 74, BLUE, "ClickHouse · trace store",
     "", logos=[DB_ICON], logo_size=22, title_size=13)
text("o_ch_t", 1640, 808, 330, 60,
     "bundled (BUNDLED_CLICKHOUSE=0 for your own); "
     "only on internal networks, never reached by amp-api", size=11, valign="middle")
reg("o_ch", 1400, 800, 580, 74)
text("obs_helpers", 1400, 886, 580, 76,
     "<b>observability-init</b> writes each reader's files · <b>observability-migrate</b> applies the trace store's schema · "
     "once amp-api is healthy, <b>observability-credential</b> mints observability-query's workload "
     "credential; observability-query makes its signing key on a first start, and with file sign-in "
     "fetches amp-api's public keys every 5 minutes · it schedules and serves monitor runs from "
     "<b>its own database</b> (SQLite in the observability-data volume, or your PostgreSQL) · "
     "with docker-compose.evaluation.yml, <b>evaluation-runner</b> asks its runner port for runs to score, "
     "and observability-query keeps each score in ClickHouse beside the spans",
     size=11)

# ---------------------------------------------------------------- startup order
box("boot", 280, 1076, 1720, 196, SLATE, fill="#F8FAFC", arc=2)
text("boot_lbl", 300, 1084, 1680, 20,
     "STARTUP ORDER · docker-compose.yml · each service waits for the one before it · who renders what",
     size=13, color=SLATE, bold=True, valign="middle")

def chip(id, x, y, w, h, value):
    sub(id, x, y, w, h, value, SLATE, "#FFFFFF")
    reg(id, x, y, w, h)

chip("s_init", 300, 1116, 260, 140,
     "<b>amp-init</b> · one-shot, <i>amp init</i><br/>generates the secrets nothing sets; from amp.yaml, writes "
     "Agent Manager's ThunderID bootstrap resources, the file sign-in users and the AI Gateway's registration token")
chip("s_tsetup", 600, 1116, 260, 66,
     "<b>thunder-setup</b> · one-shot<br/>renders ThunderID's own configuration and applies the bootstrap")
chip("s_gwcfg", 600, 1190, 260, 66,
     "<b>gateway-config</b> · one-shot<br/>renders the gateway's two settings files, keys and certificate, with the token")
chip("s_thunder", 900, 1116, 230, 66, "<b>thunder</b><br/>ThunderID, :8080")
chip("s_api", 1170, 1116, 230, 66, "<b>amp-api</b><br/>API, console and modules; registers the default gateway")
chip("s_ctl", 1440, 1116, 250, 66, "<b>gateway-controller</b><br/>connects with the registration token")
chip("s_rt", 1730, 1116, 250, 66, "<b>gateway-runtime</b><br/>Envoy, :19080")

# ---------------------------------------------------------------- backing services
def backing(id, x, y, w, h):
    box(id, x, y, w, h, "#94a3b8", fill="#F8FAFC", dashed=True)
    text(f"{id}_lbl", x + 14, y + 8, w - 28, 16, "BACKING SERVICES", size=12, color="#64748b", bold=True, valign="middle")

backing("bk_left", 40, 290, 200, 756)
comp("sqldb", 54, 340, 172, 240, BLUE, "SQL database",
     "core tables, module tables (mod_&lt;name&gt;_*), schema_migrations, audit log, secrets (incl. module secrets via rt.Secrets) sealed with ENCRYPTION_KEY<br/>"
     "<i>SQLite by default, or your own PostgreSQL</i>",
     logos=[DB_ICON], logo_size=22, title_size=13)
comp("thdb", 54, 866, 172, 160, BLUE, "ThunderID data",
     "users, agent identities and OAuth clients<br/>ThunderID's own database, separate from Agent Manager's",
     logos=[DB_ICON], logo_size=22, title_size=13)


# ---------------------------------------------------------------- flows
# external entry
edge("f_team_lb1", [(420, 190), (420, 221)], GREEN, "a_team", "lb_cp")
edge("f_lb_console", [(420, 239), (420, 330)], GREEN, "lb_cp", "amapi")
label("l_manage", 428, 270, 80, "console", GREEN)
edge("f_team_lb2", [(700, 190), (700, 221)], GREEN, "a_team", "lb_cp")
edge("f_lb_api", [(700, 239), (700, 330)], GREEN, "lb_cp", "amapi")
label("l_api", 708, 270, 90, "API · MCP", GREEN)

edge("f_cons_lb", [(1525, 190), (1525, 221)], INDIGO, "a_cons", "lb_dp")
edge("f_lb_gw1", [(1525, 239), (1525, 330)], INDIGO, "lb_dp", "gw")
label("l_invoke", 1533, 270, 110, "invoke agents", INDIGO)
edge("f_ext_lb", [(1700, 190), (1700, 221)], INDIGO, "a_ext", "lb_dp")
edge("f_lb_gw2", [(1700, 239), (1700, 330)], INDIGO, "lb_dp", "gw")
label("l_ext", 1708, 270, 124, "LLM &amp; MCP calls", INDIGO)

edge("f_gw_eg", [(1440, 330), (1440, 239)], INDIGO, "gw", "egress")
edge("f_eg_llm", [(1410, 221), (1410, 205), (1250, 205), (1250, 190)], INDIGO, "egress", "a_llm")
edge("f_eg_ag", [(1470, 221), (1470, 205), (1590, 205), (1590, 190)], INDIGO, "egress", "a_ext")
label("l_llm", 1344, 256, 90, "LLM, MCP,<br/>to agents", INDIGO, align="right", h=28)

edge("f_ext_obs", [(2020, 190), (2020, 221)], ORANGE, "a_ext", "lb_obs")
edge("f_obs_coll", [(2020, 239), (2020, 710), (1980, 710)], ORANGE, "lb_obs", "o_coll")
label("l_spans", 1880, 256, 132, "spans (OTLP)", ORANGE, align="right")
edge("f_gw_coll", [(1930, 510), (1930, 650)], ORANGE, "gw", "o_coll")
label("l_gwspans", 1814, 546, 108, "gateway spans<br/>internal :4319", ORANGE, align="right", h=28)

# control plane
edge("f_core_mod", [(810, 560), (870, 560)], GREEN, "core", "modhost")
edge("f_mod_core", [(870, 584), (810, 584)], GREEN, "modhost", "core")
label("l_modkit", 812, 536, 56, "modkit", GREEN, align="center", fill="#F2FBF7", h=16)
edge("f_gw_api", [(1400, 450), (1320, 450)], GREEN, "gw", "amapi")
label("l_gwcfg", 1322, 410, 76, "internal<br/>:9243", GREEN, align="center", fill="#FFFFFF", h=30)
edge("f_q_api", [(1400, 700), (1320, 700)], GREEN, "o_query", "amapi")
label("l_qapi", 1322, 660, 76, "internal<br/>:9243", GREEN, align="center", fill="#FFFFFF", h=30)
edge("f_sso", [(420, 852), (420, 896)], RED, "amapi", "thunder", dashed=True)
label("l_sso", 428, 866, 100, "single sign-on", RED)
edge("f_api_th", [(660, 852), (660, 896)], RED, "amapi", "thunder", dashed=True)
label("l_ids", 668, 866, 160, "creates agent identities", RED)
edge("f_api_db", [(300, 460), (226, 460)], BLUE, "amapi", "sqldb")
label("l_data", 226, 426, 34, "read<br/>write", BLUE, align="center", fill="#FFFFFF", h=28)
edge("f_th_db", [(300, 956), (226, 956)], BLUE, "thunder", "thdb")
edge("f_q_ch", [(1540, 770), (1540, 800)], BLUE, "o_query", "o_ch")
edge("f_c_ch", [(1840, 770), (1840, 800)], BLUE, "o_coll", "o_ch")

# startup order
edge("b_init_ts", [(560, 1149), (600, 1149)], SLATE, "s_init", "s_tsetup")
edge("b_init_gc", [(560, 1223), (600, 1223)], SLATE, "s_init", "s_gwcfg")
edge("b_ts_th", [(860, 1149), (900, 1149)], SLATE, "s_tsetup", "s_thunder")
edge("b_th_api", [(1130, 1149), (1170, 1149)], SLATE, "s_thunder", "s_api")
edge("b_api_ctl", [(1400, 1149), (1440, 1149)], SLATE, "s_api", "s_ctl")
edge("b_gc_ctl", [(860, 1223), (1565, 1223), (1565, 1182)], SLATE, "s_gwcfg", "s_ctl")
edge("b_ctl_rt", [(1690, 1149), (1730, 1149)], SLATE, "s_ctl", "s_rt")

# ---------------------------------------------------------------- legend
box("legend", 280, 1326, 2010, 100, "#cbd5e1", arc=4, sw=1)
text("lg_title", 296, 1334, 200, 18, "Flows", size=12, color="#0f172a", bold=True, valign="middle")
LG = [
    (GREEN, False, "manage, configure, internal API"),
    (RED, True, "identity · single sign-on · agent identities"),
    (INDIGO, False, "agent traffic"),
    (ORANGE, False, "spans"),
    (BLUE, False, "data reads / writes"),
    (SLATE, False, "startup order (depends_on)"),
]
cols = [296, 630, 964, 1298, 1632, 1966]
for i, (c, d, t) in enumerate(LG):
    x = cols[i]
    y = 1374
    edge(f"lg_e{i}", [(x, y), (x + 34, y)], c, dashed=d)
    text(f"lg_t{i}", x + 42, y - 8, 280, 16, t, size=11, color="#0f172a", valign="middle")
pill("lg_lb", 296, 1398, 120, "PORT")
text("lg_lb_t", 424, 1398, 1100, 18,
     "a published host port: each service listens on its own port; no ingress, load balancer or reverse proxy",
     size=11, color="#0f172a", valign="middle")

text("footer", 40, 1446, 2250, 20,
     "AMP 2.x (Choreo Agent Manager without OpenChoreo) as it runs in development today; not production-ready. "
     "Agents run outside the stack and are registered as external agents; each organization has one internal default environment. "
     "amp-core (make up-core) runs without the AI Gateway's services. "
     "The Helm chart runs Agent Manager and the AI Gateway on Kubernetes, without ThunderID. "
     "Logos are trademarks of their respective owners.",
     size=10.5, valign="middle")

# ================================================================ draw.io
def esc(s):
    return html.escape(s, quote=True)

def rel(gid, px, py):
    x, y, w, h = GEOM[gid]
    return round((px - x) / w, 4), round((py - y) / h, 4)

out = []
for kind, c in cells:
    base = f"fontFamily={FONT};"
    if kind == "box":
        st = base + f"rounded=1;arcSize={c['arc']};whiteSpace=wrap;html=1;fillColor={c['fill']};strokeColor={c['stroke']};strokeWidth={c['sw']};"
        if c["dashed"]:
            st += f"dashed=1;dashPattern={c['dash']};"
        out.append(f'<mxCell id="{c["id"]}" value="" style="{st}" parent="1" vertex="1"><mxGeometry x="{c["x"]}" y="{c["y"]}" width="{c["w"]}" height="{c["h"]}" as="geometry" /></mxCell>')
    elif kind == "text":
        fs = (1 if c["bold"] else 0) | (2 if c["italic"] else 0)
        st = base + f"text;html=1;whiteSpace=wrap;align={c['align']};verticalAlign={c['valign']};fontSize={c['size']};fontColor={c['color']};spacing=0;fontStyle={fs};"
        if c["fill"]:
            st += f"fillColor={c['fill']};"
        out.append(f'<mxCell id="{c["id"]}" value="{esc(c["value"])}" style="{st}" parent="1" vertex="1"><mxGeometry x="{c["x"]}" y="{c["y"]}" width="{c["w"]}" height="{c["h"]}" as="geometry" /></mxCell>')
    elif kind == "image":
        st = base + f"shape=image;html=1;imageAspect=1;aspect=fixed;image=data:image/svg+xml,{c['b64']};"
        out.append(f'<mxCell id="{c["id"]}" value="" style="{st}" parent="1" vertex="1"><mxGeometry x="{c["x"]}" y="{c["y"]}" width="{c["w"]}" height="{c["h"]}" as="geometry" /></mxCell>')
    elif kind == "pill":
        st = base + f"rounded=1;arcSize=50;whiteSpace=wrap;html=1;fillColor={c['fill']};strokeColor=none;fontColor=#FFFFFF;fontSize=10;align=center;verticalAlign=middle;"
        out.append(f'<mxCell id="{c["id"]}" value="{esc("<b>" + c["label"] + "</b>")}" style="{st}" parent="1" vertex="1"><mxGeometry x="{c["x"]}" y="{c["y"]}" width="{c["w"]}" height="{c["h"]}" as="geometry" /></mxCell>')
    elif kind == "sub":
        st = base + f"rounded=1;arcSize=6;whiteSpace=wrap;html=1;fillColor={c['fill']};strokeColor={c['stroke']};strokeWidth=1;fontSize=11.5;fontColor={c['color']};align=left;verticalAlign=top;spacingLeft=12;spacingRight=8;spacingTop=10;"
        if c["dashed"]:
            st += "dashed=1;dashPattern=6 4;"
        out.append(f'<mxCell id="{c["id"]}" value="{esc(c["value"])}" style="{st}" parent="1" vertex="1"><mxGeometry x="{c["x"]}" y="{c["y"]}" width="{c["w"]}" height="{c["h"]}" as="geometry" /></mxCell>')
    elif kind == "edge":
        st = base + f"edgeStyle=orthogonalEdgeStyle;rounded=1;html=1;endArrow=block;endFill=1;endSize=7;strokeWidth=2;strokeColor={c['color']};jumpStyle=arc;jumpSize=10;"
        if c["dashed"]:
            st += "dashed=1;dashPattern=6 4;"
        if c["start"]:
            st += "startArrow=block;startFill=1;startSize=7;"
        pts = c["pts"]
        conn = ""
        if c["src"]:
            ex, ey = rel(c["src"], *pts[0])
            ix, iy = rel(c["tgt"], *pts[-1])
            st += f"exitX={ex};exitY={ey};exitDx=0;exitDy=0;entryX={ix};entryY={iy};entryDx=0;entryDy=0;"
            conn = f' source="{c["src"]}" target="{c["tgt"]}"'
            way = "".join(f'<mxPoint x="{x}" y="{y}" />' for x, y in pts[1:-1])
            geo = f'<mxGeometry relative="1" as="geometry">' + (f'<Array as="points">{way}</Array>' if way else "") + "</mxGeometry>"
        else:
            geo = (f'<mxGeometry relative="1" as="geometry"><mxPoint x="{pts[0][0]}" y="{pts[0][1]}" as="sourcePoint" />'
                   f'<mxPoint x="{pts[-1][0]}" y="{pts[-1][1]}" as="targetPoint" /></mxGeometry>')
        out.append(f'<mxCell id="{c["id"]}" value="" style="{st}" parent="1" edge="1"{conn}>{geo}</mxCell>')

drawio = f'''<mxfile host="drawio" version="22.1.2" type="device">
  <diagram name="AMP 2.x — architecture (development preview)" id="platform-architecture">
    <mxGraphModel dx="1600" dy="1000" grid="0" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="1" pageScale="1" pageWidth="{W}" pageHeight="{H}" background="#ffffff" math="0" shadow="0">
      <root>
        <mxCell id="0" />
        <mxCell id="1" parent="0" />
''' + "\n".join(out) + '''
      </root>
    </mxGraphModel>
  </diagram>
</mxfile>
'''
open(f"{OUT_DIR}/architecture.drawio", "w").write(drawio)

# ================================================================ HTML render
def path_d(pts, r=8):
    d = f"M{pts[0][0]},{pts[0][1]}"
    for i in range(1, len(pts) - 1):
        (x0, y0), (x1, y1), (x2, y2) = pts[i - 1], pts[i], pts[i + 1]
        def toward(ax, ay, bx, by, dist):
            L = max(abs(bx - ax), abs(by - ay)) or 1
            dd = min(dist, L / 2)
            return ax + (bx - ax) / L * dd, ay + (by - ay) / L * dd
        p1 = toward(x1, y1, x0, y0, r)
        p2 = toward(x1, y1, x2, y2, r)
        d += f" L{p1[0]},{p1[1]} Q{x1},{y1} {p2[0]},{p2[1]}"
    d += f" L{pts[-1][0]},{pts[-1][1]}"
    return d

colors = sorted({c["color"] for k, c in cells if k == "edge"})
markers = "".join(
    f'<marker id="m{col[1:]}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="4.2" markerHeight="4.2" orient="auto-start-reverse">'
    f'<path d="M0,0 L10,5 L0,10 z" fill="{col}"/></marker>' for col in colors)

parts = []
z = 0
for kind, c in cells:
    z += 1
    if kind == "edge":
        pts = list(c["pts"])
        # shorten the last segment so the arrow tip lands on the boundary
        (xa, ya), (xb, yb) = pts[-2], pts[-1]
        L = max(abs(xb - xa), abs(yb - ya)) or 1
        dash = ' stroke-dasharray="12 8"' if c["dashed"] else ""
        start = f' marker-start="url(#m{c["color"][1:]})"' if c["start"] else ""
        parts.append(f'<svg class="e" style="z-index:{z}" width="{W}" height="{H}"><path d="{path_d(pts)}" fill="none" stroke="{c["color"]}" stroke-width="2"{dash} marker-end="url(#m{c["color"][1:]})"{start}/></svg>')
        continue
    pos = f'left:{c["x"]}px;top:{c["y"]}px;width:{c["w"]}px;height:{c["h"]}px;z-index:{z};'
    if kind == "box":
        bstyle = "dashed" if c["dashed"] else "solid"
        radius = min(c["w"], c["h"]) * c["arc"] / 100 if c["arc"] else 0
        fill = "transparent" if c["fill"] == "none" else c["fill"]
        if c["dashed"]:
            # SVG rect so the dash pattern matches draw.io
            parts.append(f'<svg class="e" style="z-index:{z};left:{c["x"]-2}px;top:{c["y"]-2}px" width="{c["w"]+4}" height="{c["h"]+4}">'
                         f'<rect x="2" y="2" width="{c["w"]}" height="{c["h"]}" rx="{radius}" fill="{fill}" stroke="{c["stroke"]}" stroke-width="{c["sw"]}" stroke-dasharray="{c["dash"].replace(" ", " ")}" transform=""/></svg>')
        else:
            parts.append(f'<div class="a" style="{pos}box-sizing:border-box;border:{c["sw"]}px solid {c["stroke"]};background:{fill};border-radius:{radius}px"></div>')
    elif kind == "text":
        jc = {"top": "flex-start", "middle": "center", "bottom": "flex-end"}[c["valign"]]
        bg = f"background:{c['fill']};" if c["fill"] else ""
        parts.append(f'<div class="a t" style="{pos}{bg}justify-content:{jc};text-align:{c["align"]};font-size:{c["size"]}px;color:{c["color"]};'
                     f'font-weight:{700 if c["bold"] else 400};font-style:{"italic" if c["italic"] else "normal"}"><div>{c["value"]}</div></div>')
    elif kind == "image":
        parts.append(f'<img class="a" style="{pos}object-fit:contain" src="data:image/svg+xml;base64,{c["b64"]}"/>')
    elif kind == "pill":
        parts.append(f'<div class="a pill" style="{pos}background:{c["fill"]}"><b>{c["label"]}</b></div>')
    elif kind == "sub":
        bstyle = "dashed" if c["dashed"] else "solid"
        parts.append(f'<div class="a sub" style="{pos}box-sizing:border-box;border:1px {bstyle} {c["stroke"]};background:{c["fill"]};color:{c["color"]}">{c["value"]}</div>')

page = f'''<!doctype html>
<html><head><meta charset="utf-8"><title>AMP 2.x Architecture</title>
<style>
:root {{ color-scheme: light; }}
html,body {{ margin:0; background:#ffffff; }}
#c {{ position:relative; width:{W}px; height:{H}px; font-family:Helvetica, Arial, sans-serif; background:#ffffff; }}
.a {{ position:absolute; }}
.e {{ position:absolute; left:0; top:0; pointer-events:none; overflow:visible; }}
.t {{ display:flex; flex-direction:column; line-height:1.2; }}
.pill {{ border-radius:9px; color:#fff; font-size:10px; display:flex; align-items:center; justify-content:center; white-space:nowrap; }}
.sub {{ border-radius:6px; font-size:11.5px; line-height:1.2; padding:10px 8px 0 12px; }}
</style></head>
<body><div id="c"><svg class="e" width="0" height="0"><defs>{markers}</defs></svg>
{chr(10).join(parts)}
</div></body></html>
'''
open(f"{OUT_DIR}/architecture.html", "w").write(page)
print("ok", len(cells), "cells")
