/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
            path: '/organizations/:orgId',
            index: true,
            children: {
                // Left-menu item opened at a level it does not live at.
                levelGate: {
                    path: 'go/:navKey',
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
                gateways: {
                    path: 'gateways',
                    index: true,
                    children: {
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
                shadowAgentDiscovery: {
                    path: 'shadow-agent-discovery',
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
                deploymentPipelines: {
                    path: 'deployment-pipelines',
                    index: true,
                    children: {
                        view: {
                            path: ':pipelineName',
                            index: true,
                            children: {},
                        },
                    },
                },
                environments: {
                    path: 'environments',
                    index: true,
                    children: {
                        view: {
                            path: ':envName',
                            index: true,
                            children: {
                                edit: {
                                    path: 'edit',
                                    index: true,
                                    children: {},
                                },
                                identityProvider: {
                                    path: 'identity-provider',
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
                        kindDetails: {
                            path: "kind/:kindId",
                            index: true,
                            children: {}
                        }
                    },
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
                agentRegistry: {
                    path: 'agent-registry',
                    index: true,
                    children: {
                        // Own param names: the layout reads :projectId and :agentId to
                        // show the project and agent menus, which this org page must not.
                        agent: {
                            path: 'projects/:registryProjectId/agents/:registryAgentId',
                            index: true,
                            children: {},
                        },
                        // A shadow agent: no project, so it is found by its discovery finding.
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
                newProject: {
                    path: 'newProject',
                    index: true,
                    children: {},
                },
                projectListing: {
                    path: 'projects',
                    index: true,
                    children: {},
                },
                projects: {
                    path: 'projects/:projectId',
                    index: true,
                    children: {
                        // Left-menu item opened at a level it does not live at.
                        levelGate: {
                            path: 'go/:navKey',
                            index: true,
                            children: {},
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
                                create: {
                                    path: 'create',
                                    index: true,
                                    children: {
                                        catalog: {
                                            path: 'catalog',
                                            index: true,
                                            children: {
                                                withKind: {
                                                    path: ':kindId',
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                        source: {
                                            path: 'source',
                                            index: true,
                                            children: {},
                                        },
                                    },
                                },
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
                                // Left-menu item opened at a level it does not live at.
                                levelGate: {
                                    path: 'go/:navKey',
                                    index: true,
                                    children: {},
                                },
                                edit: {
                                    path: 'edit',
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
                                        budgets: {
                                            path: 'budgets',
                                            index: true,
                                            children: {
                                                view: {
                                                    path: 'view/:budgetName',
                                                    index: true,
                                                    children: {},
                                                },
                                            },
                                        },
                                    },
                                },
                                agentId: {
                                    path: 'agent-id',
                                    index: true,
                                    children: {},
                                },
                                configure: {
                                    path: 'configure',
                                    index: true,
                                    children: {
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
                                                    path: 'view/:configId',
                                                    index: true,
                                                    children: {},
                                                },
                                                edit: {
                                                    path: 'edit/:configId',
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
                                build: {
                                    path: 'build',
                                    index: true,
                                    children: {},
                                },
                                events: {
                                    path: 'events',
                                    index: true,
                                    children: {},
                                },
                                deployment: {
                                    path: "deployment",
                                    index: true,
                                    children: {},
                                },
                                publish: {
                                    path: "publish",
                                    index: true,
                                    children: {
                                        createNewVersion: {
                                            path: 'create-new-version',
                                            index: true,
                                            children: {},
                                        },
                                        editKind: {
                                            path: 'edit-kind',
                                            index: true,
                                            children: {},
                                        },
                                        versionDetails: {
                                            path: 'version-details/:versionId',
                                            index: true,
                                            children: {},
                                        },
                                    },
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
                                        deploy: {
                                            path: 'deploy',
                                            index: true,
                                            children: {},
                                        },
                                        security: {
                                            path: "security",
                                            index: true,
                                            children: {},
                                        },
                                        tryOut: {
                                            path: 'tryOut',
                                            index: true,
                                            children: {
                                                api: {
                                                    path: 'api',
                                                    index: true,
                                                    children: {},
                                                },
                                                chat: {
                                                    path: 'chat',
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
