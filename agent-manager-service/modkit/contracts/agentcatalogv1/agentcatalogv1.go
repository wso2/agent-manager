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

// Package agentcatalogv1 is the "agent.catalog/v1" capability: describing an
// organization's A2A agents as the gateway serves them, so another module can
// list them somewhere else, such as an API portal.
package agentcatalogv1

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability of the module that serves agents on the gateway.
var ID = modkit.Cap[Catalog]("agent.catalog/v1")

var (
	// ErrNotFound means the project has no agent with that name.
	ErrNotFound = errors.New("agent not found")
	// ErrNotA2A means the agent can't be described as an A2A agent: for now only
	// external agents can, as the gateway fetches cards only for them.
	ErrNotA2A = errors.New("agent does not serve A2A")
	// ErrNotExposed means the agent can be read by no one: the gateway does not
	// serve it (it has no A2A proxy) and it has no Agent Card URL registered, or
	// it has an A2A proxy but the environment has no ingress gateway with a host.
	// Describe returns the agent with its URLs and card left empty.
	ErrNotExposed = errors.New("agent is not served by a gateway and has no card URL")
	// ErrCardNotReady means the agent's Agent Card has not been fetched yet:
	// through the gateway when it serves the agent, else from the agent's
	// registered card URL. Describe returns the agent with its card left empty
	// and its card URL set; its URL is set too through the gateway, but empty for
	// an agent the gateway doesn't serve, whose URL is read from its card.
	ErrCardNotReady = errors.New("agent card is not fetched yet")
	// ErrCardFailed means fetching the agent's Agent Card failed for good (the
	// attempts ran out) and no usable card is stored: the card URL or the agent
	// needs fixing, then a refresh restarts the fetch. Describe returns the agent
	// as for ErrCardNotReady.
	ErrCardFailed = errors.New("agent card could not be fetched")
)

// Agent is an A2A agent as developers would reach it: through the gateway when
// the gateway serves it, else directly.
type Agent struct {
	// ID is the agent's id; it stays the same for the agent's life.
	ID          string
	ProjectName string
	Name        string
	DisplayName string
	// Direct is true when the gateway does not serve the agent: URL, CardURL and
	// Card are then the agent's own.
	Direct bool
	// URL is the agent's A2A endpoint: the gateway's, or, when Direct, the first
	// interface its own card lists (empty if it lists none).
	URL string
	// CardURL is where A2A clients read the card: at the gateway, or, when
	// Direct, the agent's registered card URL.
	CardURL string
	// Card is the Agent Card as the gateway serves it (its interface URLs are
	// the gateway's), or, when Direct, as the agent serves it.
	Card json.RawMessage
	// CardHash changes whenever the card does.
	CardHash string
}

// Catalog describes agents.
type Catalog interface {
	// Describe returns the project's agent with the name.
	Describe(ctx context.Context, orgID, projectName, agentName string) (*Agent, error)
}
