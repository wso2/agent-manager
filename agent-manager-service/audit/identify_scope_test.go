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

package audit

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
)

func TestIdentifyOrgFillsTheOrgOfAnAuthenticatedGatewayCall(t *testing.T) {
	ctx, _ := NewRequestScope(context.Background())
	IdentifyActor(ctx, ActorGateway, "gw-1", "api-key")
	IdentifyOrg(ctx, "ou-gw")

	e := BuildEvent(ctx, "gateway:relay-traffic-logs")
	assert.Equal(t, "ou-gw", e.OUID, "the org-scoped audit API finds the record")
	assert.Equal(t, "ou-gw", e.ActorOUID)
	assert.Equal(t, ActorGateway, e.ActorType)
}

func TestIdentifyOrgNeverOverridesTheTokenOrResolvedOrg(t *testing.T) {
	ctx := jwtassertion.ContextWithTokenClaims(context.Background(), &jwtassertion.TokenClaims{Sub: "u", OuId: "ou-token"})
	ctx = orgctx.WithResolvedOrg(ctx, orgctx.ResolvedOrg{OUID: "ou-resolved", OuHandle: "h"})
	ctx, _ = NewRequestScope(ctx)
	IdentifyOrg(ctx, "ou-other")

	e := BuildEvent(ctx, "project:create")
	assert.Equal(t, "ou-resolved", e.OUID)
	assert.Equal(t, "ou-token", e.ActorOUID)
}

func TestIdentifyOrgAndSurfaceAreNoOpsOutsideARequest(t *testing.T) {
	IdentifyOrg(context.Background(), "ou-x")
	IdentifySurface(context.Background(), SurfacePublisher)
	e := BuildEvent(context.Background(), "system:thunder-sync")
	assert.Empty(t, e.OUID)
	assert.Equal(t, SurfaceSystem, e.Surface)
}

func TestIdentifySurfaceRelabelsThePublisherEnvelope(t *testing.T) {
	ctx := jwtassertion.ContextWithTokenClaims(context.Background(), &jwtassertion.TokenClaims{Sub: "scan-client", ClientID: "scan-client", OuId: "ou-1"})
	ctx = WithSource(ctx, Source{Surface: SurfaceAPI})
	ctx, _ = NewRequestScope(ctx)
	IdentifyActor(ctx, ActorService, "scan-client", "shadow-scan-token")
	IdentifySurface(ctx, SurfacePublisher)

	e := BuildEvent(ctx, "shadow-scan:publish")
	assert.Equal(t, ActorService, e.ActorType)
	assert.Equal(t, "shadow-scan-token", e.AuthMethod)
	assert.Equal(t, SurfacePublisher, e.Surface)

	// An explicit option still wins.
	e = BuildEvent(ctx, "shadow-scan:publish", SurfaceOpt(SurfaceInternal))
	assert.Equal(t, SurfaceInternal, e.Surface)
}
