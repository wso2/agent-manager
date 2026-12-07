// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

type heartbeatTransport struct {
	Transport
	pings     int
	closeCode int
}

func (t *heartbeatTransport) EnablePongHandler(func(string) error) {}

func (t *heartbeatTransport) SendPing() error {
	t.pings++
	return nil
}

func (t *heartbeatTransport) Close(code int, _ string) error {
	t.closeCode = code
	return nil
}

func TestHeartbeatClosesConnectionWhenTokenCannotBeVerified(t *testing.T) {
	cases := []struct {
		name  string
		check func(context.Context) (bool, error)
	}{
		{name: "revoked token", check: func(context.Context) (bool, error) { return false, nil }},
		{name: "database error", check: func(context.Context) (bool, error) { return false, errors.New("database unavailable") }},
		{name: "lookup timeout", check: func(ctx context.Context) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := DefaultManagerConfig()
				affectedToken := uuid.New()
				validToken := uuid.New()
				var unavailable atomic.Bool
				check := func(ctx context.Context, tokenID uuid.UUID) (bool, error) {
					if tokenID == affectedToken && unavailable.Load() {
						return tc.check(ctx)
					}
					return tokenID == affectedToken || tokenID == validToken, nil
				}

				first := NewManager(cfg, nil, check)
				defer first.Shutdown()
				second := NewManager(cfg, nil, check)
				defer second.Shutdown()
				affectedTransport := &heartbeatTransport{}
				validTransport := &heartbeatTransport{}
				affected, err := first.Register(t.Context(), "gateway", affectedTransport, affectedToken)
				require.NoError(t, err)
				valid, err := second.Register(t.Context(), "gateway", validTransport, validToken)
				require.NoError(t, err)

				unavailable.Store(true)
				time.Sleep(cfg.HeartbeatInterval + gatewayTokenCheckTimeout)
				synctest.Wait()

				require.True(t, affected.IsClosed())
				require.Equal(t, websocket.ClosePolicyViolation, affectedTransport.closeCode)
				require.Zero(t, affectedTransport.pings)
				require.Empty(t, first.GetConnections("gateway"))
				require.False(t, valid.IsClosed())
				require.Equal(t, 1, validTransport.pings)
				require.Equal(t, []*Connection{valid}, second.GetConnections("gateway"))
			})
		})
	}
}

func TestRegisterKeepsCurrentConnectionWhenReplacementTokenIsInactive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		validToken := uuid.New()
		manager := NewManager(DefaultManagerConfig(), nil, func(_ context.Context, id uuid.UUID) (bool, error) {
			return id == validToken, nil
		})
		defer manager.Shutdown()

		current, err := manager.Register(t.Context(), "gateway", &heartbeatTransport{}, validToken)
		require.NoError(t, err)

		replacement, err := manager.Register(t.Context(), "gateway", &heartbeatTransport{}, uuid.New())
		require.Error(t, err)
		require.Nil(t, replacement)
		require.False(t, current.IsClosed())
		require.Equal(t, []*Connection{current}, manager.GetConnections("gateway"))
	})
}
