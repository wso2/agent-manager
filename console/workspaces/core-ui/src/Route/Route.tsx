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

import { Suspense } from "react";
import {
  BrowserRouter,
  Routes,
  Route,
  useParams,
  useLocation,
  Outlet,
  Navigate,
  generatePath,
} from "react-router-dom";
import { OxygenLayout } from "../Layouts";
import { Protected } from "../Providers/Protected";
import { ErrorPages } from "@agent-management-platform/shared-component";
import {
  Login,
  LazyOverviewOrg,
  LazyProjectListing,
  LazyAgentListing,
  LazyOverviewProject,
  LazyOverviewComponent,
  LazyConfigureComponent,
  LazyAgentIdComponent,
  LazyLLMProvidersOrg,
  LazyMCPProxiesOrg,
  LazyMCPProxiesProject,
  LazyAddLLMProvidersComponent,
  LazyLLMProvidersComponent,
  LazyViewLLMProviderComponent,
  LazyAddLLMProvidersOrg,
  LazyViewMCPServerComponent,
  LazyGatewaysOrg,
  LazyShadowAgentDiscoveryOrg,
  LazyThunderInstancesOrg,
  LazySettingsOrg,
  LazyOrgEvents,
  LazyProjectEvents,
  LazyAgentEvents,
  LazyCostManagement,
  LazyDeploymentPipelinesOrg,
  LazyEnvironmentsOrg,
  LazyCatalogOrg,
  LazyAgentRegistryOrg,
  LazyAddNewAgent,
  LazyAddNewProject,
  LazyEditProject,
  LazyEditAgent,
  LazyBuildComponent,
  LazySecurityComponent,
  LazyDeploymentComponent,
  LazyPublishOrg,
  LazyTestComponent,
  LazyTracesComponent,
  LazyLogsComponent,
  LazyMetricsComponent,
  LazyEvalEvaluatorsOrg,
  LazyCreateEvaluatorOrg,
  LazyViewEvaluatorOrg,
  LazyEditEvaluatorOrg,
  LazyEvalMonitorsComponent,
  LazyCreateMonitorComponent,
  LazyViewMonitorComponent,
  LazyEditMonitorComponent,
  LazyCompareMonitorComponent,
} from "../pages";
import { LoadingFallback } from "../components/LoadingFallback";
import {
  relativeRouteMap,
  absoluteRouteMap,
  getBasePath,
  legacyRoutePath,
} from "@agent-management-platform/types";
import {
  useExternalPageModules,
  type ExternalPageModule,
} from "@agent-management-platform/views";
import {
  useEnvironmentFeatures,
  useFeatureFlag,
  useFeatureManagement,
  useGatewayFeatures,
  usePipelineFeatures,
} from "@agent-management-platform/feature-management";
import {
  legacyOrgRedirectPath,
  orgRouteId,
  useCostManagementEnabled,
  useListOrganizations,
  useGetProject,
  useGetAgent,
  usePageViewTracking,
  useShadowAgentsEnabled,
} from "@agent-management-platform/api-client";
import { MountPoints } from "../types";
import { LevelGate } from "../pages/LevelGate/LevelGate";
import { AgentUnsupportedNotice } from "../pages/LevelGate/subComponents/AgentUnsupportedNotice";
import { useActiveNavEntry } from "../Layouts/OxygenLayout/navigation/useNavEntries";

// Back-compat redirect: routes moved from /org/:orgId/project/:projectId/* to
// /organizations/:orgId/projects/:projectId/*. Keeps the sub-path, query and
// hash so existing deep links and bookmarks keep working.
function LegacyRouteRedirect() {
  const { pathname, search, hash } = useLocation();
  const target = legacyRoutePath(pathname);
  if (!target) {
    return <ErrorPages.NotFound />;
  }
  return <Navigate to={{ pathname: target, search, hash }} replace />;
}

// Back-compat redirect: the Identities pages (users/roles/groups) moved from
// /organizations/:orgId/identities/* to
// /organizations/:orgId/settings/identities/*. Preserve any
// trailing sub-path so existing deep links keep working.
function LegacyIdentitiesRedirect() {
  const { orgId, "*": rest } = useParams<{ orgId: string; "*": string }>();
  const base = generatePath(
    absoluteRouteMap.children.org.children.settings.children.identities.path,
    { orgId },
  );
  return <Navigate to={rest ? `${base}/${rest}` : base} replace />;
}

// Remounts the Security page on agent change so per-agent component state
// (Create-key dialog open flag, newly-issued-key banner) does not leak
// between agents when navigating via the sidebar.
function SecurityRouteElement() {
  const { agentId } = useParams();
  return <LazySecurityComponent key={agentId} />;
}
// Reports one page view per navigation.
//
// Mounted once here, inside BrowserRouter and beside Routes, rather than per
// page: a single caller means no page can be forgotten and none can
// double-report. It renders nothing and is inert unless console analytics is
// enabled — see usePageViewTracking.
function PageViewTracker() {
  const { pathname } = useLocation();
  usePageViewTracking(pathname);
  return null;
}

function GuardedOutlet({
  isLoading,
  isError,
  title,
  message,
}: {
  isLoading: boolean;
  isError: boolean;
  title: string;
  message: string;
}) {
  if (isLoading) {
    return <LoadingFallback />;
  }
  if (isError) {
    return <ErrorPages.CustomError title={title} message={message} />;
  }
  // Suspense boundary for the lazy route components rendered below this
  // guard, so every lazy import gets a loading fallback.
  return (
    <Suspense fallback={<LoadingFallback />}>
      <Outlet />
    </Suspense>
  );
}

function OrgGuard() {
  const { orgId } = useParams();
  const { pathname, search, hash } = useLocation();
  const { data, isLoading, error } = useListOrganizations();
  const orgExists = data?.organizations?.some((o) => orgRouteId(o) === orgId);
  // Old links name the org by its namespace; move them onto the handle URL.
  const legacyPath = legacyOrgRedirectPath(pathname, orgId, data?.organizations);
  if (legacyPath) {
    return <Navigate to={{ pathname: legacyPath, search, hash }} replace />;
  }
  // A failed list query is a load failure (network/server/auth), not a missing
  // org — only treat the org as "not found" when the list loaded successfully
  // but does not contain it.
  const loadFailed = !!error;
  return (
    <GuardedOutlet
      isLoading={isLoading}
      isError={loadFailed || (!isLoading && !orgExists)}
      title={
        loadFailed ? "Failed to Load Organization" : "Organization Not Found"
      }
      message={
        loadFailed
          ? "Something went wrong while loading your organizations. Please try again."
          : `The organization "${orgId}" doesn't exist or you don't have access to it.`
      }
    />
  );
}

function ProjectGuard() {
  const { orgId, projectId } = useParams();
  const { isLoading, isError } = useGetProject({
    orgName: orgId,
    projName: projectId,
  });
  return (
    <GuardedOutlet
      isLoading={isLoading}
      isError={isError}
      title="Project Not Found"
      message={`The project "${projectId}" doesn't exist or you don't have access to it.`}
    />
  );
}

function AgentGuard() {
  const { orgId, projectId, agentId } = useParams();
  const { data: agent, isLoading, isError } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  // Pages that don't apply to this kind of agent (Build on an external agent,
  // …) explain why, whether reached from the menu, a gate or a direct URL.
  const active = useActiveNavEntry();
  const reason = agent && active?.unsupportedReason?.(agent);
  if (reason && active) {
    return (
      <AgentUnsupportedNotice
        label={active.label}
        reason={reason}
        params={{ orgId, projectId, agentId }}
      />
    );
  }
  return (
    <GuardedOutlet
      isLoading={isLoading}
      isError={isError}
      title="Agent Not Found"
      message={`The agent "${agentId}" doesn't exist or you don't have access to it.`}
    />
  );
}

export function RootRouter() {
  const externalOrgPageModules = useExternalPageModules();
  // Keep the Agent ID pages unreachable by URL too, not just hidden in the nav.
  const agentIdEnabled = useFeatureFlag("enableAgentIdentity");
  const { canView: canViewEnvironments } = useEnvironmentFeatures();
  const { canView: canViewGateways } = useGatewayFeatures();
  const costManagementEnabled = useCostManagementEnabled();
  const canViewCosts =
    useFeatureManagement().hasAccess("cost_read") && costManagementEnabled;
  // Off, the Shadow Agent Discovery and agent registry routes do not exist, so a
  // direct link renders the not-found page.
  const shadowAgentsEnabled = useShadowAgentsEnabled();
  const { canView: canViewPipelines } = usePipelineFeatures();

  const { projectPageModules, orgPageModules, componentPageModules } =
    externalOrgPageModules.reduce(
      (acc, module) => {
        if (module.mountPoint === MountPoints.ProjectLevelPage) {
          acc.projectPageModules.push(module);
        } else if (module.mountPoint === MountPoints.OrgLevelPage) {
          acc.orgPageModules.push(module);
        } else if (module.mountPoint === MountPoints.ComponentLevelPage) {
          acc.componentPageModules.push(module);
        }
        return acc;
      },
      {
        projectPageModules: [] as ExternalPageModule[],
        orgPageModules: [] as ExternalPageModule[],
        componentPageModules: [] as ExternalPageModule[],
      },
    );

  // Monitor pages live under environment/:envId/evaluation/monitor; build the
  // shared prefix once instead of repeating the deep route chain per route.
  const monitorRoutes =
    relativeRouteMap.children.org.children.projects.children.agents.children
      .environment.children.evaluation.children.monitor;
  const monitorBase =
    relativeRouteMap.children.org.children.projects.children.agents.children
      .environment.children.evaluation.path +
    "/" +
    monitorRoutes.path;

  return (
    <BrowserRouter basename={getBasePath() || undefined}>
      <PageViewTracker />
      <Routes>
        <Route
          path={relativeRouteMap.children.login.path}
          element={<Login />}
        />
        {/* Back-compat: /org/:orgId/* moved to /organizations/:orgId/* */}
        <Route path="/org/*" element={<LegacyRouteRedirect />} />
        <Route
          path={"/"}
          element={
            <Protected>
              <OxygenLayout />
            </Protected>
          }
        >
          <Route
            path={relativeRouteMap.children.org.path}
            element={<OrgGuard />}
          >
            <Route index element={<LazyOverviewOrg />} />
            <Route
              path={relativeRouteMap.children.org.children.levelGate.path}
              element={<LevelGate />}
            />
            <Route
              path={relativeRouteMap.children.org.children.projectListing.path}
              element={
                <Suspense fallback={<LoadingFallback />}>
                  <LazyProjectListing />
                </Suspense>
              }
            />
            {orgPageModules.map((module) => (
              <Route
                key={module.path}
                path={module.path + "/*"}
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <module.pageComponent />
                  </Suspense>
                }
              />
            ))}
            {agentIdEnabled && (
              <Route
                path={
                  relativeRouteMap.children.org.children.thunderInstances.path +
                  "/*"
                }
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyThunderInstancesOrg />
                  </Suspense>
                }
              />
            )}
            {canViewGateways && (
              <Route
                path={relativeRouteMap.children.org.children.gateways.path + "/*"}
                element={<LazyGatewaysOrg />}
              />
            )}
            <Route
              path={
                relativeRouteMap.children.org.children.settings.path + "/*"
              }
              element={<LazySettingsOrg />}
            />
            {canViewCosts && (
              <Route
                path={relativeRouteMap.children.org.children.costManagement.path + "/*"}
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyCostManagement />
                  </Suspense>
                }
              />
            )}
            <Route
              path={relativeRouteMap.children.org.children.events.path + "/*"}
              element={
                <Suspense fallback={<LoadingFallback />}>
                  <LazyOrgEvents />
                </Suspense>
              }
            />
            {shadowAgentsEnabled && (
              <Route
                path={relativeRouteMap.children.org.children.shadowAgentDiscovery.path + "/*"}
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyShadowAgentDiscoveryOrg />
                  </Suspense>
                }
              />
            )}
            {/* Back-compat: identities pages moved under Settings → IDP Settings */}
            <Route path="identities/*" element={<LegacyIdentitiesRedirect />} />
            {/* Back-compat: project/:projectId/* moved to projects/:projectId/* */}
            <Route
              path="project/:projectId/*"
              element={<LegacyRouteRedirect />}
            />
            {canViewPipelines && (
              <Route
                path={
                  relativeRouteMap.children.org.children.deploymentPipelines
                    .path + "/*"
                }
                element={<LazyDeploymentPipelinesOrg />}
              />
            )}
            {canViewEnvironments && (
              <Route
                path={
                  relativeRouteMap.children.org.children.environments.path + "/*"
                }
                element={<LazyEnvironmentsOrg />}
              />
            )}
            <Route
              path={
                relativeRouteMap.children.org.children.llmProviders.path + "/*"
              }
              element={<LazyLLMProvidersOrg />}
            />
            <Route
              path={
                relativeRouteMap.children.org.children.mcpProxies.path + "/*"
              }
              element={<LazyMCPProxiesOrg />}
            />
            <Route
              path={
                relativeRouteMap.children.org.children.llmProviders.path +
                "/" +
                relativeRouteMap.children.org.children.llmProviders.children.add
                  .path
              }
              element={
                <Suspense fallback={<LoadingFallback />}>
                  <LazyAddLLMProvidersOrg />
                </Suspense>
              }
            />
            <Route
              path={relativeRouteMap.children.org.children.evaluators.path}
              element={<LazyEvalEvaluatorsOrg />}
            />
            <Route
              path={
                relativeRouteMap.children.org.children.evaluators.path +
                "/" +
                relativeRouteMap.children.org.children.evaluators.children
                  .create.path
              }
              element={<LazyCreateEvaluatorOrg />}
            />
            <Route
              path={
                relativeRouteMap.children.org.children.evaluators.path +
                "/" +
                relativeRouteMap.children.org.children.evaluators.children.edit
                  .path
              }
              element={<LazyEditEvaluatorOrg />}
            />
            <Route
              path={
                relativeRouteMap.children.org.children.evaluators.path +
                "/" +
                relativeRouteMap.children.org.children.evaluators.children.view
                  .path
              }
              element={<LazyViewEvaluatorOrg />}
            />
            <Route
              path={relativeRouteMap.children.org.children.catalog.path + "/*"}
              element={<LazyCatalogOrg />}
            />
            {shadowAgentsEnabled && (
              <Route
                path={relativeRouteMap.children.org.children.agentRegistry.path + "/*"}
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyAgentRegistryOrg />
                  </Suspense>
                }
              />
            )}
            <Route
              path={relativeRouteMap.children.org.children.newProject.path}
              element={
                <Suspense fallback={<LoadingFallback />}>
                  <LazyAddNewProject />
                </Suspense>
              }
            />
            <Route
              path={relativeRouteMap.children.org.children.projects.path}
              element={<ProjectGuard />}
            >
              <Route index element={<LazyOverviewProject />} />
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children
                    .levelGate.path
                }
                element={<LevelGate />}
              />
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children
                    .agentListing.path
                }
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyAgentListing />
                  </Suspense>
                }
              />
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children.edit
                    .path
                }
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyEditProject />
                  </Suspense>
                }
              />
              {projectPageModules.map((module) => (
                <Route
                  key={module.path}
                  path={module.path + "/*"}
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <module.pageComponent />
                    </Suspense>
                  }
                />
              ))}
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children
                    .mcpProxies.path + "/*"
                }
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyMCPProxiesProject />
                  </Suspense>
                }
              />
              {canViewCosts && (
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .costManagement.path + "/*"
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyCostManagement />
                    </Suspense>
                  }
                />
              )}
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children
                    .events.path + "/*"
                }
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyProjectEvents />
                  </Suspense>
                }
              />
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children
                    .newAgent.path + "/*"
                }
                element={
                  <Suspense fallback={<LoadingFallback />}>
                    <LazyAddNewAgent />
                  </Suspense>
                }
              />
              <Route
                path={
                  relativeRouteMap.children.org.children.projects.children
                    .agents.path
                }
                element={<AgentGuard />}
              >
                <Route index element={<LazyOverviewComponent />} />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.levelGate.path
                  }
                  element={<LevelGate />}
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.edit.path
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyEditAgent />
                    </Suspense>
                  }
                />
                {componentPageModules.map((module) => (
                  <Route
                    key={module.path}
                    path={module.path + "/*"}
                    element={
                      <Suspense fallback={<LoadingFallback />}>
                        <module.pageComponent />
                      </Suspense>
                    }
                  />
                ))}
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.path
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyConfigureComponent />
                    </Suspense>
                  }
                />
                {agentIdEnabled && (
                  <Route
                    path={
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.agentId.path
                    }
                    element={
                      <Suspense fallback={<LoadingFallback />}>
                        <LazyAgentIdComponent />
                      </Suspense>
                    }
                  />
                )}
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.path
                  }
                  element={<LazyLLMProvidersComponent />}
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.children
                      .add.path
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyAddLLMProvidersComponent />
                    </Suspense>
                  }
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.children
                      .edit.path
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyAddLLMProvidersComponent />
                    </Suspense>
                  }
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.llmProviders.children
                      .view.path
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyViewLLMProviderComponent />
                    </Suspense>
                  }
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.mcpProxies.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.configure.children.mcpProxies.children
                      .view.path
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyViewMCPServerComponent />
                    </Suspense>
                  }
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.build.path
                  }
                  element={<LazyBuildComponent />}
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.deployment.path
                  }
                  element={<LazyDeploymentComponent />}
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.environment.path +
                    "/" +
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.environment.children.security.path
                  }
                  element={<SecurityRouteElement />}
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.publish.path + "/*"
                  }
                  element={<LazyPublishOrg />}
                />
                {canViewCosts && (
                  <Route
                    path={
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.costManagement.path + "/*"
                    }
                    element={
                      <Suspense fallback={<LoadingFallback />}>
                        <LazyCostManagement />
                      </Suspense>
                    }
                  />
                )}
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.events.path + "/*"
                  }
                  element={
                    <Suspense fallback={<LoadingFallback />}>
                      <LazyAgentEvents />
                    </Suspense>
                  }
                />
                <Route
                  path={
                    relativeRouteMap.children.org.children.projects.children
                      .agents.children.environment.path
                  }
                >
                  <Route
                    path={
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.tryOut.path + "/*"
                    }
                    element={<LazyTestComponent />}
                  />
                  <Route
                    path={
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.observability
                        .path +
                      "/" +
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.observability
                        .children.traces.path
                    }
                    element={<LazyTracesComponent />}
                  />
                  <Route
                    path={
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.observability
                        .path +
                      "/" +
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.observability
                        .children.logs.path
                    }
                    element={<LazyLogsComponent />}
                  />
                  <Route
                    path={
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.observability
                        .path +
                      "/" +
                      relativeRouteMap.children.org.children.projects.children
                        .agents.children.environment.children.observability
                        .children.metrics.path
                    }
                    element={<LazyMetricsComponent />}
                  />
                  <Route
                    path={monitorBase}
                    element={<LazyEvalMonitorsComponent />}
                  />
                  <Route
                    path={
                      monitorBase + "/" + monitorRoutes.children.create.path
                    }
                    element={<LazyCreateMonitorComponent />}
                  />
                  <Route
                    path={monitorBase + "/" + monitorRoutes.children.edit.path}
                    element={<LazyEditMonitorComponent />}
                  />
                  <Route
                    path={
                      monitorBase + "/" + monitorRoutes.children.compare.path
                    }
                    element={<LazyCompareMonitorComponent />}
                  />
                  <Route
                    path={
                      monitorBase +
                      "/" +
                      monitorRoutes.children.view.path +
                      "/*"
                    }
                    element={<LazyViewMonitorComponent />}
                  />
                  <Route path="*" element={<ErrorPages.NotFound />} />
                </Route>

                <Route path="*" element={<ErrorPages.NotFound />} />
              </Route>

              <Route path="*" element={<ErrorPages.NotFound />} />
            </Route>
            <Route path="*" element={<ErrorPages.NotFound />} />
          </Route>
          <Route path="*" element={<ErrorPages.NotFound />} />
        </Route>
      </Routes>
    </BrowserRouter>
  );
}
