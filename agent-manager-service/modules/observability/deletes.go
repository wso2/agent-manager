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
	"log/slog"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// deletes removes a deleted agent's monitors and tells the organization's plane, so the plane deletes its spans.
type deletes struct {
	db  func() *gorm.DB
	hub *hub
	log *slog.Logger
}

// agentDeleted handles agent.deleted by deleting any monitor the delete hook left and queuing one message per agent for its plane; an event it can never queue is dropped.
func (d deletes) agentDeleted(ctx context.Context, e modkit.Event) error {
	var agent struct {
		ID    string `json:"id"`
		OrgID string `json:"orgId"`
	}
	if err := json.Unmarshal(e.Data, &agent); err != nil {
		d.log.Error("observability: unreadable agent.deleted event", "event", e.ID, "error", err)
		return nil
	}
	org := e.OrgID
	if org == "" {
		org = agent.OrgID
	}
	if !isUUID(org) || !isUUID(agent.ID) {
		d.log.Error("observability: agent.deleted event names no org or agent UUID", "event", e.ID)
		return nil
	}
	// Again here: the core goes on with the agent's delete when the delete hook fails.
	if err := deleteMonitorsOf(d.db().WithContext(ctx), org, agent.ID); err != nil {
		return err
	}
	return d.hub.queue(ctx, planeFor(org), outbound{
		ID: agentDeletedID(org, agent.ID), Kind: obsproto.KindAgentDeleted,
		Body: obsproto.AgentDeleted{OrgID: org, AgentID: agent.ID},
	})
}

// agentDeletedID is the ID of an agent's delete message, the same on every redelivery of its event.
func agentDeletedID(org, agent string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(obsproto.KindAgentDeleted+"/"+org+"/"+agent)).String()
}

// isUUID reports whether s is a UUID in the 36-character form the core writes.
func isUUID(s string) bool { return len(s) == 36 && uuid.Validate(s) == nil }
