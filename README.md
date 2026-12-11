# Choreo Agent Manager

[![Go Report Card](https://goreportcard.com/badge/github.com/wso2/agent-manager/agent-manager-service)](https://goreportcard.com/report/github.com/wso2/agent-manager/agent-manager-service)
[![Platform Release](https://img.shields.io/github/v/release/wso2/agent-manager?filter=amp/*&label=platform&color=orange)](https://github.com/wso2/agent-manager/releases?q=amp)
[![Python Instrumentation](https://img.shields.io/github/v/release/wso2/agent-manager?filter=amp-instrumentation/*&label=python-instrumentation&color=blue)](https://github.com/wso2/agent-manager/releases?q=amp-instrumentation)

An open control plane for enterprises to register, govern and observe AI agents.

## Overview

Choreo Agent Manager provides a platform for enterprise AI agent management. Organizations register the AI agents they run, govern how those agents reach models, tools and other agents, and trace what they do.

This branch is **AMP Lite**, a development preview of Agent Manager without OpenChoreo. Lite connects external agents only: agents run wherever you host them and are registered in AMP, which issues their identities and fronts their traffic through the AI Gateway. Each organization has one internal `default` environment that the console never shows. Hosted agents (builds and deployments) are deferred; their API routes are not served (404). Lite stores traces only with the observability module's data plane (`COMPOSE_PROFILES=observability`, see [Traces](docs/amp-lite/observability.md)) and runs no evaluations; evaluation is planned to return as a module. Lite is not production-ready.

The API is one binary with a module host. It comes in two distributions built from the same image: `amp` (the core plus every first-party module: the AI Gateway, AI Hub and observability; the modules list in `amp.yaml`, or `AMP_MODULES`, chooses at boot which are on; with no list, the AI Gateway is) and `amp-core` (organizations, projects, agents and identities, with no modules).

## Architecture

![AMP Lite architecture](docs/amp-lite/architecture.png)

- [Database schema](docs/amp-lite/database-schema.md) and [data model diagram](docs/amp-lite/data-model.png)
- Editable sources (draw.io, HTML and generators): [docs/amp-lite](docs/amp-lite/README.md)

## Key Features

- **External Agents** - Register agents hosted anywhere and manage their configuration from one control plane
- **Agent Identity** - Give every agent its own identity and OAuth client in ThunderID
- **AI Gateway** - Route agent traffic and LLM, MCP and A2A calls through a gateway with API keys, OAuth, guardrails and rate limits (the `ai-gateway` module, on by default in `amp`)
- **Governance** - Enforce policies and access controls with role-based permissions and an audit log
- **Auto-Instrumentation** - OpenTelemetry-based instrumentation for AI frameworks with zero code changes (Lite stores traces with the observability module's data plane)

## Components

| Component | Description |
|-----------|-------------|
| **console** ([console](console)) | Web-based management console, built into and served by amp-api |
| **amp-api** ([agent-manager-service](agent-manager-service)) | Backend API, MCP server and module host powering the control plane; built as `amp` or `amp-core` |
| **amp-observer** ([agent-manager-observer](agent-manager-observer)) | API for querying trace data in OpenSearch; not part of the Lite stack, where the observability module's query service serves traces |
| **amctl** ([cli](cli)) | Command-line client for the Agent Manager API |
| **amp-instrumentation** ([libs/amp-instrumentation](libs/amp-instrumentation)) | Python auto-instrumentation package for AI frameworks |
| **amp-evaluation** ([libs/amp-evaluation](libs/amp-evaluation)) | Python library for scoring agent traces; Lite does not run evaluations, and the library is not released from this branch |

## Deployment

AMP Lite runs on Docker Compose, on Linux, macOS and Windows; there is no Kubernetes or Helm yet. [deployments/standalone](deployments/standalone) holds the stack: ThunderID, the Agent Manager API (which also serves the console) and the AI Gateway (controller and runtime). The optional modules are switched on in `.env`: `COMPOSE_PROFILES=observability` adds the observability module's data plane, an OTel collector and a trace query service in front of a bundled ClickHouse (or your own), and `ai-hub` adds the AI Hub. Each release attaches the same files as `choreo-agent-manager-standalone-<version>.tar.gz` and `.zip`, pinned to that release's images, and `amp` archives for Linux, macOS and Windows; [deployments/standalone/image](deployments/standalone/image) builds the `amp` image from those on a base image of your choice.

## Getting Started

Run AMP Lite from this checkout with Docker:

```bash
make up
```

This builds the images and starts the stack; the console and the API are at http://localhost:9000, or the port set as `AMP_API_PORT` in `deployments/standalone/.env`. Sign in as `admin` with the password `admin`, or set your own as `amp.admin_password` in `deployments/standalone/amp.yaml` before the first start. `make up-core` starts the `amp-core` distribution instead, without the AI Gateway. For development, `make dev-up` runs the API from source with hot reload and the console with Vite. Run `make help` for the rest.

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
