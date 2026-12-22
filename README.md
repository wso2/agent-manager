# Choreo AI and Agent Management

[![Go Report Card](https://goreportcard.com/badge/github.com/wso2/agent-manager/acp)](https://goreportcard.com/report/github.com/wso2/agent-manager/acp)
[![Choreo AI Gateway Release](https://img.shields.io/github/v/release/wso2/agent-manager?filter=choreo-ai-gateway/*&label=choreo-ai-gateway&color=orange)](https://github.com/wso2/agent-manager/releases?q=choreo-ai-gateway)
[![Python Instrumentation](https://img.shields.io/github/v/release/wso2/agent-manager?filter=amp-instrumentation/*&label=python-instrumentation&color=blue)](https://github.com/wso2/agent-manager/releases?q=amp-instrumentation)

An open control plane for enterprises to register, govern and observe AI agents.

## Overview

Choreo AI and Agent Management is the AI and Agent Control Plane (ACP). Organizations register the AI agents they run, govern how those agents reach models, tools and other agents, and trace what they do.

This branch is a development preview of ACP: Choreo Agent Manager rebuilt without OpenChoreo. ACP connects external agents only: agents run wherever you host them and are registered in ACP, which issues their identities and fronts their traffic through the AI Gateway. Each organization has one internal `default` environment that the console never shows. Hosted agents (builds and deployments) are deferred; their API routes are not served (404). It stores traces only with the observability module's data plane (`COMPOSE_PROFILES=observability`, see [Traces](docs/platform/observability.md)) and runs no evaluations; evaluation is planned to return as a module. It is not production-ready.

The API is one binary with a module host. It comes in two distributions built from the same image: `acp` (the core plus every first-party module: the AI Gateway, AI Hub and observability; the modules list in `config.yaml`, or `ACP_MODULES`, chooses at boot which are on; with no list, the AI Gateway is) and `acp-core` (organizations, projects, agents and identities, with no modules).

## Architecture

![ACP architecture](docs/platform/architecture.png)

- [Database schema](docs/platform/database-schema.md) and [data model diagram](docs/platform/data-model.png)
- Editable sources (draw.io, HTML and generators): [docs/platform](docs/platform/README.md)

## Key Features

- **External Agents** - Register agents hosted anywhere and manage their configuration from one control plane
- **Agent Identity** - Give every agent its own identity, taken from the identity provider your organization registers for agents
- **AI Gateway** - Route agent traffic and LLM, MCP and A2A calls through a gateway with API keys, OAuth, guardrails and rate limits (the `ai-gateway` module, on by default in `acp`)
- **Governance** - Enforce policies and access controls with role-based permissions and an audit log
- **Auto-Instrumentation** - OpenTelemetry-based instrumentation for AI frameworks with zero code changes (traces are stored with the observability module's data plane)

## Components

| Component | Description |
|-----------|-------------|
| **console** ([console](console)) | Web-based management console, built into and served by acp |
| **acp** ([acp](acp)) | Backend API, MCP server and module host powering the control plane; built as `acp` or `acp-core` |
| **amctl** ([cli](cli)) | Command-line client for the ACP API |
| **amp-instrumentation** ([libs/amp-instrumentation](libs/amp-instrumentation)) | Python auto-instrumentation package for AI frameworks |
| **amp-evaluation** ([libs/amp-evaluation](libs/amp-evaluation)) | Python library for scoring agent traces; ACP does not run evaluations, and the library is not released from this branch |

## Deployment

ACP runs on Docker Compose, on Linux, macOS and Windows, and on Kubernetes with Helm. [deployments/compose](deployments/compose) holds the Compose stack: the ACP API (which also serves the console) and the AI Gateway (controller and runtime). The optional modules are switched on in `.env`: `COMPOSE_PROFILES=observability` adds the observability module's data plane, an OTel collector and observability-controller in front of your own ClickHouse (or a bundled one for a trial), and `ai-hub` adds the AI Hub. [deployments/helm/acp](deployments/helm/acp/README.md) is the Helm chart: ACP (one replica, on SQLite) and the bundled AI Gateway.

Each release is a product, the platform with a set of modules on by default ([Products](docs/platform/modules.md#products)); the first is Choreo AI Gateway. A release attaches the Compose bundle as `choreo-ai-gateway-<version>.tar.gz` and `.zip`, pinned to that release's images, publishes the chart as `oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway`, and attaches `acp` archives for Linux, macOS and Windows; [deployments/compose/image](deployments/compose/image) builds the `acp` image from those on a base image of your choice. Versions are `X.Y.Z`, with pre-releases `X.Y.Z-m1`, `-alpha`, `-beta` and `-rc`.

## Getting Started

Run ACP from this checkout with Docker:

```bash
make up
```

This builds the images and starts the stack; the console and the API are at http://localhost:9000, or the port set as `ACP_API_PORT` in `deployments/compose/.env`. Sign in as `admin` with the password `admin`, or set your own as `acp.admin_password` in `deployments/compose/config.yaml` before the first start. `make up-core` starts the `acp-core` distribution instead, without the AI Gateway. For development, `make dev-up` runs the API from source with hot reload and the console with Vite. Run `make help` for the rest.

- [Quick start](deployments/quick-start/README.md): start a release and send a first model call through the gateway
- [User guide](docs/user-guide.md): install a release and register agents
- [Developer guide](docs/developer-guide.md): run from source, change the code and run the tests

For the released Agent Manager, which runs on OpenChoreo, see the [Quick Start Guide](https://choreolabs.com/agent-platform/docs/latest/get-started/quick-start/).

## Contributing

We welcome contributions from the community! Here's how you can help:

1. **Report Issues** - Found a bug or have a feature request? Open an issue on GitHub
2. **Submit Pull Requests** - Fork the repository, make your changes, and submit a PR
3. **Improve Documentation** - Help us improve docs, tutorials, and examples

Please ensure your contributions adhere to our coding standards and include appropriate tests.

## License

This project is licensed under the Apache License 2.0 - see the [LICENSE](LICENSE) file for details.

## Support

- **Issues**: [GitHub Issues](https://github.com/wso2/agent-manager/issues)
- **Community**: [Choreo Labs Community](https://choreolabs.com/community/)

---
(c) Copyright 2012 - 2026 [Choreo Labs LLC](https://choreolabs.com/).
