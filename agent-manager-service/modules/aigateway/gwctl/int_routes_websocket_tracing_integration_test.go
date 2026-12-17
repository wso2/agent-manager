//go:build integration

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

package gwctl_test

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtracing"
)

// wsMessage is a message the controller reads.
type wsMessage struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// connectGateway opens the controller's WebSocket to the internal server with
// token, listing accept in the accept-events header unless it is empty, and
// returns what it reads within wait.
func connectGateway(t *testing.T, srv *httptest.Server, token, accept string, wait time.Duration) []wsMessage {
	t.Helper()
	header := http.Header{"api-key": {token}}
	if accept != "" {
		header.Set(gwctl.AcceptEventsHeader, accept)
	}
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/internal/v1/ws/gateways/connect"
	conn, resp, err := websocket.DefaultDialer.Dial(url, header)
	require.NoError(t, err)
	_ = resp.Body.Close()
	defer func() { _ = conn.Close() }()
	var got []wsMessage
	deadline := time.Now().Add(wait)
	for {
		require.NoError(t, conn.SetReadDeadline(deadline))
		_, raw, err := conn.ReadMessage()
		var nerr net.Error
		if errors.As(err, &nerr) && nerr.Timeout() {
			return got
		}
		require.NoError(t, err)
		var m wsMessage
		require.NoError(t, json.Unmarshal(raw, &m))
		got = append(got, m)
	}
}

// tracingEvents are the payloads of the tracing events in got.
func tracingEvents(got []wsMessage) []string {
	var out []string
	for _, m := range got {
		if m.Type == gwtracing.EventType {
			out = append(out, string(m.Payload))
		}
	}
	return out
}

// With the observability module off, a controller that lists the tracing
// event is sent no address when it connects, so it uses its own tracing
// settings; one that doesn't is sent no tracing event at all.
func TestTheWebSocketSendsTheTracingEventOnlyToAControllerThatAcceptsIt(t *testing.T) {
	a := newINTAPI(t)
	srv := httptest.NewServer(a.internal)
	t.Cleanup(srv.Close)
	released := gwtest.Gateway(t, db.GetDB(), a.org, gwmodels.GatewayRoleBoth)
	releasedToken, _ := a.intNewToken(released.UUID)

	got := connectGateway(t, srv, a.token, "some.other.event, "+gwtracing.EventType, 2*time.Second)
	require.NotEmpty(t, got)
	assert.Equal(t, "connection.ack", got[0].Type)
	assert.Equal(t, []string{`{"endpoint":""}`}, tracingEvents(got), "no address and no key")

	got = connectGateway(t, srv, releasedToken, "", time.Second)
	require.NotEmpty(t, got)
	assert.Equal(t, "connection.ack", got[0].Type)
	assert.Empty(t, tracingEvents(got), "a controller that doesn't accept the event was sent it")
}
