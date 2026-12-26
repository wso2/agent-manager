// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package audit

// Domain actions for the operations that warrant a semantic record.
//
// These deliberately use the same names the coverage tier derives for the
// corresponding routes (see actionOverrides in policy.go), so that "who
// deployed agent X" is one query whether the call arrived over REST, MCP or an
// internal API. Changing a name here without changing it there splits the trail
// in two.
const (
	// Credentials.
	ActionAPIKeyCreate    Action = "api-key:create"
	ActionAPIKeyRotate    Action = "api-key:rotate"
	ActionAPIKeyRevoke    Action = "api-key:revoke"
	ActionAPIKeyIssueTest Action = "api-key:issue-test"

	// Key managers: the OAuth2 authorization servers where the platform registers clients, and the
	// credential it presents to do so.
	ActionKeyManagerCreate Action = "key-manager:create"
	ActionKeyManagerUpdate Action = "key-manager:update"
	ActionKeyManagerDelete Action = "key-manager:delete"

	// OAuth2 keys: OAuth2 clients on a key manager, and the access tokens issued with them.
	ActionOAuth2KeyCreate        Action = "oauth2-key:create"
	ActionOAuth2KeyUpdate        Action = "oauth2-key:update"
	ActionOAuth2KeyDelete        Action = "oauth2-key:delete"
	ActionOAuth2KeyGenerateToken Action = "oauth2-key:generate-token"
	// ActionOAuth2KeyRotateRegistrationToken records that a call on a key's client (a read, an update, a
	// delete or a token request) rotated or dropped its stored RFC 7592 registration token.
	ActionOAuth2KeyRotateRegistrationToken Action = "oauth2-key:rotate-registration-token"
	// ActionAPIKeySync is a data-plane gateway pulling the key material it is
	// entitled to. Recorded because a compromised gateway credential harvesting
	// keys looks exactly like a legitimate sync until you can see who pulled
	// what and when it started.
	ActionAPIKeySync Action = "api-key:sync"

	ActionGitSecretCreate Action = "git-secret:create"
	ActionGitSecretDelete Action = "git-secret:delete"

	ActionGatewayTokenRotate Action = "gateway-token:rotate"
	ActionGatewayTokenRevoke Action = "gateway-token:revoke"

	ActionAgentTokenMint              Action = "agent-token:mint"
	ActionAgentTokenRegenerateTracing Action = "agent-token:regenerate-tracing"

	ActionAgentIdentityProvision         Action = "agent-identity:provision"
	ActionAgentIdentityRegenerateSecret  Action = "agent-identity:regenerate-secret"
	ActionAgentIdentityRevokeSecret      Action = "agent-identity:revoke-secret"
	ActionAgentIdentityRetryProvisioning Action = "agent-identity:retry-provisioning"

	ActionServiceAccountConfigure Action = "service-account:configure"
	ActionServiceAccountRemove    Action = "service-account:remove"

	ActionThunderURLSet    Action = "thunder-url:set"
	ActionThunderURLDelete Action = "thunder-url:delete"

	// An event destination decides where event data leaves the platform and
	// may hold a secret (a webhook's signing secret, a service URL's token).
	ActionEventDestinationCreate       Action = "event-destination:create"
	ActionEventDestinationUpdate       Action = "event-destination:update"
	ActionEventDestinationDelete       Action = "event-destination:delete"
	ActionEventDestinationRotateSecret Action = "event-destination:rotate-secret"
	ActionEventDestinationTest         Action = "event-destination:test"

	// Shadow Agent Discovery. A connection holds a platform credential (an API
	// key, a client secret, an access key or a service account key), so its
	// lifecycle is a credential operation. Scans and reviews change no
	// credential.
	ActionShadowConnectionCreate Action = "shadow-connection:create"
	ActionShadowConnectionUpdate Action = "shadow-connection:update"
	ActionShadowConnectionDelete Action = "shadow-connection:delete"
	ActionShadowConnectionTest   Action = "shadow-connection:test"
	ActionShadowScanCreate       Action = "shadow-scan:create"
	ActionShadowScanClear        Action = "shadow-scan:clear"
	ActionShadowScanCancel       Action = "shadow-scan:cancel"
	ActionShadowScanDelete       Action = "shadow-scan:delete"
	ActionShadowFindingOnboard   Action = "shadow-finding:onboard"
	ActionShadowFindingDelete    Action = "shadow-finding:delete"
	ActionShadowFindingClear     Action = "shadow-finding:clear"
	// A source code scan command: a pending scan and the organization-scoped
	// scan token (amp:shadow-agent:publish) the command publishes with.
	ActionShadowScanTokenIssue Action = "shadow-scan-token:issue"
	// ActionShadowScanPublish is a source code scan command publishing the
	// code agents it found, with its scan token, or a signed-in user
	// uploading its results file from the console.
	ActionShadowScanPublish Action = "shadow-scan:publish"
	// ActionShadowInventoryUpload is a signed-in user uploading a Bring your
	// own inventory file: a finished scan of the connection whose agents
	// replace the ones it listed before.
	ActionShadowInventoryUpload Action = "shadow-inventory:upload"

	// An event subscription decides which events are sent to a destination.
	ActionEventSubscriptionCreate Action = "event-subscription:create"
	ActionEventSubscriptionUpdate Action = "event-subscription:update"
	ActionEventSubscriptionDelete Action = "event-subscription:delete"

	// Identity and privilege. These are the escalation path: a record that says
	// only "a role was updated" is useless, so each names what actually changed.
	ActionRoleGrantPermission  Action = "role:grant-permission"
	ActionRoleRevokePermission Action = "role:revoke-permission"
	ActionRoleAssign           Action = "role:assign"
	ActionRoleUnassign         Action = "role:unassign"

	ActionGroupAddMember    Action = "group:add-member"
	ActionGroupRemoveMember Action = "group:remove-member"

	ActionUserInvite Action = "user:invite"
	ActionUserCreate Action = "user:create"
	ActionUserUpdate Action = "user:update"
	ActionUserDelete Action = "user:delete"

	// Read actions. Declared so every MCP tool can name what it does; they are
	// classified as reads and therefore not recorded, matching the REST policy
	// of auditing only credential-disclosing GETs.
	ActionAgentRead       Action = "agent:read"
	ActionProjectRead     Action = "project:read"
	ActionEnvironmentRead Action = "environment:read"

	// Connections: LLM providers and MCP proxies. Each equals the action the
	// REST route for the same operation derives from its gating permission.
	ActionLLMProviderRead   Action = "llm-provider:read"
	ActionLLMProviderUpdate Action = "llm-provider:update"
	ActionMCPServerRead     Action = "mcp-server:read"

	// Binding a model or MCP config to an agent; the REST routes are gated by
	// agent:update alone, so that is the action they derive.
	ActionAgentUpdate Action = "agent:update"

	// Agent lifecycle.
	ActionAgentCreate                Action = "agent:create"
	ActionProjectCreate              Action = "project:create"
	ActionAgentBuild                 Action = "agent:build"
	ActionAgentDeploy                Action = "agent:deploy"
	ActionAgentPromote               Action = "agent:promote"
	ActionAgentChangeDeploymentState Action = "agent:change-deployment-state"
	ActionAgentDelete                Action = "agent:delete"
	ActionProjectDelete              Action = "project:delete"
	// ActionAgentRestart is a write to an agent's environment variables that
	// rolls its pods. It carries the correlation ID of whatever caused it (a
	// config change, an identity provisioned, an MCP server update), so the
	// restart groups with its cause.
	ActionAgentRestart Action = "agent:restart"

	// Agent configuration (model and MCP configs attached to an agent).
	ActionAgentConfigCreate Action = "agent-config:create"
	ActionAgentConfigUpdate Action = "agent-config:update"
	ActionAgentConfigDelete Action = "agent-config:delete"

	// A2A agent card source (external agents).
	ActionAgentSetCardSource    Action = "agent:set-card-source"
	ActionAgentRemoveCardSource Action = "agent:remove-card-source"

	// A2A proxy (external agents published through the ingress gateway).
	ActionAgentSetA2AProxy    Action = "agent:set-a2a-proxy"
	ActionAgentRemoveA2AProxy Action = "agent:remove-a2a-proxy"

	// Platform: gateways and their trust configuration.
	ActionGatewayCreate                 Action = "gateway:create"
	ActionGatewayUpdate                 Action = "gateway:update"
	ActionGatewayDelete                 Action = "gateway:delete"
	ActionGatewayAssignEnvironment      Action = "gateway:assign-environment"
	ActionGatewayUnassignEnvironment    Action = "gateway:unassign-environment"
	ActionGatewaySetIdentityProvider    Action = "gateway:set-identity-provider"
	ActionGatewayRemoveIdentityProvider Action = "gateway:remove-identity-provider"
	ActionGatewayPushManifest           Action = "gateway:push-manifest"

	// A gateway's startup sync: fetching its deployments, secrets resolved, and
	// asking which artifacts still exist.
	ActionDeploymentSync      Action = "deployment:sync"
	ActionArtifactCheckExists Action = "artifact:check-exists"

	// Score publishing by the evaluation job.
	ActionMonitorScorePublish Action = "monitor-score:publish"

	// A source build's workload step publishing the Workload it generated, through
	// the build publisher endpoint, and the organization-scoped build token that
	// authorizes it.
	ActionBuildWorkloadPublish Action = "build-workload:publish"
	ActionBuildTokenIssue      Action = "build-token:issue"

	// Monitors: scheduled evaluations that read agent traces and call an LLM
	// judge, so starting or rerunning one spends money and reads data.
	ActionMonitorCreate  Action = "monitor:create"
	ActionMonitorUpdate  Action = "monitor:update"
	ActionMonitorDelete  Action = "monitor:delete"
	ActionMonitorStart   Action = "monitor:start"
	ActionMonitorStop    Action = "monitor:stop"
	ActionMonitorRerun   Action = "monitor:rerun"
	ActionMonitorRunFail Action = "monitor:run-failed"

	// System-initiated work. Recorded when it changes state, not on every tick.
	ActionSystemAgentIdentityProvisioned Action = "system:agent-identity-provisioned"
	ActionSystemAgentIdentityExhausted   Action = "system:agent-identity-exhausted"
)

// APIKeyOwner names the kind of resource an API key belongs to. Every API-key
// route shares one permission and one action, so without this the trail cannot
// tell an agent key from an LLM-provider key.
const (
	APIKeyOwnerAgent       = "agent"
	APIKeyOwnerLLMProvider = "llm-provider"
	APIKeyOwnerLLMProxy    = "llm-proxy"
	APIKeyOwnerModelConfig = "model-config"
	APIKeyOwnerMCPConfig   = "mcp-config"
	APIKeyOwnerMCPProxy    = "mcp-proxy"
)

// Resource type names used in records. Kept as constants so a query written
// against one emit site matches every other.
const (
	ResourceAPIKey            = "api-key"
	ResourceKeyManager        = "key-manager"
	ResourceOAuth2Key         = "oauth2-key"
	ResourceGitSecret         = "git-secret"
	ResourceGateway           = "gateway"
	ResourceGatewayToken      = "gateway-token"
	ResourceAgent             = "agent"
	ResourceRole              = "role"
	ResourceGroup             = "group"
	ResourceUser              = "user"
	ResourceAgentIdentity     = "agent-identity"
	ResourceEnvironment       = "environment"
	ResourceServiceAccount    = "service-account"
	ResourceThunderURL        = "thunder-url"
	ResourceEventDestination  = "event-destination"
	ResourceEventSubscription = "event-subscription"
	ResourceShadowConnection  = "shadow-connection"
	ResourceShadowFinding     = "shadow-finding"
	ResourceBuildToken        = "build-token"
)

// class, severity and permitted detail keys next to the action itself keeps the
// three from drifting apart.
//
//nolint:gochecknoinits // The registry is package state; declaring each action's
func init() {
	// Credential lifecycle. All critical: these grant or withdraw access.
	// A key manager decides where the platform registers OAuth2 clients and with which credential.
	// secretChanged says whether a new provisioning credential was stored, never its value.
	keyManagerFields := map[string]FieldKind{
		"keyManagerHandle":     KindIdentifier,
		"displayName":          KindName,
		"type":                 KindEnum,
		"authMethod":           KindEnum,
		"tokenEndpoint":        KindURL,
		"registrationEndpoint": KindURL,
		"secretChanged":        KindFlag,
		// The identity the platform acts as at the identity server, for client credentials or basic
		// authentication. Neither is a secret, and a change of either needs the secret again.
		"provisioningClientId": KindIdentifier,
		"provisioningUsername": KindIdentifier,
		// The trust inputs: jwksUri says where the signing keys are fetched from, jwksSkipTlsVerify
		// whether that fetch validates the certificate.
		"issuer":            KindName,
		"jwksUri":           KindURL,
		"jwksSkipTlsVerify": KindFlag,
	}
	registerCredential(ActionKeyManagerCreate, keyManagerFields)
	registerCredential(ActionKeyManagerUpdate, keyManagerFields)
	registerCredential(ActionKeyManagerDelete, keyManagerFields)

	// An OAuth2 key is a client registered at a key manager; its secret and tokens are never recorded.
	registerCredential(ActionOAuth2KeyCreate, map[string]FieldKind{
		"keyHandle":        KindIdentifier,
		"displayName":      KindName,
		"keyManagerHandle": KindIdentifier,
		"consumerKey":      KindIdentifier,
		// On the outcome record of a client registered but not saved: deleted (removed at the key
		// manager again), failed (left there, orphaned) or skipped (another key's client, kept).
		"rollback": KindEnum,
	})
	registerCredential(ActionOAuth2KeyUpdate, map[string]FieldKind{
		"keyHandle":        KindIdentifier,
		"displayName":      KindName,
		"keyManagerHandle": KindIdentifier,
		"consumerKey":      KindIdentifier,
		// The name the update saved, on its successful outcome only; displayName is the name before.
		"appliedDisplayName": KindName,
	})
	registerCredential(ActionOAuth2KeyDelete, map[string]FieldKind{
		"keyHandle":        KindIdentifier,
		"displayName":      KindName,
		"keyManagerHandle": KindIdentifier,
		"consumerKey":      KindIdentifier,
		// Only the platform's record was deleted; the client stays at the key manager.
		"clientKept": KindFlag,
		// On the outcome record, what happened to the client: confirmed (the key manager deleted it,
		// or answered that it is gone), detached (the record alone was removed, on purpose), pending
		// (the key manager accepted the delete for later) or unconfirmed (not known; the key is kept).
		"deletion": KindIdentifier,
	})
	registerCredential(ActionOAuth2KeyGenerateToken, map[string]FieldKind{
		"keyHandle":        KindIdentifier,
		"displayName":      KindName,
		"keyManagerHandle": KindIdentifier,
		"consumerKey":      KindIdentifier,
		"scopes":           KindNameList,
		"resources":        KindURIList,
	})
	registerCredential(ActionOAuth2KeyRotateRegistrationToken, map[string]FieldKind{
		"keyHandle":        KindIdentifier,
		"displayName":      KindName,
		"keyManagerHandle": KindIdentifier,
		"consumerKey":      KindIdentifier,
		"change":           KindEnum,
	})

	registerCredential(ActionAPIKeyCreate, map[string]FieldKind{
		"ownerType":        KindEnum,
		"ownerName":        KindName,
		"keyName":          KindName,
		"gatewayCount":     KindCount,
		"gatewayConnected": KindFlag,
		"expiresAt":        KindName,
	})
	registerCredential(ActionAPIKeyRotate, map[string]FieldKind{
		"ownerType":        KindEnum,
		"ownerName":        KindName,
		"keyName":          KindName,
		"gatewayCount":     KindCount,
		"gatewayConnected": KindFlag,
		"expiresAt":        KindName,
	})
	registerCredential(ActionAPIKeyRevoke, map[string]FieldKind{
		"ownerType":    KindEnum,
		"ownerName":    KindName,
		"keyName":      KindName,
		"gatewayCount": KindCount,
	})
	// Test keys are short-lived and scoped to one console session, so they are
	// recorded at a lower severity than a real key issue.
	Register(ActionAPIKeyIssueTest, ClassCredential, SeverityNotice)
	RegisterDetailSchema(ActionAPIKeyIssueTest, map[string]FieldKind{
		"ownerType": KindEnum,
		"ownerName": KindName,
		"keyName":   KindName,
		"expiresAt": KindName,
		"rotated":   KindFlag,
	})

	// A read, not a change, so it is a notice rather than critical.
	Register(ActionAPIKeySync, ClassRead, SeverityNotice)
	RegisterDetailSchema(ActionAPIKeySync, map[string]FieldKind{
		"keyCount": KindCount,
	})

	registerCredential(ActionGitSecretCreate, map[string]FieldKind{
		"secretType": KindEnum,
		// The username is recorded; the password never reaches this package.
		"username": KindName,
	})
	registerCredential(ActionGitSecretDelete, nil)

	registerCredential(ActionGatewayTokenRotate, map[string]FieldKind{
		"gatewayName": KindName,
		"tokenId":     KindIdentifier,
		"expiresAt":   KindName,
	})
	registerCredential(ActionGatewayTokenRevoke, map[string]FieldKind{
		"gatewayName": KindName,
		"tokenId":     KindIdentifier,
	})

	registerCredential(ActionAgentTokenMint, map[string]FieldKind{
		"agentName": KindName,
		"expiresIn": KindCount,
	})
	registerCredential(ActionAgentTokenRegenerateTracing, map[string]FieldKind{
		"agentName": KindName,
	})

	registerCredential(ActionAgentIdentityProvision, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		"clientId":    KindIdentifier,
		// True when the binding already existed, so no new credential was issued.
		"alreadyExisted": KindFlag,
	})
	registerCredential(ActionAgentIdentityRegenerateSecret, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		"clientId":    KindIdentifier,
	})
	registerCredential(ActionAgentIdentityRevokeSecret, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		"clientId":    KindIdentifier,
	})
	registerCredential(ActionAgentIdentityRetryProvisioning, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
	})

	registerCredential(ActionServiceAccountConfigure, map[string]FieldKind{
		"environment": KindName,
		"clientId":    KindIdentifier,
	})
	registerCredential(ActionServiceAccountRemove, map[string]FieldKind{
		"environment": KindName,
	})

	// A destination is recorded as scheme and host only, since a URL path is
	// often a credential. Secrets never reach the record.
	eventDestinationFields := map[string]FieldKind{
		"kind":         KindEnum,
		"destination":  KindURL,
		"availability": KindEnum,
		"projects":     KindNameList,
	}
	registerCredential(ActionEventDestinationCreate, eventDestinationFields)
	registerCredential(ActionEventDestinationUpdate, eventDestinationFields)
	registerCredential(ActionEventDestinationDelete, eventDestinationFields)
	registerCredential(ActionEventDestinationRotateSecret, eventDestinationFields)
	// A test send changes nothing, but it does send a request to the
	// configured destination, so it is recorded above info.
	Register(ActionEventDestinationTest, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionEventDestinationTest, nil)

	// A connection is recorded by provider and the scheme and host of its
	// main endpoint; the credential never reaches the record.
	shadowConnectionFields := map[string]FieldKind{
		"provider":      KindEnum,
		"endpoint":      KindURL,
		"secretChanged": KindFlag,
		// Update only: an endpoint moved to another origin, so the stored
		// credential was discarded and entered again.
		"endpointsChanged": KindFlag,
	}
	registerCredential(ActionShadowConnectionCreate, shadowConnectionFields)
	registerCredential(ActionShadowConnectionUpdate, shadowConnectionFields)
	registerCredential(ActionShadowConnectionDelete, shadowConnectionFields)
	// A test reads the provider with the stored credential.
	Register(ActionShadowConnectionTest, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowConnectionTest, nil)
	Register(ActionShadowScanCreate, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowScanCreate, nil)
	Register(ActionShadowScanClear, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowScanClear, nil)
	Register(ActionShadowScanCancel, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowScanCancel, nil)
	Register(ActionShadowScanDelete, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowScanDelete, nil)
	Register(ActionShadowFindingOnboard, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowFindingOnboard, nil)
	Register(ActionShadowFindingDelete, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowFindingDelete, nil)
	Register(ActionShadowFindingClear, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowFindingClear, nil)
	// A scan token is recorded by the connection it scans, the scan it
	// publishes to and the client it was issued to; the token never reaches
	// the record.
	registerCredential(ActionShadowScanTokenIssue, map[string]FieldKind{
		"provider": KindEnum,
		"scanId":   KindIdentifier,
		"clientId": KindIdentifier,
		"aiReview": KindFlag,
	})
	// A scan command publishing with its scan token, or a signed-in user
	// uploading its results file. With a scan token no RBAC user is behind
	// it, so this record is the only account of which scan changed the
	// organization's agents. Agents and repositories are counted, never
	// named.
	Register(ActionShadowScanPublish, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowScanPublish, map[string]FieldKind{
		"provider":            KindEnum,
		"scanId":              KindIdentifier,
		"agents":              KindCount,
		"scannedRepositories": KindCount,
		"failedRepositories":  KindCount,
		"complete":            KindFlag,
		// The part's number and how many parts, for results split into parts.
		"part":  KindCount,
		"parts": KindCount,
	})
	// An inventory file upload changes the organization's agents. The file's
	// name and contents never reach the record: its format and counts do.
	Register(ActionShadowInventoryUpload, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionShadowInventoryUpload, map[string]FieldKind{
		"provider":       KindEnum,
		"scanId":         KindIdentifier,
		"format":         KindEnum,
		"agentsRead":     KindCount,
		"agents":         KindCount,
		"leftOut":        KindCount,
		"ignoredColumns": KindCount,
	})

	// A subscription holds no credential, but it decides which event data
	// reaches a destination outside the platform.
	eventSubscriptionFields := map[string]FieldKind{
		"scope":         KindEnum,
		"destinationId": KindIdentifier,
		"eventCount":    KindCount,
		"allEvents":     KindFlag,
		"environments":  KindNameList,
		"enabled":       KindFlag,
	}
	for _, action := range []Action{
		ActionEventSubscriptionCreate, ActionEventSubscriptionUpdate, ActionEventSubscriptionDelete,
	} {
		Register(action, ClassConfig, SeverityNotice)
		RegisterDetailSchema(action, eventSubscriptionFields)
	}

	// Identity and privilege changes. Critical for the same reason credential
	// changes are: they decide who can do what.
	//
	// The permission and assignee lists are recorded in full. "alice granted
	// SRE the deploy-production scope" is the question an auditor actually
	// asks, and a record naming only the role cannot answer it. Scope strings
	// and principal ids are identifiers, not secrets.
	registerIdentity(ActionRoleGrantPermission, map[string]FieldKind{
		"roleName":         KindName,
		"permissions":      KindNameList,
		"permissionCount":  KindCount,
		"resourceServerId": KindIdentifier,
	})
	registerIdentity(ActionRoleRevokePermission, map[string]FieldKind{
		"roleName":         KindName,
		"permissions":      KindNameList,
		"permissionCount":  KindCount,
		"resourceServerId": KindIdentifier,
	})
	registerIdentity(ActionRoleAssign, map[string]FieldKind{
		"roleName":      KindName,
		"assignees":     KindNameList,
		"assigneeTypes": KindNameList,
		"assigneeCount": KindCount,
	})
	registerIdentity(ActionRoleUnassign, map[string]FieldKind{
		"roleName":      KindName,
		"assignees":     KindNameList,
		"assigneeTypes": KindNameList,
		"assigneeCount": KindCount,
	})

	registerIdentity(ActionGroupAddMember, map[string]FieldKind{
		"groupName":   KindName,
		"members":     KindNameList,
		"memberTypes": KindNameList,
		"memberCount": KindCount,
	})
	registerIdentity(ActionGroupRemoveMember, map[string]FieldKind{
		"groupName":   KindName,
		"members":     KindNameList,
		"memberTypes": KindNameList,
		"memberCount": KindCount,
	})

	// User lifecycle. The attribute map these routes accept is free-form and
	// carries passwords, so only its key names and shape are recordable — see
	// AttributeKeySummary.
	userFields := map[string]FieldKind{
		"username":             KindIdentifier,
		"email":                KindEmail,
		"userType":             KindEnum,
		"groups":               KindNameList,
		"attributeKeys":        KindNameList,
		"attributeCount":       KindCount,
		"containsSensitiveKey": KindFlag,
	}
	registerIdentity(ActionUserInvite, userFields)
	registerIdentity(ActionUserCreate, userFields)
	registerIdentity(ActionUserUpdate, userFields)
	registerIdentity(ActionUserDelete, map[string]FieldKind{
		"username": KindIdentifier,
	})

	// Agent lifecycle. Deployment events carry the target environment and
	// whether it is production, because the permission gating the deploy route
	// says "non-production" regardless of where the agent actually lands — so
	// the record, not the permission, is what establishes what happened.
	Register(ActionAgentRead, ClassRead, SeverityInfo)
	RegisterDetailSchema(ActionAgentRead, nil)
	Register(ActionProjectRead, ClassRead, SeverityInfo)
	RegisterDetailSchema(ActionProjectRead, nil)
	Register(ActionEnvironmentRead, ClassRead, SeverityInfo)
	RegisterDetailSchema(ActionEnvironmentRead, nil)

	Register(ActionAgentCreate, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionAgentCreate, map[string]FieldKind{
		"agentName": KindName,
		"agentType": KindEnum,
		"tool":      KindName,
	})
	Register(ActionProjectCreate, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionProjectCreate, map[string]FieldKind{
		"projectName": KindName,
		"tool":        KindName,
	})

	Register(ActionAgentBuild, ClassDeployment, SeverityNotice)
	RegisterDetailSchema(ActionAgentBuild, map[string]FieldKind{
		"agentName": KindName,
		"commitId":  KindIdentifier,
		"buildName": KindName,
	})

	deployFields := map[string]FieldKind{
		"agentName":    KindName,
		"environment":  KindName,
		"isProduction": KindFlag,
		"imageId":      KindIdentifier,
	}
	Register(ActionAgentDeploy, ClassDeployment, SeverityNotice)
	RegisterDetailSchema(ActionAgentDeploy, deployFields)
	// A promotion moves an agent up the pipeline, often into production, so it
	// is ranked above an ordinary deploy.
	Register(ActionAgentPromote, ClassDeployment, SeverityWarning)
	RegisterDetailSchema(ActionAgentPromote, map[string]FieldKind{
		"agentName":    KindName,
		"sourceEnv":    KindName,
		"targetEnv":    KindName,
		"isProduction": KindFlag,
		"environment":  KindName,
	})
	Register(ActionAgentChangeDeploymentState, ClassDeployment, SeverityWarning)
	RegisterDetailSchema(ActionAgentChangeDeploymentState, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		"toState":     KindEnum,
	})

	// A restart takes the agent's pods down and up again. Ranked with a deploy:
	// no credential is issued.
	Register(ActionAgentRestart, ClassDeployment, SeverityNotice)
	RegisterDetailSchema(ActionAgentRestart, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		// Variable names only, never their values.
		"addedVariables":   KindNameList,
		"changedVariables": KindNameList,
		"removedVariables": KindNameList,
	})

	// Deletions are irreversible, so they rank above other config changes.
	Register(ActionAgentDelete, ClassConfig, SeverityWarning)
	RegisterDetailSchema(ActionAgentDelete, map[string]FieldKind{
		"agentName": KindName,
	})
	Register(ActionProjectDelete, ClassConfig, SeverityWarning)
	RegisterDetailSchema(ActionProjectDelete, map[string]FieldKind{
		"projectName": KindName,
	})

	// Agent configuration. These replace two log lines that were labelled as
	// audit records but were only slog output, with no actor and no durability.
	//
	// providerNames lists the LLM providers or MCP proxies the config binds, by
	// name. Never a key or a secret reference: the config's credentials are
	// recorded on their own api-key records.
	//
	// Creating a config redeploys the agent with new credentials and endpoints,
	// so it is a notice, like the delete.
	Register(ActionAgentConfigCreate, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionAgentConfigCreate, map[string]FieldKind{
		"configName":       KindName,
		"configType":       KindEnum,
		"agentName":        KindName,
		"environmentCount": KindCount,
		"providerNames":    KindNameList,
	})
	Register(ActionAgentConfigUpdate, ClassConfig, SeverityInfo)
	RegisterDetailSchema(ActionAgentConfigUpdate, map[string]FieldKind{
		"configName":       KindName,
		"configType":       KindEnum,
		"agentName":        KindName,
		"updatedFields":    KindNameList,
		"environmentCount": KindCount,
		"providerNames":    KindNameList,
	})
	Register(ActionAgentSetCardSource, ClassConfig, SeverityInfo)
	RegisterDetailSchema(ActionAgentSetCardSource, map[string]FieldKind{
		"agentName": KindName,
		"sourceUrl": KindURL,
	})
	Register(ActionAgentRemoveCardSource, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionAgentRemoveCardSource, map[string]FieldKind{
		"agentName": KindName,
	})
	// A proxy holds the credential the gateway sends upstream: setting or dropping it is a credential change.
	a2aProxyFields := map[string]FieldKind{
		"agentName":           KindName,
		"upstreamAuthHeader":  KindName,
		"upstreamAuthChanged": KindFlag,
	}
	registerCredential(ActionAgentSetA2AProxy, a2aProxyFields)
	registerCredential(ActionAgentRemoveA2AProxy, a2aProxyFields)
	Register(ActionAgentConfigDelete, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionAgentConfigDelete, map[string]FieldKind{
		"configName":       KindName,
		"configType":       KindEnum,
		"agentName":        KindName,
		"environmentCount": KindCount,
		"providerNames":    KindNameList,
	})

	// Gateway lifecycle and trust configuration.
	gatewayFields := map[string]FieldKind{
		"gatewayName": KindName,
		"gatewayType": KindEnum,
		"vhost":       KindName,
		"environment": KindName,
	}
	Register(ActionGatewayCreate, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionGatewayCreate, gatewayFields)
	Register(ActionGatewayUpdate, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionGatewayUpdate, gatewayFields)
	Register(ActionGatewayDelete, ClassConfig, SeverityWarning)
	RegisterDetailSchema(ActionGatewayDelete, gatewayFields)
	Register(ActionGatewayAssignEnvironment, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionGatewayAssignEnvironment, gatewayFields)
	Register(ActionGatewayUnassignEnvironment, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionGatewayUnassignEnvironment, gatewayFields)

	// Changing which identity provider a gateway trusts changes who can mint
	// tokens it will accept, so these rank with credential changes rather than
	// with ordinary gateway configuration.
	// jwksUri and skipTlsVerify are the trust inputs themselves: the first says
	// where the gateway fetches signing keys from, the second lets it fetch them
	// without validating the TLS certificate. An issuer alone does not say
	// whether the keys behind it were obtained safely.
	idpFields := map[string]FieldKind{
		"gatewayName":          KindName,
		"identityProviderName": KindName,
		"issuer":               KindName,
		"jwksUri":              KindURL,
		"skipTlsVerify":        KindFlag,
	}
	Register(ActionGatewaySetIdentityProvider, ClassCredential, SeverityCritical)
	RegisterDetailSchema(ActionGatewaySetIdentityProvider, idpFields)
	Register(ActionGatewayRemoveIdentityProvider, ClassCredential, SeverityCritical)
	RegisterDetailSchema(ActionGatewayRemoveIdentityProvider, idpFields)

	// A gateway reporting the policy manifest it has installed. Routine, but
	// recorded because it is the only mutating route on the unauthenticated
	// internal server.
	Register(ActionGatewayPushManifest, ClassConfig, SeverityInfo)
	RegisterDetailSchema(ActionGatewayPushManifest, map[string]FieldKind{
		"policyCount": KindCount,
	})

	// A read of deployment content that carries upstream secrets, so a notice
	// like ActionAPIKeySync. Runs once per gateway process start.
	Register(ActionDeploymentSync, ClassRead, SeverityNotice)
	RegisterDetailSchema(ActionDeploymentSync, map[string]FieldKind{})
	Register(ActionArtifactCheckExists, ClassRead, SeverityInfo)
	RegisterDetailSchema(ActionArtifactCheckExists, map[string]FieldKind{})

	// The evaluation job publishing monitor scores. This route carries no RBAC
	// permission at all, so its record is the only account of who wrote scores.
	Register(ActionMonitorScorePublish, ClassConfig, SeverityInfo)
	RegisterDetailSchema(ActionMonitorScorePublish, map[string]FieldKind{
		"monitorId":  KindIdentifier,
		"runId":      KindIdentifier,
		"scoreCount": KindCount,
	})

	// A build's workload step publishing what it built. Like the score route, this
	// one carries no RBAC permission: an organization-scoped build token (issued to
	// IDP_CLIENT_ID) authorizes it, so its record is the only account of which
	// build changed the agent's first environment, and to which image.
	Register(ActionBuildWorkloadPublish, ClassDeployment, SeverityNotice)
	RegisterDetailSchema(ActionBuildWorkloadPublish, map[string]FieldKind{
		"agentName": KindName,
		"buildName": KindName,
		"imageId":   KindIdentifier,
	})
	// Issuing a build token hands a live access token for an organization to a
	// build, so it is recorded fail-closed like any other credential.
	registerCredential(ActionBuildTokenIssue, map[string]FieldKind{
		"clientId": KindIdentifier,
	})

	// The provisioning reconciler issues real credentials with no request
	// behind it, so its outcomes are recorded with a system actor. The user who
	// originally asked for the agent is carried as OnBehalfOf, which is what the
	// requested_by column on the binding was captured for.
	monitorFields := map[string]FieldKind{
		"monitorName": KindName,
		"agentName":   KindName,
		"monitorType": KindEnum,
		"evaluators":  KindNameList,
	}
	Register(ActionMonitorCreate, ClassConfig, SeverityInfo)
	RegisterDetailSchema(ActionMonitorCreate, monitorFields)
	Register(ActionMonitorUpdate, ClassConfig, SeverityInfo)
	RegisterDetailSchema(ActionMonitorUpdate, monitorFields)
	Register(ActionMonitorDelete, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionMonitorDelete, monitorFields)
	// Start and stop decide whether an evaluation keeps spending against the
	// org's LLM provider, so they rank above ordinary configuration edits.
	Register(ActionMonitorStart, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionMonitorStart, monitorFields)
	Register(ActionMonitorStop, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionMonitorStop, monitorFields)
	Register(ActionMonitorRerun, ClassConfig, SeverityNotice)
	RegisterDetailSchema(ActionMonitorRerun, map[string]FieldKind{
		"monitorName": KindName,
		"agentName":   KindName,
		"runId":       KindIdentifier,
	})
	// A scheduled run that failed. Recorded by the executor with a system actor;
	// successful runs are not, since their scores are the record.
	Register(ActionMonitorRunFail, ClassSystem, SeverityWarning)
	RegisterDetailSchema(ActionMonitorRunFail, map[string]FieldKind{
		"monitorName": KindName,
		"agentName":   KindName,
		"runId":       KindIdentifier,
		"reason":      KindName,
	})

	Register(ActionSystemAgentIdentityProvisioned, ClassCredential, SeverityNotice)
	RegisterDetailSchema(ActionSystemAgentIdentityProvisioned, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		"clientId":    KindIdentifier,
	})
	// Retries exhausted: the agent will not get an identity without operator
	// action, so this is a warning rather than routine.
	Register(ActionSystemAgentIdentityExhausted, ClassCredential, SeverityWarning)
	RegisterDetailSchema(ActionSystemAgentIdentityExhausted, map[string]FieldKind{
		"agentName":   KindName,
		"environment": KindName,
		"reason":      KindName,
	})
}

// registerIdentity declares an identity or privilege action. These are always
// critical: they change who holds which permission.
func registerIdentity(action Action, fields map[string]FieldKind) {
	Register(action, ClassIdentity, SeverityCritical)
	if fields == nil {
		fields = map[string]FieldKind{}
	}
	RegisterDetailSchema(action, fields)
}

// registerCredential declares a credential action and the detail keys it may
// carry. Credential changes are always critical, so severity is not a parameter.
func registerCredential(action Action, fields map[string]FieldKind) {
	Register(action, ClassCredential, SeverityCritical)
	if fields == nil {
		fields = map[string]FieldKind{}
	}
	RegisterDetailSchema(action, fields)
}
