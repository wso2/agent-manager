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

package observability

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// lookupTimeout bounds one names lookup.
	lookupTimeout = 5 * time.Second
	// maxLookups caps the names lookups this amp-api copy runs at once.
	maxLookups = 8
)

// names answers the names.lookup messages of planes' MCP tools.
type names struct {
	core modkit.CoreAPI
	hub  *hub
	log  *slog.Logger
	// slots holds one token per running lookup.
	slots chan struct{}
}

// newNames answers lookups with core.
func newNames(core modkit.CoreAPI, h *hub, log *slog.Logger) names {
	return names{core: core, hub: h, log: log, slots: make(chan struct{}, maxLookups)}
}

// lookup answers a names.lookup on the connection it came on, beside the
// connection's reads; past maxLookups running, it answers unavailable at once.
func (n names) lookup(ctx context.Context, from *planeConn, msg obsproto.Message) error {
	var ask obsproto.NamesLookup
	if err := json.Unmarshal(msg.Body, &ask); err != nil || !isUUID(ask.ID) {
		return errors.New("not a names lookup")
	}
	select {
	case n.slots <- struct{}{}:
	default:
		return n.answer(ctx, from, obsproto.NamesFound{ID: ask.ID, Error: obsproto.NamesUnavailable})
	}
	go func() {
		defer func() { <-n.slots }()
		_ = n.answer(ctx, from, n.find(ctx, from.plane, ask))
	}()
	return nil
}

// answer sends found to the plane.
func (n names) answer(ctx context.Context, from *planeConn, found obsproto.NamesFound) error {
	body, err := json.Marshal(found)
	if err == nil {
		err = from.send(obsproto.Message{Kind: obsproto.KindNamesFound, Body: body})
	}
	if err != nil {
		n.log.WarnContext(ctx, "observability: answering a plane's names lookup failed", "plane", from.plane, "error", err)
	}
	return err
}

// find is the IDs ask names, for plane: only in an organization plane serves.
func (n names) find(ctx context.Context, plane string, ask obsproto.NamesLookup) obsproto.NamesFound {
	found := obsproto.NamesFound{ID: ask.ID}
	if !isUUID(ask.OrgID) || ask.Project == "" || ask.Agent == "" {
		found.Error = obsproto.NamesNotFound
		return found
	}
	switch serving, err := n.hub.planeFor(ctx, n.hub.db(), ask.OrgID); {
	case err != nil:
		n.log.WarnContext(ctx, "observability: reading which plane serves an organization failed", "plane", plane, "org", ask.OrgID, "error", err)
		found.Error = obsproto.NamesUnavailable
		return found
	case serving != plane:
		found.Error = obsproto.NamesNotFound
		return found
	}
	ctx, cancel := context.WithTimeout(modkit.WithOrgID(ctx, ask.OrgID), lookupTimeout)
	defer cancel()
	agent, err := n.core.GetAgentByName(ctx, ask.OrgID, ask.Project, ask.Agent)
	switch {
	case errors.Is(err, modkit.ErrNotFound):
		found.Error = obsproto.NamesNotFound
	case err != nil:
		n.log.WarnContext(ctx, "observability: looking up a project and agent for a plane failed", "plane", plane, "org", ask.OrgID, "error", err)
		found.Error = obsproto.NamesUnavailable
	default:
		found.ProjectID, found.AgentID = agent.ProjectID, agent.ID
	}
	return found
}
