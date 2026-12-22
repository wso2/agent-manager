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

package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	ws "github.com/wso2/agent-manager/agent-manager-service/websocket"
)

// Pongs are only handled while the connection is being read, so sending the application key links must
// not delay reading: a hung OpenChoreo would otherwise time out the heartbeat of a healthy gateway.
func TestConnect_StaysConnectedWhileEnvironmentLookupHangs(t *testing.T) {
	const heartbeatTimeout = 250 * time.Millisecond
	prefix := uuid.NewString()
	plainToken, salt := prefix+"-secret", []byte("salt")
	hash := sha256.Sum256(append([]byte(plainToken), salt...))
	gateway := &models.Gateway{UUID: uuid.New(), OUID: "ou-1", Name: "edge"}
	token := &models.GatewayToken{
		UUID: uuid.New(), GatewayUUID: gateway.UUID, TokenPrefix: prefix,
		TokenHash: hex.EncodeToString(hash[:]), Salt: hex.EncodeToString(salt),
	}
	disconnected := make(chan struct{})
	gateways := &repomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(context.Context, string) (*models.GatewayToken, error) { return token, nil },
		GetByUUIDFunc:              func(string) (*models.Gateway, error) { return gateway, nil },
		MarkConnectedFunc:          func(context.Context, string, time.Time) error { return nil },
		MarkDisconnectedFunc: func(context.Context, string, time.Time) (bool, error) {
			close(disconnected)
			return true, nil
		},
	}

	lookupStarted, lookupEnded := make(chan context.Context, 1), make(chan struct{})
	release := make(chan struct{})
	openChoreo := &clientmocks.OpenChoreoClientMock{
		ListEnvironmentsFunc: func(ctx context.Context, _ string) ([]*models.EnvironmentResponse, error) {
			defer close(lookupEnded)
			lookupStarted <- ctx
			select {
			case <-ctx.Done():
			case <-release:
			}
			return nil, context.Canceled
		},
	}
	apps := &repomocks.AIApplicationRepositoryMock{
		ListByOrgFunc: func(context.Context, string) ([]models.AIApplication, error) {
			return []models.AIApplication{{UUID: uuid.New(), EnvironmentName: "dev"}}, nil
		},
	}
	applications := services.NewAIApplicationService(apps, &repomocks.APIKeyRepositoryMock{}, gateways,
		nil, openChoreo, slog.New(slog.DiscardHandler))

	manager := ws.NewManager(ws.ManagerConfig{
		MaxConnections: 1, HeartbeatInterval: 25 * time.Millisecond, HeartbeatTimeout: heartbeatTimeout,
	}, nil, func(context.Context, uuid.UUID) (bool, error) { return true, nil })
	ctrl := NewWebSocketController(manager, nil, services.NewPlatformGatewayService(gateways, nil), nil, applications, 10)
	server := httptest.NewServer(http.HandlerFunc(ctrl.Connect))
	t.Cleanup(func() {
		close(release)
		manager.Shutdown()
		ctrl.Close()
		server.Close()
	})

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"),
		http.Header{"api-key": {plainToken}})
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	defer func() { _ = conn.Close() }()
	go func() {
		// Reading answers the server's pings.
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	var lookupCtx context.Context
	select {
	case lookupCtx = <-lookupStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the environment lookup did not start")
	}
	_, bounded := lookupCtx.Deadline()
	assert.True(t, bounded, "the lookup must not be able to hang forever")

	time.Sleep(3 * heartbeatTimeout)
	require.Equal(t, 1, manager.GetConnectionCount(), "a healthy gateway must stay connected")

	require.NoError(t, conn.Close())
	for name, done := range map[string]chan struct{}{"disconnect": disconnected, "end of the lookup": lookupEnded} {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("closing the connection did not lead to: %s", name)
		}
	}
}
