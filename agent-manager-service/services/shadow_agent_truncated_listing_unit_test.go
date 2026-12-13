// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
)

// A listing that stopped early (page limit, a nextLink to another origin, no
// cursor) is recorded by the connectors as a failed call. The connection is
// then partial and not complete, so agents on the unread pages are not
// marked gone, while the agents that were read are still saved.
func TestShadowScannerTruncatedListingIsNotComplete(t *testing.T) {
	enc, err := (&shadowAgentService{encryptionKey: shadowTestKey}).encryptSecret(models.ShadowConnectionSecret{})
	require.NoError(t, err)
	truncated := &sa.CallError{Outcome: models.ShadowCallFailed, Message: "stopped after 100 pages; the results are partial"}
	cases := map[string]func(c *sa.Calls){
		// Azure and Foundry: the call is ok, a "(more pages)" entry fails.
		"more pages entry": func(c *sa.Calls) {
			c.Record("GET {projectEndpoint}/agents", 100, nil)
			c.Record("GET {projectEndpoint}/agents (more pages)", 0, truncated)
		},
		// Bedrock: the listing call itself fails with what it read.
		"truncated call": func(c *sa.Calls) {
			c.Record("ListAgents", 100, truncated)
		},
		// Every connector: the listing stopped at sa.MaxFindings agents.
		"agent limit": func(c *sa.Calls) {
			c.Record("GET /v1/agents", 100, nil)
			fs := sa.NewFindings()
			for i := range sa.MaxFindings + 1 {
				fs.Get(models.ShadowKindPlatformAgent, fmt.Sprint(i))
			}
			fs.RecordLimit(c)
		},
	}
	for name, record := range cases {
		t.Run(name, func(t *testing.T) {
			calls := sa.NewCalls()
			record(calls)
			c := models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: "c", Provider: models.ShadowProviderOpenAI, SecretEncrypted: enc}
			started := time.Now().UTC()
			scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started, ConnectionIDs: []string{c.ID.String()}}
			h := newShadowScannerHarness(scan, c)
			connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
				provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result { return agentResult("agent_1", calls.Results()...) },
			}}
			NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).RunOnce(context.Background())

			outcome, _ := connectionOutcome(calls.Results())
			assert.NotEqual(t, shadowConnectionOK, outcome)
			applied := h.applied[c.ID.String()]
			assert.False(t, applied.Complete, "a truncated listing never marks agents as gone")
			assert.Len(t, applied.Findings, 1, "the agents read are saved")
		})
	}
}
