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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// stubManaged answers List from rows by core kind, and fails Do.
type stubManaged struct {
	modkit.UnimplementedManaged
	rows   map[string][]modkit.ManagedRow
	listed []string
	err    error
}

func (m *stubManaged) List(_ context.Context, kind string) ([]modkit.ManagedRow, error) {
	m.listed = append(m.listed, kind)
	return m.rows[kind], m.err
}

// fakeImporter records its calls, in a log shared by the importers of a test.
type fakeImporter struct {
	pushedKind string
	log        *[]string
	isSame     bool
	outcome    importOutcome
	applied    int
	removed    int
	gotInput   importInput
}

func (f *fakeImporter) kind() string { return f.pushedKind }
func (f *fakeImporter) unchanged(_ context.Context, in importInput) (string, bool) {
	return in.Snapshot.rowID(f.pushedKind, in.Handle), f.isSame
}

func (f *fakeImporter) apply(_ context.Context, in importInput) importOutcome {
	f.applied++
	f.gotInput = in
	*f.log = append(*f.log, f.pushedKind)
	return f.outcome
}

func (f *fakeImporter) remove(_ context.Context, in importInput) importOutcome {
	f.removed++
	f.gotInput = in
	*f.log = append(*f.log, "remove:"+f.pushedKind)
	return f.outcome
}

type importFixture struct {
	svc       *ArtifactImportService
	managed   *stubManaged
	gateway   *gwmodels.Gateway
	env       uuid.UUID
	importers map[string]*fakeImporter
	calls     []string
}

func newImportFixture(t *testing.T) *importFixture {
	t.Helper()
	f := &importFixture{managed: &stubManaged{rows: map[string][]modkit.ManagedRow{}}, env: uuid.New()}
	f.gateway = &gwmodels.Gateway{UUID: uuid.New(), OUID: "org-1", Name: "gw-one"}
	gateways := NewPlatformGatewayService(&gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			if id == f.gateway.UUID.String() {
				return f.gateway, nil
			}
			return nil, nil //nolint:nilnil // an unknown gateway is a miss, not an error
		},
		GetEnvironmentMappingsByGatewayIDFunc: func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			return []gwmodels.GatewayEnvironmentMapping{{EnvironmentUUID: f.env}}, nil
		},
	})
	deployments := &gwrepomocks.DeploymentRepositoryMock{
		ImportPlacementsFunc: func(context.Context, string, uuid.UUID) (map[uuid.UUID]gwmodels.ImportPlacement, error) {
			return map[uuid.UUID]gwmodels.ImportPlacement{}, nil
		},
	}
	f.svc = NewArtifactImportService(nil, f.managed, deployments, &gwrepomocks.GatewayImportRepositoryMock{},
		&gwrepomocks.LLMProviderTemplateConfigRepositoryMock{}, &gwrepomocks.LLMProviderRepositoryMock{},
		&gwrepomocks.LLMProxyRepositoryMock{}, &gwrepomocks.BudgetRepositoryMock{}, gateways,
		nil, nil, nil, discardLogger())
	f.importers = map[string]*fakeImporter{}
	for _, kind := range []string{kindLLMProviderTemplate, kindLLMProvider, kindLLMProxy, kindMCPProxy} {
		imp := &fakeImporter{pushedKind: kind, log: &f.calls, outcome: importOutcome{ID: "id-" + kind}}
		f.importers[kind] = imp
		f.svc.importers[kind] = imp
	}
	return f
}

func (f *importFixture) run(items ...ImportArtifactRequest) ImportArtifactsResponse {
	return f.svc.Import(context.Background(), "org-1", f.gateway.UUID.String(), items)
}

func importItemOf(dpid, kind, handle, status string) ImportArtifactRequest {
	cfg, _ := json.Marshal(map[string]any{"kind": kind, "metadata": map[string]any{"name": handle}})
	return ImportArtifactRequest{DPID: dpid, Configuration: cfg, Status: status}
}

func TestImportOrdersKinds(t *testing.T) {
	f := newImportFixture(t)

	resp := f.run(
		importItemOf("m", kindMCPProxy, "m1", ImportStatusDeployed),
		importItemOf("x", kindLLMProxy, "x1", ImportStatusDeployed),
		importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed),
		importItemOf("t", kindLLMProviderTemplate, "t1", ImportStatusDeployed),
	)

	assert.Equal(t, []string{kindLLMProviderTemplate, kindLLMProvider, kindLLMProxy, kindMCPProxy}, f.calls)
	assert.Equal(t, 4, resp.Success)
	assert.Equal(t, 0, resp.Failed)
	assert.Equal(t, ImportArtifactResult{ID: "id-" + kindMCPProxy, Status: ImportStatusDeployed, Origin: "gateway_api"}, resp.Artifacts["m"])
}

func TestImportPassesTheGatewayAndSnapshot(t *testing.T) {
	f := newImportFixture(t)
	f.managed.rows["llm_provider/v1"] = []modkit.ManagedRow{{Handle: "p1", ID: "core-1", Revision: 7}}

	deployedAt := time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)
	item := importItemOf("p", kindLLMProvider, "p1", ImportStatusPending)
	item.DeployedAt = &deployedAt
	item.UpdatedAt = deployedAt.Add(-time.Hour)
	f.gateway.Name = strings.Repeat("g", 300)
	f.run(item)

	in := f.importers[kindLLMProvider].gotInput
	assert.EqualValues(t, deployedAt.UnixMicro(), in.Revision)
	assert.Equal(t, strings.Repeat("g", 255), in.SourceLabel)
	assert.Equal(t, "org-1", in.OUID)
	assert.Equal(t, f.gateway, in.Gateway)
	assert.Equal(t, f.env, in.EnvironmentID)
	assert.Equal(t, "p1", in.Handle)
	assert.Equal(t, gwmodels.DeploymentStatusPending, in.Status)
	assert.Equal(t, "core-1", in.Snapshot.Managed["llm_provider"]["p1"].ID)
	assert.ElementsMatch(t, []string{"llm_provider_template/v1", "llm_provider/v1", "mcp_server/v1", "model_endpoint/v1", "model/v1"}, f.managed.listed)
}

func TestImportUndeployedRemoves(t *testing.T) {
	f := newImportFixture(t)

	resp := f.run(importItemOf("p", kindLLMProvider, "p1", ImportStatusUndeployed))

	assert.Equal(t, 1, f.importers[kindLLMProvider].removed)
	assert.Equal(t, 0, f.importers[kindLLMProvider].applied)
	assert.Equal(t, 1, resp.Success)
	assert.Equal(t, ImportStatusUndeployed, resp.Artifacts["p"].Status)
}

func TestImportUnknownKindFailsAlone(t *testing.T) {
	f := newImportFixture(t)

	resp := f.run(
		importItemOf("r", "RestApi", "r1", ImportStatusDeployed),
		importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed),
	)

	assert.Equal(t, `kind "RestApi" is not supported by Agent Control Plane`, resp.Artifacts["r"].Error)
	assert.Equal(t, ImportStatusFailed, resp.Artifacts["r"].Status)
	assert.Equal(t, "", resp.Artifacts["p"].Error)
	assert.Equal(t, 1, resp.Success)
	assert.Equal(t, 1, resp.Failed)
	assert.Equal(t, 2, resp.Total)
}

func TestImportRejectsBadItems(t *testing.T) {
	f := newImportFixture(t)
	notObject := ImportArtifactRequest{DPID: "n", Configuration: json.RawMessage(`[]`), Status: ImportStatusDeployed}

	resp := f.run(
		notObject,
		importItemOf("s", kindLLMProvider, "p1", "weird"),
		importItemOf("ok", kindLLMProvider, "p2", ImportStatusFailed),
	)

	assert.Equal(t, "configuration is not a JSON object", resp.Artifacts["n"].Error)
	assert.Equal(t, `status "weird" is not deployed, pending, failed or undeployed`, resp.Artifacts["s"].Error)
	assert.Equal(t, 1, resp.Success)
	assert.Equal(t, []string{kindLLMProvider}, f.calls)
}

func TestImportHidesInternalErrors(t *testing.T) {
	f := newImportFixture(t)
	f.importers[kindLLMProvider].outcome = importOutcome{Err: errors.New("pq: password=hunter2 refused")}
	f.importers[kindMCPProxy].outcome = importOutcome{Err: fmt.Errorf("wrapped: %w", newItemError("handle %q is taken", "m1"))}

	resp := f.run(
		importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed),
		importItemOf("m", kindMCPProxy, "m1", ImportStatusDeployed),
	)

	assert.Equal(t, "import failed", resp.Artifacts["p"].Error)
	assert.Equal(t, `handle "m1" is taken`, resp.Artifacts["m"].Error)
	assert.Equal(t, 2, resp.Failed)
}

func TestImportSkipsUnchanged(t *testing.T) {
	f := newImportFixture(t)
	f.managed.rows["llm_provider/v1"] = []modkit.ManagedRow{{Handle: "p1", ID: "core-1", Revision: 7}}
	f.importers[kindLLMProvider].isSame = true

	resp := f.run(importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed))

	assert.Equal(t, 0, f.importers[kindLLMProvider].applied)
	assert.Equal(t, 1, resp.Success)
	assert.Equal(t, ImportArtifactResult{ID: "core-1", Status: ImportStatusDeployed, Origin: "gateway_api"}, resp.Artifacts["p"])
}

func TestImportRemovalIsNeverSkipped(t *testing.T) {
	f := newImportFixture(t)
	f.importers[kindLLMProvider].isSame = true

	f.run(importItemOf("p", kindLLMProvider, "p1", ImportStatusUndeployed))

	assert.Equal(t, 1, f.importers[kindLLMProvider].removed)
}

func TestImportFailsEveryItemWhenTheGatewayIsNotTheOrganizations(t *testing.T) {
	f := newImportFixture(t)

	resp := f.svc.Import(context.Background(), "other-org", f.gateway.UUID.String(),
		[]ImportArtifactRequest{importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed)})

	assert.Equal(t, "import failed", resp.Artifacts["p"].Error)
	assert.Equal(t, 1, resp.Failed)
	assert.Empty(t, f.calls)
}

func TestImportFailsEveryItemWhenTheSnapshotFails(t *testing.T) {
	f := newImportFixture(t)
	f.managed.err = errors.New("core down")

	resp := f.run(importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed))

	assert.Equal(t, "import failed", resp.Artifacts["p"].Error)
	assert.Empty(t, f.calls)
}

func TestImportGatewayWithoutEnvironment(t *testing.T) {
	f := newImportFixture(t)
	f.svc.gateways = NewPlatformGatewayService(&gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return f.gateway, nil },
		GetEnvironmentMappingsByGatewayIDFunc: func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			return []gwmodels.GatewayEnvironmentMapping{}, nil
		},
	})

	f.run(importItemOf("p", kindLLMProvider, "p1", ImportStatusDeployed))

	assert.Equal(t, uuid.Nil, f.importers[kindLLMProvider].gotInput.EnvironmentID)
	require.Equal(t, 1, f.importers[kindLLMProvider].applied)
}

func TestWithoutSecretRefs(t *testing.T) {
	cfg := json.RawMessage(`{"a":{"secretRef":"x","b":[{"secretRef":"y","c":1}]},"d":2}`)

	got, err := withoutSecretRefs(cfg)

	require.NoError(t, err)
	assert.JSONEq(t, `{"a":{"b":[{"c":1}]},"d":2}`, string(got))
	same := json.RawMessage(`{"a": 1}`)
	got, err = withoutSecretRefs(same)
	require.NoError(t, err)
	assert.Equal(t, string(same), string(got))
	_, err = withoutSecretRefs(json.RawMessage(`{`))
	assert.Error(t, err)
}

func TestNewArtifactImportServiceRegistersTemplateProviderAndMCPImporters(t *testing.T) {
	f := newImportFixture(t)
	svc := NewArtifactImportService(nil, f.managed, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, discardLogger())

	imp, ok := svc.importers[kindLLMProviderTemplate]
	require.True(t, ok)
	assert.Equal(t, kindLLMProviderTemplate, imp.kind())
	assert.Contains(t, svc.importers, kindLLMProvider)
	assert.Contains(t, svc.importers, kindMCPProxy)
	svc.register(&fakeImporter{pushedKind: kindLLMProxy})
	assert.Contains(t, svc.importers, kindLLMProxy, "register keys an importer by its kind")
}
