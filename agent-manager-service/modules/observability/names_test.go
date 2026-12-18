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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// ask sends a names.lookup and returns the names.found it gets.
func ask(t *testing.T, p *testPlane, org, project, agent string) obsproto.NamesFound {
	t.Helper()
	id := uuid.NewString()
	body, err := json.Marshal(obsproto.NamesLookup{ID: id, OrgID: org, Project: project, Agent: agent})
	require.NoError(t, err)
	p.send(obsproto.Message{Kind: obsproto.KindNamesLookup, Body: body})
	msg := p.next()
	require.Equal(t, obsproto.KindNamesFound, msg.Kind)
	assert.Empty(t, msg.ID, "an answer asks for no confirmation")
	var found obsproto.NamesFound
	require.NoError(t, json.Unmarshal(msg.Body, &found))
	assert.Equal(t, id, found.ID)
	return found
}

// TestNamesLookupAnswersOnTheConnection: the shared plane gets the IDs of any
// organization's project and agent, and not found for names it doesn't have.
func TestNamesLookupAnswersOnTheConnection(t *testing.T) {
	core := &fakeCore{}
	h := startHub(t, queueDB(t), core, func(h *hub) {
		h.on(obsproto.KindNamesLookup, newNames(keysCore{}, h, slog.New(slog.DiscardHandler)).lookup)
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-1", true)
	p.fullCopy()

	assert.Equal(t, obsproto.NamesFound{ProjectID: projectA, AgentID: agent1}, without(ask(t, p, orgA, "shop", "bot")))
	assert.Equal(t, obsproto.NamesFound{ProjectID: projectA, AgentID: agent2}, without(ask(t, p, orgB, "shop", "other")))
	assert.Equal(t, obsproto.NamesFound{Error: obsproto.NamesNotFound}, without(ask(t, p, orgA, "shop", "other")), "another organization's agent")
	assert.Equal(t, obsproto.NamesFound{Error: obsproto.NamesNotFound}, without(ask(t, p, "acme", "shop", "bot")), "an organization that is no ID")

	p.send(obsproto.Message{Kind: obsproto.KindNamesLookup, Body: json.RawMessage(`{"id":"not-an-id","orgId":"` + orgA + `"}`)})
	p.quiet("a lookup without an ID gets no answer")
}

// TestNamesLookupOnlyForTheOrganizationsThePlaneServes: a plane gets not
// found for an organization another plane serves.
func TestNamesLookupOnlyForTheOrganizationsThePlaneServes(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	_, credential := addPlane(t, db, core, orgB)
	h := startHub(t, db, core, func(h *hub) {
		h.on(obsproto.KindNamesLookup, newNames(keysCore{}, h, slog.New(slog.DiscardHandler)).lookup)
	})
	p := h.connect(t, credential, "q-1", true)
	p.fullCopy()
	require.Equal(t, obsproto.KindPlaneOrgs, p.next().Kind, "the owner moved onto its plane")

	assert.Equal(t, obsproto.NamesFound{Error: obsproto.NamesNotFound}, without(ask(t, p, orgA, "shop", "bot")))
}

// failingCore fails every agent lookup, keeping the organization it was asked in.
type failingCore struct {
	modkit.CoreAPI
	asked chan string
}

func (c failingCore) GetAgentByName(ctx context.Context, _, _, _ string) (modkit.Agent, error) {
	c.asked <- modkit.OrgID(ctx)
	return modkit.Agent{}, errors.New("database down")
}

// TestNamesLookupThatFailsIsUnavailable: a failed lookup answers unavailable,
// and the core is asked in the lookup's organization only.
func TestNamesLookupThatFailsIsUnavailable(t *testing.T) {
	core := &fakeCore{}
	failing := failingCore{asked: make(chan string, 1)}
	h := startHub(t, queueDB(t), core, func(h *hub) {
		h.on(obsproto.KindNamesLookup, newNames(failing, h, slog.New(slog.DiscardHandler)).lookup)
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-1", true)
	p.fullCopy()

	assert.Equal(t, obsproto.NamesFound{Error: obsproto.NamesUnavailable}, without(ask(t, p, orgA, "shop", "bot")))
	assert.Equal(t, orgA, <-failing.asked)
}

// blockedCore holds every agent lookup until release is closed.
type blockedCore struct {
	modkit.CoreAPI
	started chan struct{}
	release chan struct{}
}

func (c blockedCore) GetAgentByName(context.Context, string, string, string) (modkit.Agent, error) {
	c.started <- struct{}{}
	<-c.release
	return modkit.Agent{ID: agent1, ProjectID: projectA}, nil
}

// TestNamesLookupsRunBesideTheReads: slow lookups leave the connection's
// reads free, and past the cap a lookup is answered unavailable at once.
func TestNamesLookupsRunBesideTheReads(t *testing.T) {
	core := &fakeCore{}
	blocked := blockedCore{started: make(chan struct{}, maxLookups), release: make(chan struct{})}
	h := startHub(t, queueDB(t), core, func(h *hub) {
		h.on(obsproto.KindNamesLookup, newNames(blocked, h, slog.New(slog.DiscardHandler)).lookup)
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-1", true)
	p.fullCopy()
	for range maxLookups {
		body, err := json.Marshal(obsproto.NamesLookup{ID: uuid.NewString(), OrgID: orgA, Project: "shop", Agent: "bot"})
		require.NoError(t, err)
		p.send(obsproto.Message{Kind: obsproto.KindNamesLookup, Body: body})
	}
	for range maxLookups {
		<-blocked.started
	}

	assert.Equal(t, obsproto.NamesFound{Error: obsproto.NamesUnavailable}, without(ask(t, p, orgA, "shop", "bot")))
	close(blocked.release)
	for range maxLookups {
		assert.Equal(t, obsproto.KindNamesFound, p.next().Kind)
	}
}

// without is an answer without its ID.
func without(f obsproto.NamesFound) obsproto.NamesFound {
	f.ID = ""
	return f
}
