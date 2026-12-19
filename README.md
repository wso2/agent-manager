# WSO2 Agent Manager

[![Go Report Card](https://goreportcard.com/badge/github.com/wso2/ai-agent-management-platform/agent-manager-service)](https://goreportcard.com/report/github.com/wso2/ai-agent-management-platform/agent-manager-service)
[![Platform Release](https://img.shields.io/github/v/release/wso2/ai-agent-management-platform?filter=amp/*&label=platform&color=orange)](https://github.com/wso2/agent-manager/releases?q=amp)
[![Python Instrumentation](https://img.shields.io/github/v/release/wso2/ai-agent-management-platform?filter=amp-instrumentation/*&label=python-instrumentation&color=blue)](https://github.com/wso2/agent-manager/releases?q=amp-instrumentation)

An open control plane designed for enterprises to deploy, manage, and govern AI agents at scale.

## Overview

WSO2 Agent Manager provides a comprehensive platform for enterprise AI agent management. It enables organizations to deploy AI agents (both internally hosted and externally deployed), monitor their behavior through full-stack observability, and enforce governance policies at scale.

Built on [OpenChoreo](https://github.com/openchoreo/openchoreo) for internal agent deployments, the platform leverages OpenTelemetry for extensible instrumentation across multiple AI frameworks.

## Key Features

- **Deploy at Scale** - Deploy and run AI agents on Kubernetes with production-ready configurations
- **Lifecycle Management** - Manage agent versions, configurations, and deployments from a unified control plane
- **Governance** - Enforce policies, manage access controls, and ensure compliance across all agents
- **Full Observability** - Capture traces, metrics, and logs for complete visibility into agent behavior
- **Auto-Instrumentation** - OpenTelemetry-based instrumentation for AI frameworks with zero code changes
- **External Agent Support** - Monitor and govern externally deployed agents alongside internal ones

## Components

| Component | Description |
|-----------|-------------|
| **amp-instrumentation** | Python auto-instrumentation package for AI frameworks | 
| **amp-console** | Web-based management console for the platform |
| **amp-api** | Backend API powering the control plane | 
| **amp-trace-observer** | API for querying and analyzing trace data | 
| **amp-python-instrumentation-provider** | Kubernetes init container for automatic Python instrumentation |

## Helm Charts

Deploy WSO2 Agent Manager on Kubernetes using our Helm charts:

| Chart | Description |
|-------|-------------|
| `wso2-agent-manager` | Main platform deployment |
| `wso2-amp-build-extension` | Build extension for OpenChoreo |
| `wso2-amp-observability-extension` | Observability stack extension for OpenChoreo |

### Platform OAuth credentials

The bundled installers generate platform OAuth client secrets per cluster.
For direct Helm installs, provision a Secret named `amp-platform-oauth` in the
Thunder release namespace with seven independently generated hex values. The key
names are listed in `thunder.setup.secretEnv`. The setup Job reads them when
it registers the OAuth clients.

Configure Agent Manager, the gateway, and AMP Observer with matching
namespace-local Secrets. The chart values document the default Secret names
and keys. For a direct install with OpenChoreo, configure the workload publisher,
resource reader, and evaluation publisher with their matching secrets in the
configured secret store.

For existing installations that used the old defaults, rotate the six
credentials in Thunder and update the corresponding Kubernetes Secrets and
OpenBao entries before upgrading consumers. If you use the bundled OpenBao
release, upgrade it with the updated `deployments/single-cluster/values-openbao.yaml`
after populating its namespace-local Secret. The updated post-start hook uses
that Secret on restart. Clear previously supplied inline `clientSecret` and
`idpClientSecret` values when switching a chart to the rotated Kubernetes Secret.
Thunder's setup Job runs on first install, so rotate existing applications
through Thunder before rolling out these changes.

### Key manager and OAuth2 key permissions on an existing installation

Thunder's setup Job runs on first install only, so an upgrade does not add the
key manager and OAuth2 key permissions. Until they are added, every user is
refused (403) on the Key Managers and Credentials pages. Add them in Thunder:

1. Under the `amp` resource server, add the resource `key-manager` with the
   actions `create`, `read`, `update` and `delete`, and the resource
   `oauth2-key` with `create`, `read`, `update`, `delete` and `token-manage`.
2. Add the nine scopes (`amp:key-manager:*` and `amp:oauth2-key:*`) to the
   scope list of every interactive application, as `thunder.bootstrap.ampScopes`
   lists them for a new install.
3. Grant them to the roles as a new install does: Admin and Platform Engineer
   get all nine; AI Lead and Developer get `amp:key-manager:read` and the five
   `amp:oauth2-key` scopes.

Users then sign in again to get tokens with the new scopes. For the settings,
the provisioning credential each type needs and the operating rules, see the
[key manager operator guide](agent-manager-service/docs/key-managers.md).

## Getting Started

For installation instructions and a step-by-step guide, see the [Quick Start Guide](https://wso2.com/agent-platform/docs/latest/get-started/quick-start/).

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
- **Community**: [WSO2 Community](https://wso2.com/community/)

---
(c) Copyright 2012 - 2026 [WSO2 LLC](https://wso2.com/).
