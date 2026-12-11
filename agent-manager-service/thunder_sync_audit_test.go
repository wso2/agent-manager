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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
)

type syncAuditRecorder struct {
	events []audit.Event
	closed bool
}

func (r *syncAuditRecorder) Record(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

func (r *syncAuditRecorder) RecordSync(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}
func (r *syncAuditRecorder) Close(context.Context) error { r.closed = true; return nil }

func TestRecordThunderSync_RecordsWhatWasAddedAndFlushes(t *testing.T) {
	rec := &syncAuditRecorder{}
	added := []string{
		"resource amp:audit",
		"permissions [amp:audit:read] to role amp-role-admin",
		"application amp-shadow-scan-client (client ID amp-shadow-scan-client)",
	}
	recordThunderSync(rec, added, nil)

	require.Len(t, rec.events, 1)
	e := rec.events[0]
	assert.Equal(t, audit.ActionSystemThunderSync, e.Action)
	assert.Equal(t, audit.ClassIdentity, e.ActionClass)
	assert.Equal(t, audit.OutcomeSuccess, e.Outcome)
	assert.Equal(t, audit.ActorSystem, e.ActorType)
	assert.Equal(t, thundersvc.PlatformSyncOUID, e.OUID, "the bootstrap's organization sees the record")
	assert.Equal(t, added, e.Details["changes"])
	assert.Equal(t, 3, e.Details["changed"])
	declared := audit.DetailSchema(e.Action)
	for k := range e.Details {
		_, ok := declared[k]
		assert.True(t, ok, "detail %q is declared", k)
	}
	assert.True(t, rec.closed, "the Job flushes the trail before it exits")
}

func TestRecordThunderSync_RecordsAFailure(t *testing.T) {
	rec := &syncAuditRecorder{}
	recordThunderSync(rec, []string{"resource amp:audit"}, errors.New("create role: 500 client_secret=abc"))
	require.Len(t, rec.events, 1)
	assert.Equal(t, audit.OutcomeFailure, rec.events[0].Outcome)
	assert.Equal(t, []string{"resource amp:audit"}, rec.events[0].Details["changes"])
	raw, err := json.Marshal(rec.events[0])
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "client_secret", "the error text is not recorded")
}
