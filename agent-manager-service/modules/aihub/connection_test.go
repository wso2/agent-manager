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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
)

func TestCheckPortal(t *testing.T) {
	portal := &Portal{
		ID: uuid.New(), OrgID: testPortalOU, Handle: "partners", DisplayName: "Partners",
		URL: "https://p.example.com", OrgHandle: DefaultPortalOrgHandle, Status: PortalStatusActive,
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
		{
			"not a portal", &portalclient.Error{Failure: portalclient.FailureUnexpectedStatus, StatusCode: 404},
			false, "unexpected_status", "did not answer as an API portal",
		},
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
