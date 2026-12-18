/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { type AppRoute } from "./types";

export const rootRouteMap: AppRoute = {
    path: '',
    children: {
        login: {
            path: '/login',
            index: true,
            children: {},
        },
        org: {
            path: '/org/:orgId',
            index: true,
            children: {
                home: {
                    path: 'home',
                    index: true,
                    children: {},
                },
                models: {
                    path: 'models',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        endpoints: {
                            path: 'endpoints',
                            index: true,
                            children: {
                                // [model-endpoint-pages] Held for the next cut.
                                // add: {
                                //     path: 'add',
                                //     index: true,
                                //     children: {},
                                // },
                                view: {
                                    path: 'view/:endpointId',
                                    index: true,
                                    children: {
                                        // [model-endpoint-pages] Held for the next cut.
                                        // edit: {
                                        //     path: 'edit',
                                        //     index: true,
                                        //     children: {},
                                        // },
                                    },
                                },
                            },
                        },
                        view: {
                            path: 'view/:modelId',
                            index: true,
                            children: {
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                catalog: {
                    path: 'catalog',
                    index: true,
                    children: {
                        agent: {
                            path: 'projects/:catalogProjectId/agents/:catalogAgentId',
                            index: true,
                            children: {},
                        },
                        // An unmanaged agent that Shadow AI Discovery found, and onboarding it.
                        unmanagedAgent: {
                            path: 'unmanaged/:findingId',
                            index: true,
                            children: {
                                onboard: {
                                    path: 'onboard',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                analytics: {
                    path: 'analytics',
                    index: true,
                    children: {},
                },
                logs: {
                    path: 'logs',
                    index: true,
                    children: {},
                },
                metrics: {
                    path: 'metrics',
                    index: true,
                    children: {},
                },
                monitors: {
                    path: 'monitors',
                    index: true,
                    children: {},
                },
                profile: {
                    path: 'profile',
                    index: true,
                    children: {},
                },
                thunderInstances: {
                    path: 'thunder-instances',
                    index: true,
                    children: {
                        agents: {
                            path: 'agents',
                            index: true,
                            children: {
                                detail: {
                                    path: ':projectName/:agentName',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                        roles: {
                            path: 'roles',
                            index: true,
                            children: {
                                create: {
                                    path: 'create',
                                    index: true,
                                    children: {},
                                },
                                detail: {
                                    path: ':roleId',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                        groups: {
                            path: 'groups',
                            index: true,
                            children: {
                                create: {
                                    path: 'create',
                                    index: true,
                                    children: {},
                                },
                                detail: {
                                    path: ':groupId',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                observabilityPlane: {
                    path: 'observability-plane',
                    index: true,
                    children: {
                        connect: {
                            path: 'connect',
                            index: true,
                            children: {},
                        },
                    },
                },
                gateways: {
                    path: 'gateways',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        setup: {
                            path: 'setup/:gatewayId',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: 'view/:gatewayId',
                            index: true,
                            children: {},
                        },
                        edit: {
                            path: 'edit/:gatewayId',
                            index: true,
                            children: {},
                        },
                    },
                },
                subscriptionPlans: {
                    path: 'subscription-plans',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        edit: {
                            path: 'edit/:planId',
                            index: true,
                            children: {},
                        },
                    },
                },
                idps: {
                    path: 'identity-providers',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: 'view/:identityProviderId',
                            index: true,
                            children: {
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                credentials: {
                    path: 'credentials',
                    index: true,
                    children: {
                        oauth2Keys: {
                            path: 'oauth2-keys',
                            index: true,
                            children: {
                                add: {
                                    path: 'add',
                                    index: true,
                                    children: {},
                                },
                                import: {
                                    path: 'import',
                                    index: true,
                                    children: {},
                                },
                                edit: {
                                    path: 'edit/:keyId',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                llmProviders: {
                    path: 'llm-providers',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: 'view/:providerId',
                            index: true,
                            children: {
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                                deploy: {
                                    path: 'deploy',
                                    index: true,
                                    children: {},
                                },
                            },
                        }
                    },
                },
                settings: {
                    path: 'settings',
                    index: true,
                    children: {
                        identities: {
                            path: 'identities',
                            index: true,
                            children: {
                                users: {
                                    path: 'users',
                                    index: true,
                                    children: {
                                        detail: {
                                            path: ':userId',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
                                roles: {
                                    path: 'roles',
                                    index: true,
                                    children: {
                                        detail: {
                                            path: ':roleId',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
                                groups: {
                                    path: 'groups',
                                    index: true,
                                    children: {
                                        detail: {
                                            path: ':groupId',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
                            },
                        },
                        llmProviderTemplates: {
                            path: 'llm-provider-templates',
                            index: true,
                            children: {
                                create: {
                                    path: 'create',
                                    index: true,
                                    children: {},
                                },
                                detail: {
                                    path: ':templateId',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                mcpServers: {
                    path: 'mcp-servers',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: 'view/:mcpServerId',
                            index: true,
                            children: {
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                shadowAiDiscovery: {
                    path: 'shadow-ai-discovery',
                    index: true,
                    children: {
                        scan: {
                            path: 'scans/:scanId',
                            index: true,
                            children: {},
                        },
                        newConnection: {
                            path: 'platforms/new',
                            index: true,
                            children: {},
                        },
                        editConnection: {
                            path: 'platforms/:connectionId/edit',
                            index: true,
                            children: {},
                        },
                    },
                },
                apiPortals: {
                    path: 'ai-hubs',
                    index: true,
                    children: {
                        create: {
                            path: 'create',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: ':portalHandle',
                            index: true,
                            children: {},
                        },
                        edit: {
                            path: ':portalHandle/edit',
                            index: true,
                            children: {},
                        },
                    },
                },
                mcpProxies: {
                    path: 'mcp-proxies',
                    index: true,
                    children: {
                        add: {
                            path: 'add',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: 'view/:proxyId',
                            index: true,
                            children: {
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                                // The server's listing on one portal: its draft, publish and
                                // unpublish (AI Hub module), under its Publish tab.
                                publish: {
                                    path: 'publish/:portalHandle',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                    },
                },
                a2aProxies: {
                    path: 'a2a-proxies',
                    index: true,
                    children: {},
                },
                evaluators: {
                    path: 'evaluators',
                    index: true,
                    children: {
                        create: {
                            path: 'create',
                            index: true,
                            children: {},
                        },
                        view: {
                            path: 'view/:evaluatorId',
                            index: true,
                            children: {},
                        },
                        edit: {
                            path: 'edit/:evaluatorId',
                            index: true,
                            children: {},
                        },
                    },
                },
                events: {
                    path: 'events',
                    index: true,
                    children: {},
                },
                costManagement: {
                    path: 'cost-management',
                    index: true,
                    children: {
                        unpricedRequests: {
                            path: 'unpriced-requests',
                            index: true,
                            children: {},
                        },
                        pricing: {
                            path: 'pricing',
                            index: true,
                            children: {},
                        },
                        budgets: {
                            path: 'budgets',
                            index: true,
                            children: {
                                create: {
                                    path: 'create',
                                    index: true,
                                    children: {},
                                },
                                view: {
                                    path: 'view/:budgetName',
                                    index: true,
                                    children: {
                                        edit: {
                                            path: 'edit',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
                            },
                        },
                    },
                },
                newProject: {
                    path: 'newProject',
                    index: true,
                    children: {},
                },
                orgAgents: {
                    path: 'agents',
                    index: true,
                    children: {},
                },
                projectListing: {
                    path: 'projects',
                    index: true,
                    children: {},
                },
                projects: {
                    path: 'project/:projectId',
                    index: true,
                    children: {
                        events: {
                            path: 'events',
                            index: true,
                            children: {},
                        },
                        costManagement: {
                            path: 'cost-management',
                            index: true,
                            children: {
                                unpricedRequests: {
                                    path: 'unpriced-requests',
                                    index: true,
                                    children: {},
                                },
                                pricing: {
                                    path: 'pricing',
                                    index: true,
                                    children: {},
                                },
                                budgets: {
                                    path: 'budgets',
                                    index: true,
                                    children: {
                                        create: {
                                            path: 'create',
                                            index: true,
                                            children: {},
                                        },
                                        view: {
                                            path: 'view/:budgetName',
                                            index: true,
                                            children: {
                                                edit: {
                                                    path: 'edit',
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                    },
                                },
                            },
                        },
                        mcpServers: {
                            path: 'mcp-servers',
                            index: true,
                            children: {
                                add: {
                                    path: 'add',
                                    index: true,
                                    children: {},
                                },
                                view: {
                                    path: 'view/:mcpServerId',
                                    index: true,
                                    children: {
                                        edit: {
                                            path: 'edit',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
                            },
                        },
                        mcpProxies: {
                            path: 'mcp-proxies',
                            index: true,
                            children: {
                                add: {
                                    path: 'add',
                                    index: true,
                                    children: {},
                                },
                                view: {
                                    path: 'view/:proxyId',
                                    index: true,
                                    children: {
                                        edit: {
                                            path: 'edit',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
                            },
                        },
                        a2aProxies: {
                            path: 'a2a-proxies',
                            index: true,
                            children: {},
                        },
                        agentListing: {
                            path: 'agents',
                            index: true,
                            children: {},
                        },
                        edit: {
                            path: 'edit',
                            index: true,
                            children: {},
                        },
                        newAgent: {
                            path: 'newAgent',
                            index: true,
                            children: {
                                connect: {
                                    path: 'connect',
                                    index: true,
                                    children: {},
                                },
                            },
                        },
                        agents: {
                            path: 'agents/:agentId',
                            index: true,
                            children: {
                                costManagement: {
                                    path: 'cost-management',
                                    index: true,
                                    children: {},
                                },
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                                agentId: {
                                    path: 'agent-id',
                                    index: true,
                                    children: {
                                        edit: { path: 'edit', index: true, children: {} },
                                    },
                                },
                                configure: {
                                    path: 'configure',
                                    index: true,
                                    children: {
                                        llmProviders: {
                                            path: 'llm-providers',
                                            index: true,
                                            children: {
                                                view: {
                                                    path: 'view/:configId',
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                        mcpProxies: {
                                            path: 'mcp-proxies',
                                            index: true,
                                            children: {
                                                add: {
                                                    path: 'add',
                                                    index: true,
                                                    children: {},
                                                },
                                                view: {
                                                    path: 'view/:proxyId',
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                    },
                                },
                                events: {
                                    path: 'events',
                                    index: true,
                                    children: {},
                                },
                                environment: {
                                    path: "environment/:envId",
                                    index: false,
                                    children: {
                                        evaluation: {
                                            path: 'evaluation',
                                            index: true,
                                            children: {
                                                monitor: {
                                                    path: 'monitor',
                                                    index: true,
                                                    children: {
                                                        create: {
                                                            path: 'create',
                                                            index: true,
                                                            children: {},
                                                        },
                                                        view: {
                                                            path: 'view/:monitorId',
                                                            index: true,
                                                            children: {
                                                                runs: {
                                                                    path: 'runs',
                                                                    index: true,
                                                                    children: {},
                                                                },
                                                            },
                                                        },
                                                        edit: {
                                                            path: 'edit/:monitorId',
                                                            index: true,
                                                            children: {},
                                                        },
                                                        compare: {
                                                            path: 'compare/:monitorId',
                                                            index: true,
                                                            children: {},
                                                        }
                                                    },
                                                }
                                            },
                                        },
                                        security: {
                                            path: "security",
                                            index: true,
                                            children: {},
                                        },
                                        // Publishing to AI Hubs (AI Hub module): the Publish tab.
                                        publish: {
                                            path: "publish",
                                            index: true,
                                            children: {
                                                // The agent's listing on one portal: its draft,
                                                // publish and unpublish.
                                                portal: {
                                                    path: ":portalHandle",
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                        observability: {
                                            path: 'observability',
                                            index: true,
                                            children: {
                                                traces: {
                                                    path: 'traces',
                                                    index: true,
                                                    children: {},
                                                },
                                                logs: {
                                                    path: 'logs',
                                                    index: true,
                                                    children: {},
                                                },
                                                metrics: {
                                                    path: 'metrics',
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                    }
                                },
                            },
                        },
                    },
                },
            },
        },
    },
}
