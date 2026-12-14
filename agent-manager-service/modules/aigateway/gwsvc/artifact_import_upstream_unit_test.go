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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"gorm.io/gorm"
)

func TestResolveImportUpstreamURL(t *testing.T) {
	cfg := json.RawMessage(`{"spec":{"upstream":{"url":"http://svc:8080"}}}`)

	got, err := resolveImportUpstream(cfg, "spec", "upstream")

	require.NoError(t, err)
	assert.Equal(t, "http://svc:8080", got.URL)
	assert.Nil(t, got.TLS)
}

func TestResolveImportUpstreamRef(t *testing.T) {
	cfg := json.RawMessage(`{"spec":{
		"upstream":{"ref":"backend"},
		"upstreamDefinitions":[
			{"name":"other","upstreams":[{"url":"http://other"}]},
			{"name":"backend","basePath":"/mcp","upstreams":[{"url":"http://deepwiki:8080"}],
			 "tls":{"verify":false},"timeout":{"connect":"5s"}}]}}`)

	got, err := resolveImportUpstream(cfg, "spec", "upstream")

	require.NoError(t, err)
	assert.Equal(t, "http://deepwiki:8080/mcp", got.URL)
	assert.JSONEq(t, `{"verify":false}`, string(got.TLS))
	assert.JSONEq(t, `{"connect":"5s"}`, string(got.Timeout))
}

func TestResolveImportUpstreamUnknownRef(t *testing.T) {
	cfg := json.RawMessage(`{"spec":{"upstream":{"ref":"nope"},"upstreamDefinitions":[]}}`)

	_, err := resolveImportUpstream(cfg, "spec", "upstream")

	var ie *itemError
	require.ErrorAs(t, err, &ie)
	assert.Equal(t, `upstream "nope" is not defined in upstreamDefinitions`, ie.msg)
}

func TestResolveImportUpstreamRejectsBadShapes(t *testing.T) {
	for name, cfg := range map[string]string{
		"not an object":    `[]`,
		"no upstream":      `{"spec":{}}`,
		"upstream a list":  `{"spec":{"upstream":[]}}`,
		"neither url/ref":  `{"spec":{"upstream":{}}}`,
		"spec not object":  `{"spec":3}`,
		"empty definition": `{"spec":{"upstream":{"ref":"a"},"upstreamDefinitions":[{"name":"a","upstreams":[]}]}}`,
		"bad definitions":  `{"spec":{"upstream":{"ref":"a"},"upstreamDefinitions":3}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := resolveImportUpstream(json.RawMessage(cfg), "spec", "upstream")
			var ie *itemError
			assert.ErrorAs(t, err, &ie, "the gateway sees what is malformed")
		})
	}
}

func TestClassifyClash(t *testing.T) {
	const handle = "p1"
	claim := func(coreID string, released bool) *gwmodels.ImportClaim {
		return &gwmodels.ImportClaim{CoreID: coreID, Released: released}
	}
	cases := []struct {
		name  string
		clash *modkit.ClashError
		claim *gwmodels.ImportClaim
		want  clashVerdict
	}{
		{"builtin", &modkit.ClashError{Owner: "builtin"}, nil, clashBuiltin},
		{"claimed by this row", &modkit.ClashError{ID: "c1", Owner: "user"}, claim("c1", false), clashReleased},
		{"released claim, another row", &modkit.ClashError{ID: "c2", Owner: "user"}, claim("c1", true), clashReleased},
		{"no claim", &modkit.ClashError{ID: "c1", Owner: "user"}, nil, clashUserTwin},
		{"claim of another row", &modkit.ClashError{ID: "c2", Owner: "user"}, claim("c1", false), clashUserTwin},
		{"other module", &modkit.ClashError{ID: "c1", Owner: "module:ext"}, nil, clashOtherModule},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &ArtifactImportService{imports: &gwrepomocks.GatewayImportRepositoryMock{
				ClaimFunc: func(context.Context, *gorm.DB, string, string, string) (*gwmodels.ImportClaim, error) {
					return tc.claim, nil
				},
			}}

			got, err := svc.classifyClash(context.Background(), nil, "org-1", gwmodels.CoreKindProvider, handle, tc.clash)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClassifyClashClaimReadFails(t *testing.T) {
	svc := &ArtifactImportService{imports: &gwrepomocks.GatewayImportRepositoryMock{
		ClaimFunc: func(context.Context, *gorm.DB, string, string, string) (*gwmodels.ImportClaim, error) {
			return nil, errors.New("db down")
		},
	}}

	_, err := svc.classifyClash(context.Background(), nil, "org-1", gwmodels.CoreKindProvider, "p1",
		&modkit.ClashError{ID: "c1", Owner: "user"})

	assert.ErrorContains(t, err, "db down")
}

func TestClashError(t *testing.T) {
	msg := func(err error) string {
		var ie *itemError
		require.ErrorAs(t, err, &ie)
		return ie.msg
	}

	assert.Equal(t, "released in Agent Control Plane; no longer imported",
		msg(clashError(clashReleased, gwmodels.CoreKindProvider, "p1", "user")))
	assert.Equal(t, `an artifact named "p1" was created in Agent Control Plane; rename the gateway's artifact to import it`,
		msg(clashError(clashUserTwin, gwmodels.CoreKindProvider, "p1", "user")))
	assert.Equal(t, `a template named "t1" was created in Agent Control Plane; rename the gateway's template to import it`,
		msg(clashError(clashUserTwin, gwmodels.CoreKindTemplate, "t1", "user")))
	assert.Equal(t, `an artifact named "p1" is managed by ext in Agent Control Plane`,
		msg(clashError(clashOtherModule, gwmodels.CoreKindProvider, "p1", "module:ext")))
	assert.Equal(t, `an artifact named "p1" was created in Agent Control Plane; rename the gateway's artifact to import it`,
		msg(clashError(clashBuiltin, gwmodels.CoreKindProvider, "p1", "builtin")))
}

func TestResolveImportUpstreamJoinsTheBasePath(t *testing.T) {
	for name, tc := range map[string]struct{ url, basePath, want string }{
		"leading slash":     {"http://h:1", "/mcp", "http://h:1/mcp"},
		"no leading slash":  {"http://h:1", "mcp", "http://h:1/mcp"},
		"url ends in slash": {"http://h:1/", "/mcp", "http://h:1/mcp"},
		"both slashes":      {"http://h:1/", "mcp", "http://h:1/mcp"},
		"empty base path":   {"http://h:1/", "", "http://h:1/"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := json.RawMessage(`{"spec":{"upstream":{"ref":"b"},"upstreamDefinitions":[` +
				`{"name":"b","basePath":"` + tc.basePath + `","upstreams":[{"url":"` + tc.url + `"}]}]}}`)

			got, err := resolveImportUpstream(cfg, "spec", "upstream")

			require.NoError(t, err)
			assert.Equal(t, tc.want, got.URL)
		})
	}
}
