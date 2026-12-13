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

package aihub

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func TestCheckPortal(t *testing.T) {
	portal := &Portal{
		ID: uuid.New(), OrgID: testPortalOU, Handle: "partners", DisplayName: "Partners",
		URL: "https://p.example.com", Status: PortalStatusActive,
	}
	portals := &PortalRepositoryMock{
		GetByHandleFunc: func(_ context.Context, orgID, handle string) (*Portal, error) {
			if orgID != testPortalOU || handle != portal.Handle {
				return nil, gorm.ErrRecordNotFound
			}
			return portal, nil
		},
	}
	client := &PortalClientMock{}
	svc := NewConnectionService(portals, stubCredentials{}, client, discardLogger())
	cases := []struct {
		name    string
		err     error
		ok      bool
		failure string
		message string
	}{
		{"accepted", nil, true, "", "accepted this control plane's credential"},
		{
			"key refused", &portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: 401},
			false, "unauthorized", "refused the key",
		},
		{"unreachable", &portalclient.Error{Failure: portalclient.FailureUnreachable}, false, "unreachable", "could not be reached"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client.CheckConnectionFunc = func(context.Context, portalclient.Target) error { return tc.err }
			check, err := svc.CheckPortal(context.Background(), testPortalOU, "partners")
			require.NoError(t, err)
			assert.Equal(t, tc.ok, check.OK)
			assert.Equal(t, tc.failure, check.Failure)
			assert.Contains(t, check.Message, tc.message)
		})
	}
	_, err := svc.CheckPortal(context.Background(), testPortalOU, "nope")
	require.ErrorIs(t, err, ErrPortalNotFound)
}

// An edit that lands between reading the portal and reading its key is noticed: the key is
// read again with the portal's new URL, so it never goes to the URL it replaced.
func TestCheckPortalReadsTheURLAndKeyTogether(t *testing.T) {
	before := &Portal{
		ID: uuid.New(), OrgID: testPortalOU, Handle: "partners", URL: "https://old.example.com",
		Status: PortalStatusActive, UpdatedAt: time.Unix(100, 0),
	}
	after := *before
	after.URL, after.UpdatedAt = "https://new.example.com", time.Unix(200, 0)
	reads := 0
	portals := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) {
			reads++
			if reads == 1 {
				return before, nil
			}
			return &after, nil
		},
	}
	var sentTo []string
	client := &PortalClientMock{CheckConnectionFunc: func(_ context.Context, target portalclient.Target) error {
		sentTo = append(sentTo, target.BaseURL)
		return nil
	}}
	svc := NewConnectionService(portals, stubCredentials{}, client, discardLogger())
	_, err := svc.CheckPortal(context.Background(), testPortalOU, "partners")
	require.NoError(t, err)
	assert.Equal(t, []string{"https://new.example.com"}, sentTo)

	// A portal that keeps changing is not called at all.
	reads = 0
	portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) {
		reads++
		p := *before
		p.UpdatedAt = time.Unix(int64(reads), 0)
		return &p, nil
	}
	sentTo = nil
	_, err = svc.CheckPortal(context.Background(), testPortalOU, "partners")
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Empty(t, sentTo)
}
