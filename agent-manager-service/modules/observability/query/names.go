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

package query

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// lookupWait bounds the wait for amp-api's answer to a names lookup.
	lookupWait = 5 * time.Second
	// maxWaitingLookups caps the names lookups waiting for amp-api at once.
	maxWaitingLookups = 32
	// keepFound and keepNotFound are how long an answer is remembered.
	keepFound    = time.Minute
	keepNotFound = 10 * time.Second
	// maxKnownNames caps the answers remembered.
	maxKnownNames = 10000
)

var (
	// errNameNotFound is a project or agent the organization doesn't have.
	errNameNotFound = errors.New("no such project and agent")
	// errNamesUnavailable is a lookup amp-api didn't answer.
	errNamesUnavailable = errors.New("amp-api didn't answer the names lookup")
)

// namePattern is a name amp-api may give a project or an agent.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Names turns a project's and an agent's names into their IDs, for the MCP
// tools: it asks amp-api on the channel, sending only the organization and
// the two names, and remembers each answer for a short while.
type Names struct {
	send func(kind string, body any) error
	wait time.Duration
	now  func() time.Time

	mu sync.Mutex
	// waiting are the lookups waiting for amp-api, by ID.
	waiting map[string]chan obsproto.NamesFound
	known   map[nameKey]named
}

// nameKey is an organization's project and agent, by name.
type nameKey struct{ org, project, agent string }

// named is an answer and when it is forgotten; no IDs means not found.
type named struct {
	projectID, agentID string
	until              time.Time
}

// NewNames asks amp-api with send, the channel's Send.
func NewNames(send func(kind string, body any) error) *Names {
	return &Names{
		send: send, wait: lookupWait, now: time.Now,
		waiting: map[string]chan obsproto.NamesFound{}, known: map[nameKey]named{},
	}
}

// lookup is the IDs of org's project and agent. It fails with
// errNameNotFound when org has no such project and agent, and with
// errNamesUnavailable when the lookup isn't sent and answered in time or
// too many lookups wait already.
func (n *Names) lookup(ctx context.Context, org, project, agent string) (projectID, agentID string, err error) {
	if org == "" || !namePattern.MatchString(project) || !namePattern.MatchString(agent) {
		return "", "", errNameNotFound
	}
	key := nameKey{org, project, agent}
	n.mu.Lock()
	if k, ok := n.known[key]; ok && n.now().Before(k.until) {
		n.mu.Unlock()
		if k.agentID == "" {
			return "", "", errNameNotFound
		}
		return k.projectID, k.agentID, nil
	}
	if len(n.waiting) >= maxWaitingLookups {
		n.mu.Unlock()
		return "", "", errNamesUnavailable
	}
	id := uuid.NewString()
	answer := make(chan obsproto.NamesFound, 1)
	n.waiting[id] = answer
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.waiting, id)
		n.mu.Unlock()
	}()

	timer := time.NewTimer(n.wait)
	defer timer.Stop()
	sent := make(chan error, 1)
	go func() {
		sent <- n.send(obsproto.KindNamesLookup, obsproto.NamesLookup{ID: id, OrgID: org, Project: project, Agent: agent})
	}()
	select {
	case err := <-sent:
		if err != nil {
			return "", "", errNamesUnavailable
		}
	case <-timer.C:
		return "", "", errNamesUnavailable
	case <-ctx.Done():
		return "", "", errNamesUnavailable
	}
	var found obsproto.NamesFound
	select {
	case found = <-answer:
	case <-timer.C:
		return "", "", errNamesUnavailable
	case <-ctx.Done():
		return "", "", errNamesUnavailable
	}
	switch {
	case found.Error == obsproto.NamesNotFound:
		n.remember(key, named{until: n.now().Add(keepNotFound)})
		return "", "", errNameNotFound
	case found.Error != "" || !idPattern.MatchString(found.ProjectID) || !idPattern.MatchString(found.AgentID):
		return "", "", errNamesUnavailable
	}
	n.remember(key, named{projectID: found.ProjectID, agentID: found.AgentID, until: n.now().Add(keepFound)})
	return found.ProjectID, found.AgentID, nil
}

// remember keeps an answer, forgetting old ones, or all, when there are too many.
func (n *Names) remember(key nameKey, k named) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.known) >= maxKnownNames {
		now := n.now()
		for old, v := range n.known {
			if !now.Before(v.until) {
				delete(n.known, old)
			}
		}
		if len(n.known) >= maxKnownNames {
			clear(n.known)
		}
	}
	n.known[key] = k
}

// Found handles amp-api's names.found: the lookup waiting for it gets it. An
// answer no lookup waits for, or that isn't readable, is dropped.
func (n *Names) Found(_ context.Context, msg obsproto.Message) error {
	var found obsproto.NamesFound
	_ = json.Unmarshal(msg.Body, &found)
	n.mu.Lock()
	answer := n.waiting[found.ID]
	delete(n.waiting, found.ID)
	n.mu.Unlock()
	if answer != nil {
		answer <- found
	}
	return nil
}
