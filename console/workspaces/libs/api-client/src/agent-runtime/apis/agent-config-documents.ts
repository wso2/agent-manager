/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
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

import {
  type AgentConfigDocument,
  type AgentConfigDocumentList,
  type AgentConfigKind,
  type AgentModelConfigListResponse,
  type AgentModelConfigResponse,
  type CreateAgentModelConfigRequest,
  type EnvModelConfigRequest,
  type ProviderConfig,
  type UpdateAgentModelConfigRequest,
  agentAnnotations,
  projectOf,
} from "@agent-management-platform/types";

// The only environment a binding lives in.
export const DEFAULT_ENVIRONMENT = "default";

const API_VERSION = "ai-control-plane.choreolabs.com/v1";

// targetOf is the provider or MCP proxy a mapping binds, whichever key the caller used.
function targetOf(m?: EnvModelConfigRequest): string | undefined {
  return m?.providerName ?? m?.proxyName ?? m?.proxyId ?? m?.mcpProxyName ?? m?.mcpProxyId;
}

// defaultMapping is the default environment's mapping, or the only one given.
function defaultMapping<M>(mappings?: Record<string, M>): M | undefined {
  if (!mappings) return undefined;
  return mappings[DEFAULT_ENVIRONMENT] ?? Object.values(mappings)[0];
}

function isMcp(kind: AgentConfigKind): boolean {
  return kind === "AgentMcpConfig";
}

// withTarget puts the bound resource under the key the kind uses.
function withTarget(kind: AgentConfigKind, target: string | undefined) {
  return isMcp(kind) ? { proxyName: target } : { providerName: target };
}

// modelBindingOf is the Model a model-config mapping binds, if it binds one.
function modelBindingOf(
  kind: AgentConfigKind,
  m?: EnvModelConfigRequest,
): { modelName: string; endpointName?: string } | undefined {
  if (isMcp(kind) || !m?.modelName) return undefined;
  return { modelName: m.modelName, endpointName: m.endpointName };
}

// agentConfigDocumentFromCreateRequest turns a create request into the document a POST takes.
// It names the project and the agent, which must match the ones in the route.
export function agentConfigDocumentFromCreateRequest(
  kind: AgentConfigKind,
  project: string,
  agent: string,
  body: CreateAgentModelConfigRequest,
): AgentConfigDocument {
  const mapping = defaultMapping(body.envMappings);
  const model = modelBindingOf(kind, mapping);
  return {
    apiVersion: API_VERSION,
    kind,
    metadata: { name: body.name, annotations: agentAnnotations(project, agent) },
    // A Model binding has no per-agent configuration: the API refuses one.
    spec: model
      ? {
          description: body.description,
          ...model,
          environmentVariables: body.environmentVariables,
        }
      : {
          description: body.description,
          ...withTarget(kind, targetOf(mapping)),
          configuration: mapping?.configuration,
          environmentVariables: body.environmentVariables,
        },
  };
}

// agentConfigDocumentFromUpdateRequest applies an update request to the current document.
// It names the project and the agent, which must match the ones in the route.
export function agentConfigDocumentFromUpdateRequest(
  kind: AgentConfigKind,
  project: string,
  agent: string,
  body: UpdateAgentModelConfigRequest,
  current: AgentConfigDocument,
): AgentConfigDocument {
  const mapping = defaultMapping(body.envMappings);
  const spec = { ...current.spec };
  if (body.description !== undefined) spec.description = body.description;
  const model = modelBindingOf(kind, mapping);
  if (model || (mapping && !isMcp(kind) && spec.modelName && !targetOf(mapping))) {
    // A Model binding: switch the Model or endpoint; it never takes a configuration.
    spec.modelName = model?.modelName ?? spec.modelName;
    spec.endpointName = model ? model.endpointName : spec.endpointName;
    delete spec.providerName;
    delete spec.configuration;
  } else if (mapping) {
    const bound = isMcp(kind) ? spec.proxyName : spec.providerName;
    Object.assign(spec, withTarget(kind, targetOf(mapping) ?? bound));
    spec.configuration = mapping.configuration;
  }
  if (body.environmentVariables !== undefined) {
    spec.environmentVariables = body.environmentVariables;
  }
  return {
    apiVersion: API_VERSION,
    kind,
    metadata: {
      name: body.name ?? current.metadata.name,
      annotations: agentAnnotations(project, agent),
    },
    spec,
  };
}

// agentConfigFromDocument renders a document in the shape the pages read.
export function agentConfigFromDocument(
  doc: AgentConfigDocument,
  agentName: string,
): AgentModelConfigResponse {
  const mcp = isMcp(doc.kind);
  const target = mcp ? doc.spec.proxyName : doc.spec.providerName;
  const status = doc.status;
  const configuration: ProviderConfig = {
    providerName: target,
    ...(!mcp && doc.spec.modelName
      ? { modelName: doc.spec.modelName, endpointName: doc.spec.endpointName }
      : {}),
    providerUuid: status?.providerUuid,
    proxyUuid: status?.proxyUuid,
    proxyName: mcp ? target : status?.proxyName,
    url: status?.url,
    authInfo: status?.authInfo,
    policies: doc.spec.configuration?.policies,
    providerPolicies: status?.providerPolicies,
    resilience: doc.spec.configuration?.resilience,
    status: "active",
    ...(mcp ? { proxyId: target, mcpProxyName: target, mcpProxyId: target } : {}),
  };
  return {
    uuid: doc.metadata.uid ?? "",
    name: doc.metadata.name,
    description: doc.spec.description,
    agentId: agentName,
    type: mcp ? "mcp" : "llm",
    organizationName: "",
    projectName: projectOf(doc.metadata),
    // A binding with nothing in the default environment has no mapping; a status that only
    // carries updateTimestamp is not a binding. A Model binding names its Model.
    envMappings: target || doc.spec.modelName || status?.providerUuid || status?.proxyUuid
      || status?.proxyName
      ? { [DEFAULT_ENVIRONMENT]: { environmentName: DEFAULT_ENVIRONMENT, configuration } }
      : {},
    environmentVariables: doc.spec.environmentVariables ?? [],
    createdAt: doc.metadata.creationTimestamp ?? "",
    updatedAt: doc.status?.updateTimestamp ?? "",
  };
}

// The list endpoints' largest page (gwutil.MaxLimit).
const CONFIG_PAGE_SIZE = 100;

// listAllConfigDocuments fetches every page of an agent's config documents. The response
// carries no total (pagination.count is the page's own size), so it reads pages until one
// comes back short.
export async function listAllConfigDocuments<P>(
  listPage: (
    params: P,
    query: { limit: number; offset: number },
    getToken?: () => Promise<string>,
  ) => Promise<AgentConfigDocumentList>,
  params: P,
  getToken?: () => Promise<string>,
): Promise<AgentConfigDocumentList> {
  const docs: AgentConfigDocument[] = [];
  let first: AgentConfigDocumentList | undefined;
  for (;;) {
    const page = await listPage(params, { limit: CONFIG_PAGE_SIZE, offset: docs.length }, getToken);
    first ??= page;
    docs.push(...page.list);
    if (page.list.length < CONFIG_PAGE_SIZE) break;
  }
  return {
    count: docs.length,
    list: docs,
    pagination: { ...first.pagination, count: docs.length, limit: docs.length, offset: 0 },
  };
}

// agentConfigListFromDocuments renders a page of documents as the list the pages read.
export function agentConfigListFromDocuments(
  page: AgentConfigDocumentList,
  agentName: string,
): AgentModelConfigListResponse {
  return {
    configs: page.list.map((doc) => {
      const c = agentConfigFromDocument(doc, agentName);
      return {
        uuid: c.uuid,
        name: c.name,
        description: c.description,
        agentId: c.agentId,
        type: c.type,
        organizationName: c.organizationName,
        projectName: c.projectName,
        createdAt: c.createdAt,
        updatedAt: c.updatedAt,
        envMappings: c.envMappings,
      };
    }),
    pagination: page.pagination,
  };
}
