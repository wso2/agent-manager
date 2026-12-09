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

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// managedByWSO2 marks a template the gateway ships built in.
const managedByWSO2 = "wso2"

// gatewayTemplate is the part of a pushed LlmProviderTemplate an organization template keeps.
type gatewayTemplate struct {
	Spec gatewayTemplateSpec `json:"spec"`
}

type gatewayTemplateSpec struct {
	DisplayName      string                                `json:"displayName"`
	ManagedBy        string                                `json:"managedBy"`
	PromptTokens     *gwmodels.ExtractionIdentifier        `json:"promptTokens"`
	CompletionTokens *gwmodels.ExtractionIdentifier        `json:"completionTokens"`
	TotalTokens      *gwmodels.ExtractionIdentifier        `json:"totalTokens"`
	RemainingTokens  *gwmodels.ExtractionIdentifier        `json:"remainingTokens"`
	RequestModel     *gwmodels.ExtractionIdentifier        `json:"requestModel"`
	ResponseModel    *gwmodels.ExtractionIdentifier        `json:"responseModel"`
	Metadata         *gwmodels.LLMProviderTemplateMetadata `json:"metadata"`
}

// writeTo sets the template's name and configuration from the spec. Its description is AMP's and stays.
func (s gatewayTemplateSpec) writeTo(tpl *gwmodels.LLMProviderTemplate) {
	tpl.Name, tpl.Metadata = s.DisplayName, s.Metadata
	tpl.PromptTokens, tpl.CompletionTokens, tpl.TotalTokens = s.PromptTokens, s.CompletionTokens, s.TotalTokens
	tpl.RemainingTokens, tpl.RequestModel, tpl.ResponseModel = s.RemainingTokens, s.RequestModel, s.ResponseModel
}

// templateImporter keeps a gateway's LLM provider templates as organization templates. AMP's built-in templates are
// never written: the gateway's copy of one is accepted as it is, and any other template under its handle is refused.
type templateImporter struct {
	templates *LLMProviderTemplateService
}

// artifactKind is empty: templates live in their own table.
func (i *templateImporter) artifactKind() string { return "" }

// deployed is false: a template is never deployed on its own.
func (i *templateImporter) deployed(context.Context, *gorm.DB, importInput) (gwmodels.ArtifactRef, bool, error) {
	return gwmodels.ArtifactRef{}, false, nil
}

// apply creates the template, or updates an import when this push is newer than its UpdatedAt. in.Mode is not used:
// a template has no deployments to date it, so its UpdatedAt holds the deployedAt that last wrote it.
func (i *templateImporter) apply(_ context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc gatewayTemplate
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindLLMProviderTemplate)
	}
	if i.templates.templateStore.Exists(in.Handle) {
		if doc.Spec.ManagedBy == managedByWSO2 {
			return importOutput{ResultID: in.Handle}, nil
		}
		return importOutput{}, newItemError("template %q is built into Agent Manager", in.Handle)
	}

	repo := i.templates.templateRepo.WithTx(tx)
	tpl, err := repo.GetByHandle(in.Handle, in.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return createImportedTemplate(repo, in, doc.Spec)
	}
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to get template: %w", err)
	}
	// A template AMP created is never the gateway's.
	if !tpl.Imported() {
		return importOutput{}, newItemError(
			"a template named %q was created in Agent Manager; rename the gateway's template to import it", in.Handle)
	}
	// The write re-checks the date, so a newer push that committed since the read is kept, and this one counts as
	// not newer.
	if decideMetadataWrite(false, tpl.Origin, &tpl.UpdatedAt, in.DeployedAt) == writeFullMetadata {
		doc.Spec.writeTo(tpl)
		if _, err := repo.UpdateIfNewer(tpl, *in.DeployedAt); err != nil {
			return importOutput{}, fmt.Errorf("failed to update template: %w", err)
		}
	}
	return importOutput{ResultID: tpl.UUID.String()}, nil
}

// createImportedTemplate creates the organization template the push describes, dated by its deployedAt when set.
func createImportedTemplate(
	repo gwrepo.LLMProviderTemplateRepository, in importInput, spec gatewayTemplateSpec,
) (importOutput, error) {
	tpl := &gwmodels.LLMProviderTemplate{
		OUID: in.OUID, Handle: in.Handle, CreatedBy: importedBy, Origin: gwmodels.OriginGatewayAPI,
	}
	spec.writeTo(tpl)
	if in.DeployedAt != nil {
		tpl.CreatedAt = *in.DeployedAt
	}
	if err := repo.Create(tpl); err != nil {
		return importOutput{}, fmt.Errorf("failed to create template: %w", err)
	}
	return importOutput{ResultID: tpl.UUID.String()}, nil
}
