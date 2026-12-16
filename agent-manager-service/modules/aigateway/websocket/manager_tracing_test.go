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

package websocket

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
)

// A tracing change is handed to the tracing hook with this replica's
// connection of the gateway, and never forwarded to the controller; other
// events still are.
func TestTracingChangeGoesToTheHookNotTheController(t *testing.T) {
	hub := &chanHub{subs: map[string]chan eventhub.Event{}}
	m := NewManager(ManagerConfig{MaxConnections: 10, HeartbeatInterval: time.Hour, HeartbeatTimeout: time.Hour}, hub)
	t.Cleanup(m.Shutdown)
	var mu sync.Mutex
	var changed []*Connection
	m.UseTracing(func(c *Connection) {
		mu.Lock()
		defer mu.Unlock()
		changed = append(changed, c)
	})
	tr := &recordingTransport{}
	conn, err := m.Register("gw-1", tr, "token")
	require.NoError(t, err)

	hub.send("gw-1", eventhub.Event{EventType: TracingChangedEvent, EntityID: "tracing:gw-1", EventData: `{"type":"x"}`})
	hub.send("gw-1", eventhub.Event{EventType: "apikey.created", EventData: `{"type":"apikey.created"}`})
	assert.Eventually(t, func() bool { return tr.sentCount() == 1 }, time.Second, 10*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, tr.sentCount(), "a tracing change was forwarded to the controller")
	tr.mu.Lock()
	assert.JSONEq(t, `{"type":"apikey.created"}`, string(tr.sent[0]))
	tr.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []*Connection{conn}, changed)
}

// Without a tracing hook a tracing change is dropped, not forwarded.
func TestTracingChangeWithoutAHookIsDropped(t *testing.T) {
	hub := &chanHub{subs: map[string]chan eventhub.Event{}}
	m := NewManager(ManagerConfig{MaxConnections: 10, HeartbeatInterval: time.Hour, HeartbeatTimeout: time.Hour}, hub)
	t.Cleanup(m.Shutdown)
	tr := &recordingTransport{}
	_, err := m.Register("gw-1", tr, "token")
	require.NoError(t, err)

	hub.send("gw-1", eventhub.Event{EventType: TracingChangedEvent, EntityID: "tracing:gw-1"})
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, tr.sentCount())
}
