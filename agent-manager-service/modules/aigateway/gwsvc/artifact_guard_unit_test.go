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
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func TestSameGateways(t *testing.T) {
	a, b := uuid.NewString(), uuid.NewString()
	assert.True(t, sameGateways(nil, nil))
	assert.True(t, sameGateways([]string{}, nil))
	assert.True(t, sameGateways([]string{a, b}, []string{b, a}), "order does not matter")
	assert.True(t, sameGateways([]string{a, a}, []string{a}), "repeats do not matter")
	assert.False(t, sameGateways([]string{a}, []string{a, b}))
	assert.False(t, sameGateways([]string{a, b}, []string{a}))
	assert.False(t, sameGateways([]string{a, b}, []string{a, uuid.NewString()}), "same size, different gateway")
	assert.False(t, sameGateways([]string{}, []string{a}))
	assert.True(t, sameGateways([]string{strings.ToUpper(a), b}, []string{b, a}), "an id is compared as a UUID")
}

func statusRows(statuses ...gwmodels.DeploymentStatus) []gwmodels.DeploymentStatusRecord {
	rows := make([]gwmodels.DeploymentStatusRecord, 0, len(statuses))
	for _, s := range statuses {
		rows = append(rows, gwmodels.DeploymentStatusRecord{GatewayUUID: uuid.New(), Status: s})
	}
	return rows
}

func deploymentsReturning(rows []gwmodels.DeploymentStatusRecord, err error) *gwrepomocks.DeploymentRepositoryMock {
	return &gwrepomocks.DeploymentRepositoryMock{
		StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
			return rows, err
		},
	}
}

func TestRequireImportUndeployed(t *testing.T) {
	ctx := context.Background()
	id := uuid.New()

	assert.NoError(t, requireImportUndeployed(ctx, deploymentsReturning(nil, nil), "ou", id), "no rows")
	assert.NoError(t, requireImportUndeployed(ctx,
		deploymentsReturning(statusRows(gwmodels.DeploymentStatusUndeployed, gwmodels.DeploymentStatusUndeployed), nil), "ou", id))
	for _, s := range []gwmodels.DeploymentStatus{gwmodels.DeploymentStatusDeployed, gwmodels.DeploymentStatusDeploying, gwmodels.DeploymentStatusFailed} {
		err := requireImportUndeployed(ctx, deploymentsReturning(statusRows(gwmodels.DeploymentStatusUndeployed, s), nil), "ou", id)
		assert.ErrorIs(t, err, gwerr.ErrArtifactDeployed, "status %s", s)
	}

	boom := errors.New("boom")
	err := requireImportUndeployed(ctx, deploymentsReturning(nil, boom), "ou", id)
	require.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, gwerr.ErrArtifactDeployed)
}

func TestImportPlacedGateways(t *testing.T) {
	ctx := context.Background()
	rows := statusRows(gwmodels.DeploymentStatusDeployed, gwmodels.DeploymentStatusUndeployed, gwmodels.DeploymentStatusFailed)

	placed, err := importPlacedGateways(ctx, deploymentsReturning(rows, nil), "ou", uuid.New())

	require.NoError(t, err)
	assert.Equal(t, []string{rows[0].GatewayUUID.String(), rows[2].GatewayUUID.String()}, placed)

	boom := errors.New("boom")
	_, err = importPlacedGateways(ctx, deploymentsReturning(nil, boom), "ou", uuid.New())
	assert.ErrorIs(t, err, boom)
}

// providerServiceOver is the provider service over a repository holding stored, or nothing when it is nil.
func providerServiceOver(
	stored *gwmodels.LLMProvider, templates *gwrepomocks.LLMProviderTemplateRepositoryMock,
) (*LLMProviderService, *gwrepomocks.LLMProviderRepositoryMock) {
	repo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(string, string) (*gwmodels.LLMProvider, error) {
			if stored == nil {
				return nil, gorm.ErrRecordNotFound
			}
			return stored, nil
		},
		UpdateDetailsFunc: func(context.Context, *gwmodels.LLMProvider, string, string) error { return nil },
	}
	return NewLLMProviderService(nil, repo, templates, NewLLMTemplateStore(), nil, nil, nil, nil, nil, nil), repo
}

// An update reads the provider first, so a missing one is not found whatever the body. Only AMP's own provider has
// the runtime it sends checked; an import's is the gateway's, and is neither checked nor written.
func TestProviderUpdateChecksTheRuntimeOfAMPsOwnOnly(t *testing.T) {
	boom := errors.New("boom")
	templates := func(exists bool, err error) *gwrepomocks.LLMProviderTemplateRepositoryMock {
		return &gwrepomocks.LLMProviderTemplateRepositoryMock{
			ExistsFunc: func(string, string) (bool, error) { return exists, err },
		}
	}
	key, ref := "sk", "ref"
	for name, tc := range map[string]struct {
		runtime   gwmodels.LLMProviderConfig
		templates *gwrepomocks.LLMProviderTemplateRepositoryMock
		want      error
	}{
		"version":          {runtime: gwmodels.LLMProviderConfig{Version: "v1"}, want: httpx.ErrInvalidInput},
		"unknown template": {runtime: gwmodels.LLMProviderConfig{Template: "ghost"}, templates: templates(false, nil), want: gwerr.ErrLLMProviderTemplateNotFound},
		"template lookup":  {runtime: gwmodels.LLMProviderConfig{Template: "ghost"}, templates: templates(false, boom), want: boom},
		"auth": {runtime: gwmodels.LLMProviderConfig{Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
			Auth: &gwmodels.UpstreamAuth{Value: &key, SecretRef: &ref},
		}}}},
		"resilience": {
			runtime: gwmodels.LLMProviderConfig{Resilience: &gwmodels.Resilience{Timeout: gwutil.StrAsStrPointer("15")}},
			want:    httpx.ErrInvalidInput,
		},
		"api key location": {
			runtime: gwmodels.LLMProviderConfig{Security: keySecurity("key", "query")}, want: httpx.ErrInvalidInput,
		},
	} {
		t.Run(name, func(t *testing.T) {
			id := uuid.New()
			update := func() *gwmodels.LLMProvider {
				return &gwmodels.LLMProvider{Description: "d", Configuration: tc.runtime}
			}

			svc, repo := providerServiceOver(nil, tc.templates)
			_, err := svc.Update(context.Background(), id.String(), "ou", update())
			assert.ErrorIs(t, err, gwerr.ErrLLMProviderNotFound, "a missing provider")
			assert.Empty(t, repo.UpdateCalls())

			own := &gwmodels.LLMProvider{UUID: id, Artifact: &gwmodels.Artifact{UUID: id, Origin: gwmodels.OriginControlPlane}}
			svc, repo = providerServiceOver(own, tc.templates)
			_, err = svc.Update(context.Background(), id.String(), "ou", update())
			require.Error(t, err, "AMP's own provider")
			if tc.want != nil {
				assert.ErrorIs(t, err, tc.want)
			}
			assert.Empty(t, repo.UpdateCalls())

			imported := &gwmodels.LLMProvider{UUID: id, Artifact: &gwmodels.Artifact{UUID: id, Origin: gwmodels.OriginGatewayAPI}}
			svc, repo = providerServiceOver(imported, tc.templates)
			_, err = svc.Update(context.Background(), id.String(), "ou", update())
			require.NoError(t, err, "an import")
			require.Len(t, repo.UpdateDetailsCalls(), 1)
			assert.Equal(t, "d", repo.UpdateDetailsCalls()[0].P.Description)
			assert.Empty(t, repo.UpdateCalls())
		})
	}
}

func templateServiceOver(repo *gwrepomocks.LLMProviderTemplateRepositoryMock) *LLMProviderTemplateService {
	return NewLLMProviderTemplateService(repo, NewLLMTemplateStore())
}

func TestTemplateUpdateReadsTheStoredTemplateFirst(t *testing.T) {
	update := &gwmodels.LLMProviderTemplate{Name: "n", Description: "d"}

	missing := &gwrepomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, gorm.ErrRecordNotFound },
	}
	_, err := templateServiceOver(missing).Update("ou", "acme", update)
	assert.ErrorIs(t, err, gwerr.ErrLLMProviderTemplateNotFound)

	boom := errors.New("boom")
	broken := &gwrepomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, boom },
	}
	_, err = templateServiceOver(broken).Update("ou", "acme", update)
	assert.ErrorIs(t, err, boom)
}

func TestTemplateUpdateOfAnImportWritesOnlyTheDescription(t *testing.T) {
	imported := &gwmodels.LLMProviderTemplate{Handle: "acme", Origin: gwmodels.OriginGatewayAPI}
	var gotDescription string
	repo := &gwrepomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProviderTemplate, error) { return imported, nil },
		UpdateDescriptionFunc: func(_, _, description string) error {
			gotDescription = description
			return nil
		},
	}

	_, err := templateServiceOver(repo).Update("ou", "acme", &gwmodels.LLMProviderTemplate{Name: "n", Description: "d"})

	require.NoError(t, err)
	assert.Equal(t, "d", gotDescription)
	assert.Empty(t, repo.UpdateCalls(), "the full update is never used on an import")

	repo.UpdateDescriptionFunc = func(_, _, _ string) error { return gorm.ErrRecordNotFound }
	_, err = templateServiceOver(repo).Update("ou", "acme", &gwmodels.LLMProviderTemplate{Name: "n"})
	assert.ErrorIs(t, err, gwerr.ErrLLMProviderTemplateNotFound, "gone between the read and the write")

	boom := errors.New("boom")
	repo.UpdateDescriptionFunc = func(_, _, _ string) error { return boom }
	_, err = templateServiceOver(repo).Update("ou", "acme", &gwmodels.LLMProviderTemplate{Name: "n"})
	assert.ErrorIs(t, err, boom)
}
