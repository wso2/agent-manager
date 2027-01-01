# Platform events: destinations and subscriptions

Agent Manager publishes a platform event when something happens: a project is created, an agent is deployed, a monitor run finishes. **Subscriptions** pick events and send them to **destinations** — a Slack channel, a PagerDuty service, a webhook — that org admins register. The console shows this under **Events**, at the org, on each project and on each agent. This document covers how it works and how to run it.

## How it works

```
API (2xx) ─► events middleware ─► Publisher ─► events.Bus ─► AMP_EVENTS
Monitor scheduler ───────────────────┘                          │
                                                                ▼
                      event dispatcher (inside the service, every replica)
                        fan-out: match subscriptions, group them by destination,
                                 record "pending", one job per destination
                                 ─► AMP_EVENT_DELIVERIES
                        delivery: destination driver sends, retries, records result
                                                                │
                                                                ▼
                                   webhook · notify (Slack, Teams, email, PagerDuty, …)
```

- **Events** are CloudEvents 1.0 (`type` = `com.wso2.agentmanager.<name>`), with extension attributes `orgid`, `scope`, `project`, `agent`, `environment`, `actortype` and `actorid`. The catalog in `events/catalog.go` maps API routes to event types and scopes. Route events fire when a request succeeds.
- **The event bus** sits behind the `events.Bus` interface. NATS JetStream is the implementation shipped, as a server (`nats`) or embedded in the process (`embedded`).
- **Destinations** belong to the org. Only org admins register them. Each has a **kind** that decides how events are delivered, with a driver behind `eventdestinations.Driver`:
  - `webhook` POSTs the CloudEvent signed per [Standard Webhooks](https://www.standardwebhooks.com) (`webhook-id`, `webhook-timestamp`, `webhook-signature`), refusing private addresses.
  - `notify` sends a short text notification (title, description, where, when) to a chat, email, paging, push or SMS service, through [Shoutrrr](https://github.com/nicholas-fedor/shoutrrr) (MIT). Shoutrrr's maintainers keep each service's integration current; the driver (`services/eventdestinations/notify`) only picks which services are offered and keeps their traffic safe. A destination is a service plus a Shoutrrr service URL, such as `slack://hook:<token>@webhook`. The URL carries the service's token, so it is stored encrypted like a webhook secret and never returned; leave it out on update to keep it.
  - **Availability** decides which subscriptions below the org may use a destination: those of every project (`all`), none (`org`), or those of listed projects (`projects`). Org subscriptions may use any destination. Narrowing availability while subscriptions would lose the destination, or deleting a destination subscriptions use, is refused (409) with the subscriptions named. When the last listed project is deleted, the destination becomes `org`. Listed projects must exist, and the destination keeps their IDs: a project created later under the same name does not get the destination until an admin saves it with that project listed.
- **Subscriptions** belong to the org, a project or an agent, and pick event types, a destination and an optional environment filter. The project or agent must exist (404 otherwise), and filtered environments must be the org's (400 otherwise).
- **The dispatcher** is a module of the service, not a separate deployment. Every replica runs it on shared durable consumers (`event-fanout`, `event-delivery`, and `monitor-alert-fanout` for monitor alerts), so each message is handled by one replica.

## Which subscriptions an event reaches

Scopes rank org, project, agent. A subscription receives an event when all of these hold:

1. **Scope.** The event happens at the subscription's level or a narrower one, inside it. An org subscription gets the events of every project and agent; a project subscription those of the project and its agents; an agent subscription those of the agent. An event never reaches a narrower subscription, even when it names it: `project.deleted` is an org event that names the project, so the project's subscriptions do not get it, and `agent.created` is a project event, so the agent's do not.
2. **Type.** The subscription names the event type, or names only `*`. `*` is every type the subscription's level can receive, including types added later; it never matches the destination test event.
3. **Environment.** The filter is empty (every environment), or the event is tied to no environment (a build, say), or the event's environment is in the filter.
4. **Enabled**, and its destination is still available to it.

The event goes to each destination once, however many subscriptions send it there; the delivery records them all.

Lower levels see the wider levels' subscriptions that reach them, read-only and narrowed to the types that can happen there, so owners do not duplicate them.

## Event data

Each event type carries a defined set of fields in `data`: identifiers, names, versions, status and a short summary. An event holds those fields and nothing else, and leaves out the ones that have no value. Fields may be added to a type; they are not removed or renamed. Everything else a receiver needs, such as a resource's settings, comes from the API: the CloudEvents attributes say which resource it is.

`a.b` is the field `b` of the object `a`, or of each object when `a` is a list. `scores.aggregations.*` is every aggregation the evaluator reported as a number, or as null when it has none.

| Event types | Fields in `data` |
|---|---|
| `project.created`, `project.updated` | `uuid`, `name`, `displayName`, `description`, `deploymentPipeline`, `createdAt` |
| `mcp_server.created`, `mcp_server.updated` | `id`, `name`, `description`, `version`, `projectName`, `inCatalog`, `createdBy`, `createdAt`, `updatedAt` |
| `llm_provider.created`, `llm_provider.updated` | `uuid`, `id`, `name`, `description`, `version`, `template`, `status`, `inCatalog`, `createdBy`, `createdAt`, `updatedAt` |
| `llm_provider.deployed` | `deploymentId`, `name`, `artifactId`, `gatewayId`, `status`, `statusReason`, `createdAt`, `updatedAt` |
| `llm_provider.undeployed` | `message` |
| `environment.created`, `environment.updated` | `id`, `name`, `displayName`, `description`, `isolationTier`, `isProduction`, `createdAt`, `updatedAt` |
| `gateway.updated` | `uuid`, `name`, `displayName`, `gatewayType`, `hosting`, `region`, `isCritical`, `status`, `createdAt`, `updatedAt` |
| `deployment_pipeline.created`, `deployment_pipeline.updated` | `name`, `displayName`, `description`, `createdAt` |
| `evaluator.created`, `evaluator.updated` | `id`, `identifier`, `displayName`, `description`, `version`, `provider`, `level`, `type`, `tags` |
| `agent_kind.version_added`, `agent.kind_published` | `version`, `buildName`, `imageId`, `sourceAgentName`, `sourceProjectName`, `agentSubType`, `createdAt` |
| `agent_kind.updated` | `uuid`, `name`, `displayName`, `description`, `kind`, `latestVersion`, `createdAt`, `updatedAt` |
| `role.created`, `role.updated` | `id`, `name`, `description`, `isReadOnly` |
| `group.created`, `group.updated` | `id`, `name`, `description` |
| `agent.created`, `agent.updated`, `agent.build_parameters_updated` | `uuid`, `name`, `displayName`, `description`, `projectName`, `status`, `agentType.type`, `agentType.subType`, `provisioning.type`, `kindName`, `kindVersion`, `createdBy.id`, `createdBy.display`, `createdAt` |
| `agent.deleted` | `warnings.code`, `warnings.message` |
| `agent.build_triggered` | `buildId`, `buildName`, `projectName`, `agentName`, `status`, `imageId`, `startedAt`, `endedAt` |
| `agent.configuration_updated` | `replicas` |
| `agent.deployed` | `agentName`, `projectName`, `environment`, `imageId` |
| `agent.promoted` | `agentName`, `projectName`, `sourceEnvironment`, `targetEnvironment` |
| `agent.deployment_state_changed` | `message`, `environment`, `state` |
| `agent.api_key_created`, `agent.api_key_rotated` | `name` |
| `monitor.created`, `monitor.updated`, `monitor.started`, `monitor.stopped` | `id`, `name`, `displayName`, `description`, `type`, `projectName`, `agentName`, `environmentName`, `status`, `evaluators.identifier`, `evaluators.displayName`, `intervalMinutes`, `samplingRate`, `nextRunTime`, `traceStart`, `traceEnd`, `latestRun.id`, `latestRun.status`, `createdAt` |
| `monitor.rerun_requested` | `id`, `monitorName`, `status`, `evaluators.identifier`, `evaluators.displayName`, `traceStart`, `traceEnd`, `startedAt`, `completedAt` |
| `monitor_run.succeeded` | `monitor.id`, `monitor.name`, `monitor.displayName`, `monitor.type`, `run.id`, `run.name`, `run.status`, `run.traceStart`, `run.traceEnd`, `run.startedAt`, `run.completedAt`, `scores.evaluator`, `scores.identifier`, `scores.level`, `scores.count`, `scores.skippedCount`, `scores.aggregations.*` |
| `monitor_run.failed` | `monitor.id`, `monitor.name`, `monitor.displayName`, `monitor.type`, `run.id`, `run.name`, `run.status`, `run.traceStart`, `run.traceEnd`, `run.startedAt`, `run.completedAt`, `run.error` |
| `project.deleted`, `mcp_server.deleted`, `llm_provider.deleted`, `environment.deleted`, `gateway.created`, `gateway.deleted`, `deployment_pipeline.deleted`, `evaluator.deleted`, `agent_kind.deleted`, `git_secret.created`, `git_secret.deleted`, `user.invited`, `user.created`, `user.deleted`, `role.deleted`, `group.deleted`, `agent.api_key_revoked`, `monitor.deleted` | none |

- An event also has no `data` when the API response it is taken from exceeds 256 KiB.
- `monitor_run.failed` gives a general reason in `run.error`. The run's own error message, with its details, stays in Agent Manager, on the run's page and in the service log.
- `destination.test`, sent by a destination's test action, carries `message`, `destinationId` and `name`. The `monitor.alert.*` events sent by monitor alerting carry `title`, `body` and `monitor`. Subscriptions cannot name either.
- The fields are defined in `events/data.go`. A field added to an API response reaches events only when it is added there. A new event type needs an entry; tests fail without one, or when this table differs.

## Delivery guarantees

- **Durable acceptance.** An event is accepted once it is stored in PostgreSQL's `event_outbox`. A background worker leases rows, publishes to NATS, and removes them only after confirmation. Bus failures retry without a fixed attempt limit; interrupted leases expire after two minutes.
- **Fan-out retries.** If matching an event to its subscriptions or monitor alerts, or queuing its deliveries, fails, the event is retried after 5s, doubling up to 5 minutes, for 20 attempts (about 75 minutes). After that it logs an error and gives up on the event.
- **Monitor replay.** Terminal runs remain replayable until their complete event (including scores) is accepted by the outbox. A score-query or outbox-write failure retries on a later scheduler tick, without holding back the other runs waiting for replay. Replay retains the run's completion time and event ID.
- **Publication boundary.** Monitor outcomes have a durable source. Other route events are recorded after the operation completes; a crash or database failure between that operation and outbox insertion is still outside the delivery guarantee. The failure is logged as `Failed to persist event; it will not be delivered`, with the event's ID and type.
- **Responses do not wait for the insert.** A route event is inserted in the background, after the response. Each insert has 15 seconds, enough to ride out a brief database failover, and does not depend on the client staying connected. Each replica runs at most 16 of these inserts at once. A request that finishes while all 16 are running waits for one to end before its response completes: a database that slow holds requests back rather than losing their events. A graceful shutdown waits for the inserts in progress.
- **Insert latency and failures** are logged once a minute by each replica that inserted anything, as `Event outbox inserts` with `inserted`, `failed`, `waitedAtLimit`, `avgMs` and `maxMs`. Alert on `failed` above zero: those route events are lost (a monitor outcome is retried). A `waitedAtLimit` above zero means the database is too slow for the request rate.
- **At least once.** A receiver may see an event twice after a crash or a lost acknowledgement; it should drop duplicates by `webhook-id`, which is the same on every attempt.
- **Retries** follow the driver: a webhook retries network errors, 408, 425, 429 and 5xx after 10s, 1m, 5m, 30m and 2h, up to `EVENTS_DELIVERY_MAX_ATTEMPTS`. Other responses fail at once. A `notify` send follows the same rule for the service's HTTP status, and also fails at once when Slack answers with an error that a retry cannot fix, such as a revoked token. An email the mail server refuses with a 5xx reply fails at once; a 4xx reply, such as greylisting, is retried. An invalid URL is refused when the destination is saved.
- **A delivery already recorded as delivered is not sent again** when its job comes back. A worker claims a delivery for two minutes before sending it, so a job the bus redelivers while another worker is still sending waits instead of sending twice; and a send that succeeded is not retried even when recording its outcome fails.
- **A lost delivery is failed.** A delivery still pending with no activity for 6 hours has lost its job (an `embedded` restart, an outcome that could not be recorded, or a fan-out that gave up). The dispatcher marks it `failed`, so the log does not show it in progress until it ages out.
- **A delivery nobody wants any more is skipped.** Before each attempt the dispatcher checks that a subscription that queued it still exists, is enabled and may use the destination; otherwise it records `skipped` and stops.
- **With `embedded`**, the bus is in memory: events and pending retries waiting at a restart are lost. `AMP_EVENTS` keeps at most half of the 256 MiB budget, dropping its oldest events; the delivery queue at most a quarter, refusing new jobs when full so the fan-out retries them later. Use `nats` for anything but quick start.
- **History** is kept for `EVENTS_DELIVERY_RETENTION_DAYS` in `event_deliveries`. Event bodies are not stored there; the event lives on the bus (72 hours on `AMP_EVENTS`). Each level's delivery log shows its own events: the org every delivery, a project its project and agent events, an agent its agent events. The log counts and pages through the newest 10,000 matches; filter it to see older ones.

## Verifying webhook deliveries

Each webhook delivery is an HTTP `POST` whose body is the whole event as a structured-mode CloudEvent (`Content-Type: application/cloudevents+json`), signed per [Standard Webhooks](https://www.standardwebhooks.com):

| Header | Value |
|---|---|
| `webhook-id` | The event ID. The same on every attempt, so use it to drop duplicates. |
| `webhook-timestamp` | When this attempt was signed, in Unix seconds. |
| `webhook-signature` | `v1,<signature>`. Receivers should accept any of several space-separated signatures. |
| `X-AMP-Event-Type` | The CloudEvents `type`, for routing without parsing the body. |

The signing secret is shown once, when the destination is created or its secret is rotated, as `whsec_<base64>`. To verify a delivery:

1. Base64-decode the part after `whsec_`; that is the HMAC key.
2. Compute HMAC-SHA256 over `<webhook-id>.<webhook-timestamp>.<raw body>`, using the body bytes exactly as received.
3. Base64-encode the result and compare it, in constant time, with the part after `v1,`.
4. Reject timestamps far from your clock (five minutes is usual), to stop replays.

The Standard Webhooks libraries do all of this given the `whsec_` secret.

### Rotating the secret

Rotating generates a new secret and keeps the old one in use for 24 hours. Until then every delivery carries two signatures, the new secret's first, so a receiver that accepts any of them keeps working while it changes over. `previousSecretExpiresAt` on the destination says when the overlap ends. Rotating again drops the older secret, as at most two are in use.

To stop using the old secret at once, send `{"immediate": true}`, or choose **Stop using it now** in the console. Deliveries then fail verification until the receiver has the new secret.

## Configuration

| Setting | Default | Purpose |
|---|---|---|
| `EVENTS_MODE` | `off` (the chart's default too) | `nats`, `embedded` or `off`. `off` runs no bus and the console hides Events. |
| `EVENTS_NATS_URL` | – | NATS server for `nats` mode |
| `EVENTS_NATS_TOKEN` | – | Token for a NATS server that requires one |
| `EVENTS_NATS_CA_FILE` | – | PEM file of the certificate authority that issued the NATS server's certificate. Empty trusts the system's. |
| `EVENTS_NATS_ALLOW_PLAINTEXT` | `false` | Also connect to a NATS server without TLS. Local development only. |
| `EVENTS_DELIVERY_MAX_ATTEMPTS` | `6` | Attempts before a delivery is marked failed |
| `EVENTS_DELIVERY_WORKERS` | `8` | Deliveries each replica sends at once, 1 to 64. The service does not start with a value outside that range. See below. |
| `EVENTS_DELIVERY_RETENTION_DAYS` | `14` | Delivery history retention |
| `EVENTS_ALLOW_PRIVATE_DESTINATIONS` | `false` | Allow private destination addresses, and connections without TLS. Local development only. |

`embedded` supports a single replica; several replicas, or autoscaling, need `nats`. The console learns whether Events is on from `GET /api/v1/config` (`eventsEnabled`).

### Choosing the number of delivery workers

A worker is busy for as long as the destination takes to answer, up to 10 seconds. A replica therefore delivers about *workers ÷ average send time* events a second: 8 workers and destinations answering in 200 ms give about 40 a second, but only about one a second when every destination times out. Raise the number when deliveries stay `pending` in the delivery log although the destinations are up, or when a slow destination delays the others.

- **It is per replica.** Three replicas with 8 workers send up to 24 deliveries at once. Adding replicas adds workers.
- **Outgoing requests.** Each busy worker holds one request open. All of them can go to the same destination, so stay within its rate limit.
- **Database connections.** Each worker uses a connection for the short queries before and after a send, not during it. Allow for one per worker on top of what the API uses when `DB_MAX_OPEN_COUNT` is set.
- **Messages fetched ahead** follow the worker count: a replica holds at most one waiting delivery per worker, so each one waits for a single send at most and is sent well inside the 30 seconds the bus allows before it redelivers.

### Helm

`agentManagerService.config.events.mode` is the only switch. With `nats` and no `events.natsUrl`, the chart deploys a NATS StatefulSet (`amp-nats`, JetStream on a 2Gi volume); with `natsUrl` set it uses that server instead. The bundled NATS requires a token the chart generates (Secret `amp-nats-auth`), and a NetworkPolicy (`nats.networkPolicy.enabled`) lets only the service connect: the bus carries every org's events. For an external server that requires a token, name its Secret in `events.natsToken.existingSecret`. Connections to NATS use TLS and the service verifies the server's certificate. The chart generates one for the bundled NATS (Secret `amp-nats-tls`, valid for ten years); `nats.tls.existingSecret` supplies your own. **An external server must offer TLS**; when its certificate comes from a private authority, name the Secret with it in `events.natsCA.existingSecret`. The chart refuses `embedded` with more than one replica or with autoscaling on. `embedded` and `off` deploy no NATS. The quick-start installer uses `embedded`. `events.deliveryMaxAttempts`, `events.deliveryWorkers`, `events.deliveryRetentionDays` and `events.allowPrivateDestinations` set the delivery settings.

### docker-compose

`make setup` runs a NATS container and sets `EVENTS_MODE=nats`, with private destinations allowed so a receiver on your machine can be used.

## Permissions

| What | View | Change |
|---|---|---|
| Destinations, org subscriptions, org delivery log | `amp:events:read` | `amp:events:manage` |
| Project subscriptions and delivery log | project read | project update |
| Agent subscriptions and delivery log | agent read | agent update |

Project and agent callers see only the destinations available to them, as name, kind and health — never their settings. Callers without `amp:events:manage` see destination settings masked. Only `amp:events:manage` can test a destination, so a project cannot page the org's on-call. A destination can be tested 5 times a minute, one test at a time; an org can send 20 tests a minute, 5 at a time. Past that the API answers 429. Every change is written to the audit trail (`event-destination:*`, `event-subscription:*`), and subscriptions are removed with their project or agent; a deleted project is also taken off the destinations made available to it.

## Notification services

`GET /orgs/{org}/events/destination-kinds` lists the kinds and, for `notify`, the offered services with their URL format and a link to Shoutrrr's documentation. The console builds its form from it.

Offered: Slack, Microsoft Teams, Google Chat, Discord, Telegram, Mattermost, Rocket.Chat, Zulip, Email (SMTP), PagerDuty, Opsgenie, ntfy, Gotify, Pushover and Twilio SMS.

- **Adding a service** Shoutrrr supports is one entry in `offered` (`notify.go`) and a sample URL in its test. Offer only services that send through the client the driver supplies (`types.HTTPClientSetter`); the test fails otherwise.
- **Names and errors appear as they were entered.** Chat services read what they are sent as markup, so each one has an encoder in `encode.go`, set in `offered`, that rewrites the outgoing request just before it is sent. Text like `@all` is shown and notifies nobody. A new chat service needs an encoder too; the tests fail without one. Email and the other services take the text as it is.

  | Service | How the text is sent |
  | --- | --- |
  | Slack | `plain_text` blocks, with `&`, `<` and `>` as entities |
  | Microsoft Teams | `RichTextBlock`, which reads no Markdown |
  | Google Chat | Markdown (`markupSyntax`) with a backslash before punctuation |
  | Discord | A backslash before punctuation, and `allowed_mentions` empty. Text over Discord's limits is cut |
  | Telegram | HTML with entities, whatever `parsemode` the URL sets |
  | Mattermost, Rocket.Chat, Zulip | A code block, as their Markdown cannot escape everything |

  Telegram, Mattermost and Rocket.Chat still recognise some mentions in such text. An invisible zero-width space breaks those up, so it is also in text copied from the message.
- **SSRF.** HTTP services send through the same SSRF-hardened client as webhooks. Hosts named in a self-hosted service's URL (Mattermost, Gotify, an SMTP relay, …) must resolve to public addresses when the destination is saved; SMTP does not go over HTTP, so its connection resolves and validates every address, then dials a validated IP directly while retaining the original hostname for TLS and authentication. `EVENTS_ALLOW_PRIVATE_DESTINATIONS` lifts both checks for local development.
- **TLS.** Services are reached over verified HTTPS, and email over implicit TLS or STARTTLS. A service URL that turns this off (such as `disabletls=yes`) is refused when the destination is saved, and an existing one fails at delivery. `EVENTS_ALLOW_PRIVATE_DESTINATIONS` allows them, with a warning in the log.
- **Upgrading Shoutrrr.** Releases from v0.19.0 need Go 1.27; the service pins v0.18.0 until it moves to Go 1.27. Update `libraryVersion` in `notify.go` with it, which versions the docs links.

## Adding a destination kind

1. Implement `eventdestinations.Driver` in `services/eventdestinations/<kind>/`: validate and normalise the settings, mask them for read-only callers, generate a secret if the kind has one, deliver, and say which failures are retryable.
2. Register it in `ProvideDestinationDrivers` (`wiring/wire.go`).
3. Add the kind's settings fields to the console's destination form (`DestinationForm.tsx`).

A kind whose settings include a credential the user enters implements `eventdestinations.CredentialDriver` too; one that delivers to several services implements `eventdestinations.ServiceCatalog`.

Matching, queuing, retries, the delivery log and the API stay as they are.


## Upgrading event durability

Migration 057 adds the outbox and `monitor_runs.event_queued_at`. It preserves existing rows and marks pre-upgrade terminal runs as already handled; pending/running and newly created runs remain replayable. New workers coexist through expiring leases. Old application replicas still use their original publication behavior, so complete the rollout before relying on durable acceptance.

Rollback leaves the additive table and column in place, preserving pending work for a subsequent upgrade. Start the older binary without running its migration command (its migration validator rejects newer schema versions). Do not drop pending outbox rows. Embedded mode still loses events already published into its in-memory bus on restart; use NATS mode for durable downstream delivery.

## Monitor alerting

Score threshold alerts compare an evaluator's mean score (0 to 1) with the configured threshold. Evaluation jobs ensure the mean aggregation is published alongside any evaluator-specific aggregations. Runs with no usable scores leave the monitor's previous breach state unchanged.

A breach alerts once and stays quiet until the score recovers, unless these settings say otherwise. They apply to every threshold of the monitor, and each threshold is tracked on its own:

- `consecutiveBreaches` (1 to 100, default 1) is how many scored runs in a row must breach a threshold before it alerts. A breach that ends sooner sends nothing, not even a recovery.
- `reminderIntervalMinutes` (0 to 10080, default 0 for off) alerts again while the breach continues, as `monitor.alert.score_still_breached`. Reminders are checked when a run is scored, so they are never more frequent than the monitor's runs. A run up to a tenth of the interval early still counts, because run times vary.

`breached` in the API lists what the latest scored run breached, including thresholds still waiting for enough breaches in a row.

Subscription event-type and environment edits are rechecked before every pending delivery attempt. Database failures before a send do not consume the destination's send-attempt budget or advance its backoff.

Monitor alert settings are shared by everyone managing a monitor. Configure them in the monitor's Alerting panel, selecting one or more organization destinations available to that agent. Editing requires `amp:monitor:update`; reading requires `amp:monitor:read`. The API is `GET`, `PUT`, and `DELETE .../monitors/{monitorName}/alerting`. There is no personal watch or console inbox API.

Each failure, completion, threshold breach, reminder, or recovery is sent to the selected destinations. Threshold state and delivery jobs commit together; bus retries reload those jobs after a crash. Before sending, the dispatcher rechecks that the alert still exists, still selects that destination, and the destination is still available to the agent. Delivery history remains under organization Events.

Migration 059 adds shared monitor alerts and durable alert payloads. No personal watch or console inbox tables are created. Select organization destinations explicitly when enabling monitor alerting. Migration 061 adds the two settings above and the state behind them; existing alerts keep alerting once on the first breach.
