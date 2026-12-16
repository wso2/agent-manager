/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

// Shadow Agent Discovery: the agents AI platforms list, outside Agent
// Manager. These mirror the agent-manager-service OpenAPI schemas named
// Shadow*; the API calls a platform a "provider".

export type ShadowProvider =
  | "openai"
  | "anthropic"
  | "bedrock"
  | "google"
  | "foundry"
  /** The customer's own agent inventory: files in the Agent Manager format, uploaded. */
  | "custom"
  /** Source repository host: scanned by the scan command on the customer's machine. */
  | "github";

/**
 * runtime: an AgentCore runtime or a Google Agent Runtime engine;
 * platform_agent: any other agent object;
 * code_agent: an agent found in a repository by the source code scan.
 */
export type ShadowFindingKind = "platform_agent" | "runtime" | "code_agent";


/** pending: a source code scan waiting for its scan command to publish results. */
export type ShadowScanStatus =
  | "pending"
  | "queued"
  | "running"
  | "succeeded"
  | "partial"
  | "failed";

export type ShadowCallOutcome =
  | "ok"
  | "skipped"
  | "auth_failed"
  | "permission_denied"
  | "not_found"
  | "rate_limited"
  | "unsupported_response"
  | "failed";

export type ShadowFieldKind = "text" | "secret" | "textarea" | "list" | "checkbox" | "key_map";

export interface ShadowEndpointSpec {
  key: string;
  label: string;
  default: string;
  placeholders: string[];
  option?: string;
  /** For an endpoint with one placeholder: the list field whose items fill it (e.g. "regions"). */
  fillFrom?: string;
  /** Items of fillFrom the endpoint is not used for. */
  fillExclude?: string[];
  /** Fixed values that fill the placeholder, instead of fillFrom. */
  fillValues?: string[];
  /** Kept behind the "Advanced configuration" button. */
  advanced?: boolean;
  /** When to change the endpoint; shown under the input. */
  help?: string;
}

export interface ShadowFieldSpec {
  key: string;
  label: string;
  kind: ShadowFieldKind;
  required: boolean;
  placeholder?: string;
  help?: string;
  /**
   * Docs site path of the guide section that says where to find the value and
   * the permissions it needs, such as "/guides/shadow-agent-discovery/#openai";
   * append it to docsUrl.
   */
  docsPath?: string;
  defaultBool?: boolean;
  option?: string;
  /** Optional but recommended. */
  recommended?: boolean;
  /** A heading the field is shown under, for example "Services to scan". */
  section?: string;
  /** An optional setting kept behind the "Advanced configuration" button. */
  advanced?: boolean;
}

/** At least one of these fields must hold a credential. */
export interface ShadowCredentialChoice {
  fields: string[];
  message: string;
}

/** One thing a scan lists, and the fields or options it needs. */
export interface ShadowCapabilitySpec {
  key: string;
  title: string;
  description: string;
  signals: string[];
  needs: string[];
}

export interface ShadowPermissionSpec {
  title: string;
  /** In one or two plain sentences, what Agent Manager does with this credential or source. */
  summary?: string;
  /** What Agent Manager reads with it. */
  reads?: string[];
  /** How to create it and the permissions it needs. */
  items: string[];
  policy?: string;
  note?: string;
}

export interface ShadowProviderSpec {
  provider: ShadowProvider;
  displayName: string;
  description: string;
  endpoints: ShadowEndpointSpec[];
  fields: ShadowFieldSpec[];
  permissions: ShadowPermissionSpec[];
  docs: string[];
  credentialChoice?: ShadowCredentialChoice;
  /**
   * A source repository host (GitHub): no credential is stored, and
   * its repositories are scanned by the scan command on the customer's machine.
   */
  sourceHost?: boolean;
  capabilities: ShadowCapabilitySpec[];
  /** What a scan of the platform never reads or lists. */
  notListed?: string[];
  /** The steps to make the platform listable (Bring your own inventory). */
  setupSteps?: string[];
  /**
   * Bring your own inventory: no credential is stored, the source is never
   * scanned or tested, and its agents come from uploaded inventory files.
   */
  fileUpload?: boolean;
  /** The inventory file's fields, in order (with fileUpload). */
  inventoryFields?: ShadowInventoryField[];
}

/**
 * One field of the inventory file: the CSV/Excel column name and the JSON key.
 * labels is "team=support; region=eu" in CSV/Excel and an object in JSON.
 */
export interface ShadowInventoryField {
  name: string;
  required: boolean;
  description: string;
  example: string;
}

/** The inventory file formats Agent Manager reads and offers templates in. */
export type ShadowInventoryFormat = "json" | "csv" | "xlsx";

/** A problem with a row of an uploaded inventory file. */
export interface ShadowInventoryProblem {
  /** The spreadsheet row (the header is row 1), or the 1-based JSON array position. */
  row: number;
  message: string;
  /** True: the row was left out; false: the agent was saved with a warning. */
  leftOut: boolean;
}

/** POST .../connections/{connectionId}/inventory: what the uploaded file gave. */
export interface ShadowInventoryUploadResponse {
  /** The scan that recorded the upload; its agents are the file's. */
  scan: ShadowScanResponse;
  agentsRead: number;
  agentsSaved: number;
  leftOut: number;
  /** At most 50. */
  problems: ShadowInventoryProblem[];
  /** How many problems there were, before the 50 cap. */
  problemCount: number;
  /** Columns or keys not in the format; they are not stored. */
  ignoredColumns: string[];
}

/** One kind of evidence that a platform lists an agent. */
export interface ShadowSignalDefinition {
  code: string;
  provider: string;
  name: string;
  /** The listing call and the exact condition, in the platform's field names. */
  condition: string;
}

export interface ShadowProviderListResponse {
  providers: ShadowProviderSpec[];
  signals: ShadowSignalDefinition[];
}

export type ShadowSettingValue = string | boolean | string[] | Record<string, string>;

export interface ShadowConnectionRequest {
  name: string;
  provider: ShadowProvider;
  endpoints?: Record<string, string>;
  settings: Record<string, ShadowSettingValue>;
  /** On update: optional secret fields whose stored value is removed. */
  removeSecrets?: string[];
}

/**
 * A connection form to test before it is saved: a new connection, or the
 * unsaved changes to a saved one (connectionId), whose stored secrets fill the
 * empty secret fields. Nothing is stored.
 */
export interface ShadowConnectionTestRequest {
  connectionId?: string;
  name?: string;
  provider: ShadowProvider;
  endpoints?: Record<string, string>;
  settings: Record<string, ShadowSettingValue>;
  /** With connectionId: optional secret fields whose stored value is not used. */
  removeSecrets?: string[];
}

export interface ShadowConnectionCheck {
  name: string;
  outcome: ShadowCallOutcome | string;
  message?: string;
  unlocks?: string[];
}

export interface ShadowConnectionTest {
  ok: boolean;
  checks: ShadowConnectionCheck[];
}

export interface ShadowConnectionResponse {
  id: string;
  name: string;
  provider: ShadowProvider;
  endpoints: Record<string, string>;
  settings: Record<string, unknown>;
  secretHints: Record<string, string>;
  endpointWarnings: string[];
  lastTestedAt?: string;
  lastTest?: ShadowConnectionTest;
  /** Bring your own inventory: when a file was last uploaded successfully. */
  lastUploadAt?: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface ShadowConnectionListResponse {
  connections: ShadowConnectionResponse[];
}

export interface ShadowScanCallResult {
  call: string;
  outcome: ShadowCallOutcome;
  message?: string;
  items: number;
}

export interface ShadowScanConnectionResult {
  connectionId: string;
  /** May be empty while the connection is queued. */
  connectionName: string;
  /** May be empty while the connection is queued. */
  provider: string;
  /**
   * While the scan is queued or running: "queued" (not started) or "running";
   * otherwise how the connection's scan ended (ok, partial, failed...).
   */
  outcome: string;
  message?: string;
  findingsCount: number;
  /**
   * The provider calls finished so far. While the connection is being scanned
   * (outcome "running") the last one is the latest step done.
   */
  calls: ShadowScanCallResult[];
  /** When the scan of this connection started. */
  startedAt?: string;
  /** When the scan of this connection finished. */
  finishedAt?: string;
  /** Repositories a source code scan scanned. Only on GET a scan, never the list. */
  scannedRepositories?: string[];
  /** Repositories a source code scan could not scan. Only on GET a scan, never the list. */
  failedRepositories?: ShadowScanFailedRepository[];
}

/** A repository a source code scan could not scan, and why. */
export interface ShadowScanFailedRepository {
  name: string;
  message: string;
}

/** Generate command for a GitHub connection. */
export interface ShadowRunnerScanRequest {
  /** Send matches the rules cannot prove to the customer's LLM for review. */
  aiReview: boolean;
  /**
   * The command may upload its results with a one-hour scan token. Off, no
   * token is issued and the results file is uploaded from the console.
   */
  directUpload?: boolean;
}

/**
 * The pending scan and the parts of the command that runs it; the console
 * composes the command. The token is shown once and never cached.
 */
export interface ShadowRunnerScanResponse {
  scanId: string;
  /** The scan token the command uploads results with; only with directUpload. */
  token?: string;
  /** When the scan token expires (1 hour); only with directUpload. */
  expiresAt?: string;
  /** The Agent Manager address the scanner publishes to. */
  ampUrl: string;
  /** The scanner container image. */
  image: string;
}

export interface ShadowScanRequest {
  /** The connections to scan; every connection when empty. */
  connectionIds?: string[];
}

export interface ShadowScanResponse {
  id: string;
  status: ShadowScanStatus;
  connectionIds: string[];
  results: ShadowScanConnectionResult[];
  findingsCount: number;
  requestedBy: string;
  startedAt?: string;
  finishedAt?: string;
  createdAt: string;
  /** Recorded by an inventory file upload, not a scan; summary.latestScan excludes these. */
  inventoryUpload?: boolean;
  /** Set only when the scan's results come in parts: how many parts are in so far. */
  partsReceived?: number;
  /** Set only when the scan's results come in parts: how many parts there are. */
  partsTotal?: number;
}

/** GET .../scans: one page of scans, newest first. */
export interface ShadowScanListResponse {
  scans: ShadowScanResponse[];
  /** How many scans the organization has. */
  total: number;
  limit: number;
  offset: number;
}

/** GET .../scans paging: limit 1 to 100 (the server's default is 20), offset from 0. */
export interface ShadowScanListQuery {
  limit?: number;
  offset?: number;
}

/** DELETE .../scans: how many finished scans were deleted. */
export interface ShadowScanClearResponse {
  deleted: number;
}

/** DELETE .../findings: how many agents were deleted. */
export interface ShadowFindingClearResponse {
  deleted: number;
}

export interface ShadowAgentSummary {
  /** The agents found that their platforms still list, each agent once. */
  totalFindings: number;
  byProvider: Record<string, number>;
  /** How many of those agents are onboarded as external agents. */
  onboarded: number;
  connections: number;
  latestScan?: ShadowScanResponse;
}

export interface ShadowOwnerHint {
  name?: string;
  email?: string;
  username?: string;
  type?: string;
  source?: string;
  createdAt?: string;
}

/** One connection that found an agent: the agent's finding in that connection. */
export interface ShadowFindingSource {
  findingId: string;
  connectionId: string;
  connectionName: string;
  present: boolean;
}

/**
 * One agent a platform lists, shown once however many connections found it:
 * its finding in the connection that saw it last, and every connection in foundBy.
 */
export interface ShadowFindingSummary {
  id: string;
  connectionId: string;
  connectionName: string;
  provider: ShadowProvider;
  kind: ShadowFindingKind;
  /** The platform's own ID of the agent (agent ID, ARN or resource name). */
  externalId: string;
  displayName: string;
  /** Where the agent lives at the platform (project, workspace, region or location). */
  scope: string;
  /** The agent's state as its platform reports it. */
  state: string;
  /** Who created the agent, only when its platform's listing says so. */
  ownerHint: ShadowOwnerHint;
  providerCreatedAt?: string;
  firstSeenAt: string;
  lastSeenAt: string;
  /**
   * False once a complete listing of its connection no longer returns the agent. It then
   * keeps only its name, scope, sightings, onboarding link and reviewedBy.
   */
  present: boolean;
  /**
   * When an admin deleted the agent; null otherwise. Only a scan's agent list (scanId)
   * returns a deleted agent, with its name, scope, sightings and reviewedBy only.
   */
  deletedAt?: string | null;
  /** Every connection that found the agent, other than those where it was deleted. */
  foundBy: ShadowFindingSource[];
  /** Whether the agent is onboarded as an external agent. */
  onboarded: boolean;
  /** The project and name of the external agent it was onboarded as. */
  linkedProject?: string;
  linkedAgent?: string;
  onboardedAt?: string;
  /** For code agents, who confirmed the agent; absent for other kinds. */
  reviewedBy?: ShadowReviewedBy;
}

/** Who confirmed a code agent: the scan's rules or AI review. */
export type ShadowReviewedBy = "rules" | "ai_review";

export interface ShadowFindingListResponse {
  findings: ShadowFindingSummary[];
  total: number;
  limit: number;
  offset: number;
}

export interface ShadowFindingListQuery {
  /** A platform. */
  provider?: string;
  /** "true": only onboarded agents; "false": only the others. */
  onboarded?: "true" | "false";
  connectionId?: string;
  /**
   * Keep the agents this scan found, also those no longer found or deleted; without it,
   * only the agents still listed.
   */
  scanId?: string;
  search?: string;
  limit?: number;
  offset?: number;
}

/** Evidence that a platform lists the agent. */
export interface ShadowFindingSignal {
  code: string;
  name: string;
  source: string;
  condition: string;
  observed: Record<string, unknown>;
  detectedAt: string;
}

export interface ShadowFindingRelation {
  findingId: string;
  relation: string;
  reason?: string;
  displayName?: string;
  provider?: string;
}

export interface ShadowFindingDetail extends ShadowFindingSummary {
  /** What the platform's agent listing reports (allow-listed fields only). */
  attributes: Record<string, unknown>;
  /** Agents on other platforms that may be the same agent. */
  related: ShadowFindingRelation[];
  signals: ShadowFindingSignal[];
  /** Who onboarded the agent. */
  onboardedBy?: string;
}

/** POST .../findings/{findingId}/onboarding: the registered external agent. */
export interface ShadowOnboardingRequest {
  projectName: string;
  agentName: string;
}

/**
 * Values that prefill the platform-hosted agent form, passed in router state
 * (`agentSourceSeed`) when a code agent found by a scan is deployed. No secrets.
 */
export interface AgentSourceSeed {
  displayName: string;
  name: string;
  description: string;
  repositoryUrl: string;
  branch: string;
  appPath: string;
  language: "python" | "ballerina" | "docker";
  /** The found agent to link the created agent to. */
  shadowFinding?: { orgName: string; findingId: string };
}

/** Router state of the platform-hosted agent form when opened from a found agent. */
export interface AgentSourceSeedState {
  from?: string;
  agentSourceSeed?: AgentSourceSeed;
}

/** The format name of the results file the scan command saves. */
export const SHADOW_SCAN_RESULTS_FORMAT = "amp-shadow-scan-results";

/** A repository the scan command could not scan, as it uploads it. */
export interface ShadowScanResultsFailedRepository {
  name: string;
  reason: string;
}

/** One piece of evidence of an uploaded code agent. */
export interface ShadowScanResultsSignal {
  code: string;
  source: string;
  observed: Record<string, unknown>;
}

/** One confirmed code agent, as the scan command uploads it. */
export interface ShadowScanResultsAgent {
  externalId: string;
  name: string;
  repository: string;
  attributes: Record<string, unknown>;
  evidence: ShadowScanResultsSignal[];
}

/**
 * The results of a source code scan: the body the scan command uploads. Results
 * too large for one body come in parts: each part repeats the repositories and
 * `complete`, and holds some of the agents. part, parts and resultsId are
 * either all set or none.
 */
export interface ShadowScanResults {
  complete: boolean;
  scannedRepositories: string[];
  failedRepositories: ShadowScanResultsFailedRepository[];
  agents: ShadowScanResultsAgent[];
  /** This part's number, 1 to parts. */
  part?: number;
  /** How many parts the results come in, 1 to 8. */
  parts?: number;
  /** The same in every part of one run of the scan command. */
  resultsId?: string;
}

/** What the results file says about itself; for display only. */
export interface ShadowScanResultsSummary {
  organization?: string;
  repositoriesScanned?: number;
  repositoriesFailed?: number;
  agents?: number;
}

/**
 * The results file the scan command saves (results-<scanId>.json). Version 1
 * holds all the results; version 2 holds one part of them, with part, parts
 * and resultsId set.
 */
export interface ShadowScanResultsFile {
  format: typeof SHADOW_SCAN_RESULTS_FORMAT;
  version: 1 | 2;
  scanId: string;
  createdAt?: string;
  summary?: ShadowScanResultsSummary;
  results: ShadowScanResults;
}

/** The answer to uploaded scan results. */
export interface ShadowScanResultsUploadResponse {
  scanId: string;
  /** The scan's status: pending while some parts are still missing. */
  status: ShadowScanStatus;
  /** The scan's agents saved so far. */
  findingsCount: number;
  /** Set when the results come in parts: how many parts are in so far. */
  partsReceived?: number;
  /** Set when the results come in parts: how many parts there are. */
  partsTotal?: number;
}
