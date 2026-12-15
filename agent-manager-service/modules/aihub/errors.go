// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

package aihub

import "errors"

// The module's errors. General ones (invalid input, a conflicting write) are
// httpx's.
var (
	// ErrPortalNotFound means the organization has no API portal with that handle (404).
	ErrPortalNotFound = errors.New("API portal not found")
	// ErrPortalHandleTaken means the organization already has an API portal with that handle (409).
	ErrPortalHandleTaken = errors.New("an API portal with this handle already exists")
	// ErrPortalURLTaken means the organization already has a registration for the portal at that URL (409):
	// registering one portal twice would have the two compete for the same listings.
	ErrPortalURLTaken = errors.New("this API portal is already registered in the organization")
	// ErrPortalUnavailable means the portal could not be reached, or refused the shared key (503).
	ErrPortalUnavailable = errors.New("the API portal is unavailable")
	// ErrPortalRejected means the portal refused a listing or its removal, e.g. because it has subscriptions (409).
	ErrPortalRejected = errors.New("the API portal refused the request")
	// ErrNotPublished means the artifact is not published to the portal (404).
	ErrNotPublished = errors.New("not published to this API portal")
	// ErrDraftNotFound means the artifact has no draft listing for the portal (404).
	ErrDraftNotFound = errors.New("no draft listing for this API portal")
	// ErrDraftChanged means the draft was changed or removed while it was being published (409).
	ErrDraftChanged = errors.New("the draft changed while it was being published; publish again")
	// ErrListingChanged means the listing is not at the revision the request was based on, its If-Match or
	// If-None-Match (412).
	ErrListingChanged = errors.New("the listing was changed by another request; read it again and retry")
	// ErrDefinitionInvalid means a listing's tools, resources and prompts are missing or malformed (400).
	ErrDefinitionInvalid = errors.New("invalid listing definition")
	// ErrDefinitionTooLarge means a listing's definition is over the size limit (413).
	ErrDefinitionTooLarge = errors.New("the listing definition is over 1 MiB")
	// ErrMCPProxyNotFound means the organization has no MCP proxy with that handle (404).
	ErrMCPProxyNotFound = errors.New("MCP proxy not found")
	// ErrMCPProxyNotDeployed means the MCP proxy is not deployed to a gateway, so it has no gateway URL. Internal:
	// publishing works without one, so no caller sees it.
	ErrMCPProxyNotDeployed = errors.New("the MCP proxy is not deployed to a gateway")
	// ErrCatalogUnavailable means no module that is on describes MCP proxies
	// (mcp.catalog/v1), which the AI Gateway provides: 501 module_disabled naming
	// ai-gateway, as the core answers for a module that is off.
	ErrCatalogUnavailable = errors.New("MCP proxies are not available, as the AI Gateway module (mcp.catalog/v1) is not on")
	// ErrStateConflict means a listing is not in the state the call needs, e.g. deprecating one
	// that is already deprecated (409).
	ErrStateConflict = errors.New("the listing is not in a state that allows this")
	// ErrAgentNotFound means the project has no agent with that name (404).
	ErrAgentNotFound = errors.New("agent not found")
	// ErrAgentCatalogUnavailable means agents can't be read, as the AI Gateway module
	// (agent.catalog/v1) is not on (501 module_disabled).
	ErrAgentCatalogUnavailable = errors.New("agents are not available, as the AI Gateway module (agent.catalog/v1) is not on")
	// ErrAgentsNotEnabled means the portal answered that it takes no agents (its /agents API is off) (409).
	// ErrListingHandleTaken means another agent's published listing on the portal holds the draft's handle (409).
	ErrListingHandleTaken = errors.New("another agent's listing on this API portal has this handle: save the draft again to get a new one")
	ErrAgentsNotEnabled   = errors.New("the API portal does not take agents: turn on agents in the portal first")
	// ErrContentNotFound means a listing has no thumbnail or landing page (404).
	ErrContentNotFound = errors.New("the listing has no such content")
	// ErrContentInvalid means a thumbnail or landing page is not what the portal takes (400).
	ErrContentInvalid = errors.New("invalid listing content")
	// ErrContentTooLarge means a thumbnail or landing page is over its size limit (413).
	ErrContentTooLarge = errors.New("the listing content is too large")
)

// Machine-readable error codes of the module's responses.
const (
	CodePortalNotFound     = "API_PORTAL_NOT_FOUND"
	CodePortalHandleTaken  = "API_PORTAL_EXISTS"
	CodePortalURLTaken     = "API_PORTAL_URL_TAKEN"
	CodePortalUnavailable  = "API_PORTAL_UNAVAILABLE"
	CodePortalRejected     = "API_PORTAL_REJECTED"
	CodeNotPublished       = "PUBLICATION_NOT_FOUND"
	CodeDraftNotFound      = "PUBLICATION_DRAFT_NOT_FOUND"
	CodeDraftChanged       = "PUBLICATION_DRAFT_CHANGED"
	CodeListingChanged     = "PUBLICATION_CHANGED"
	CodeDefinitionInvalid  = "DEFINITION_INVALID"
	CodeDefinitionTooLarge = "DEFINITION_TOO_LARGE"
	CodeMCPProxyNotFound   = "MCP_PROXY_NOT_FOUND"
	CodeAgentNotFound      = "AGENT_NOT_FOUND"
	CodeAgentsNotEnabled   = "API_PORTAL_AGENTS_NOT_ENABLED"
	CodeListingHandleTaken = "API_PORTAL_LISTING_HANDLE_TAKEN"
	CodeStateConflict      = "PUBLICATION_STATE_CONFLICT"
	CodeContentNotFound    = "PUBLICATION_CONTENT_NOT_FOUND"
	CodeContentInvalid     = "CONTENT_INVALID"
	CodeContentTooLarge    = "CONTENT_TOO_LARGE"
)
