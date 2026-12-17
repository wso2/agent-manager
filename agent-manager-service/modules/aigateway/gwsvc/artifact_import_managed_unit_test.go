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
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

var importNow = time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)

func TestApplyErrorPassesOnlyValidationReasons(t *testing.T) {
	invalid := applyError("provider", "openai", httpx.NewInvalidInputError("Unknown template", `no LLM provider template "x"`))
	assert.Equal(t, `Unknown template: no LLM provider template "x"`, itemErrorText(invalid))

	bare := applyError("provider", "openai", httpx.NewValidationError("Invalid provider", ""))
	assert.Equal(t, "Invalid provider", itemErrorText(bare))

	cause := errors.New("connection reset")
	other := applyError("provider", "openai", cause)
	var ie *itemError
	assert.False(t, errors.As(other, &ie), "any other error stays internal")
	assert.ErrorIs(t, other, cause)
}

func TestImportRevisionPrefersDeployedAt(t *testing.T) {
	deployed := time.Date(2026, 12, 14, 10, 0, 0, 123456000, time.UTC)
	it := ImportArtifactRequest{
		DeployedAt: &deployed, UpdatedAt: deployed.Add(-time.Hour), CreatedAt: deployed.Add(-2 * time.Hour),
	}

	assert.EqualValues(t, 1797242400123456, importRevision(it, kindLLMProvider, importNow))
}

func TestImportRevisionFallsBack(t *testing.T) {
	created, updated := importNow.Add(-2*time.Hour), importNow.Add(-time.Hour)

	assert.EqualValues(t, updated.UnixMicro(),
		importRevision(ImportArtifactRequest{CreatedAt: created, UpdatedAt: updated}, kindMCPProxy, importNow))
	assert.EqualValues(t, created.UnixMicro(),
		importRevision(ImportArtifactRequest{CreatedAt: created}, kindMCPProxy, importNow))
}

func TestImportRevisionTemplateUsesUpdatedAt(t *testing.T) {
	deployed, updated := importNow.Add(-time.Minute), importNow.Add(-time.Hour)
	it := ImportArtifactRequest{DeployedAt: &deployed, UpdatedAt: updated, CreatedAt: updated.Add(-time.Hour)}

	assert.EqualValues(t, updated.UnixMicro(), importRevision(it, kindLLMProviderTemplate, importNow))
	it.UpdatedAt = time.Time{}
	assert.EqualValues(t, it.CreatedAt.UnixMicro(), importRevision(it, kindLLMProviderTemplate, importNow))
}

func TestImportRevisionCapsFuture(t *testing.T) {
	future := importNow.Add(time.Hour)

	got := importRevision(ImportArtifactRequest{DeployedAt: &future}, kindLLMProvider, importNow)

	assert.EqualValues(t, importNow.Add(5*time.Minute).UnixMicro(), got)
}

func TestImportSourceLabelCutsAt255Runes(t *testing.T) {
	long := strings.Repeat("é€", 150)

	got := importSourceLabel(long)

	assert.True(t, utf8.ValidString(got))
	assert.Equal(t, 255, utf8.RuneCountInString(got))
	assert.True(t, strings.HasPrefix(long, got))
	assert.Equal(t, "gw-one", importSourceLabel("gw-one"))
}

func TestImportRevisionWithNoTimestamps(t *testing.T) {
	assert.EqualValues(t, 0, importRevision(ImportArtifactRequest{}, kindLLMProvider, importNow))
	assert.EqualValues(t, 0, importRevision(ImportArtifactRequest{}, kindLLMProviderTemplate, importNow))
}
