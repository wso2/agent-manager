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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// managedByWSO2 marks a template the gateway ships built in.
const managedByWSO2 = "wso2"

// gatewayTemplate is the part of a pushed LlmProviderTemplate an organization template keeps.
type gatewayTemplate struct {
	Spec struct {
		DisplayName      string                                `json:"displayName"`
		ManagedBy        string                                `json:"managedBy"`
		PromptTokens     *gwmodels.ExtractionIdentifier        `json:"promptTokens"`
		CompletionTokens *gwmodels.ExtractionIdentifier        `json:"completionTokens"`
		TotalTokens      *gwmodels.ExtractionIdentifier        `json:"totalTokens"`
		RemainingTokens  *gwmodels.ExtractionIdentifier        `json:"remainingTokens"`
		RequestModel     *gwmodels.ExtractionIdentifier        `json:"requestModel"`
		ResponseModel    *gwmodels.ExtractionIdentifier        `json:"responseModel"`
		Metadata         *gwmodels.LLMProviderTemplateMetadata `json:"metadata"`
	} `json:"spec"`
}

// templateImporter keeps a gateway's LLM provider templates as organization templates. AMP's built-in templates are
// never written: the gateway's copy of one is accepted as it is, and any other template under its handle is refused.
type templateImporter struct {
	templates *LLMProviderTemplateService
	imports   gwrepo.GatewayImportRepository
}

func newTemplateImporter(templates *LLMProviderTemplateService, imports gwrepo.GatewayImportRepository) kindImporter {
	return &templateImporter{templates: templates, imports: imports}
}

// artifactKind is empty: templates live in their own table.
func (i *templateImporter) artifactKind() string { return "" }

func (i *templateImporter) apply(_ context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc gatewayTemplate
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindLLMProviderTemplate)
	}
	if i.templates.templateStore.Exists(in.Handle) {
		if doc.Spec.ManagedBy == managedByWSO2 {
			return importOutput{Builtin: true}, nil
		}
		return importOutput{}, newItemError("template %q is built into Agent Manager", in.Handle)
	}

	spec := doc.Spec
	tpl := &gwmodels.LLMProviderTemplate{
		OUID: in.OUID, Handle: in.Handle, Name: spec.DisplayName, CreatedBy: importedBy,
		Metadata: spec.Metadata, PromptTokens: spec.PromptTokens, CompletionTokens: spec.CompletionTokens,
		TotalTokens: spec.TotalTokens, RemainingTokens: spec.RemainingTokens, RequestModel: spec.RequestModel,
		ResponseModel: spec.ResponseModel,
	}
	repo := i.templates.templateRepo.WithTx(tx)
	if in.Record == nil {
		if err := repo.Create(tpl); err != nil {
			return importOutput{}, fmt.Errorf("failed to create template: %w", err)
		}
	} else {
		if err := repo.Update(tpl); err != nil {
			return importOutput{}, fmt.Errorf("failed to update template: %w", err)
		}
		tpl.UUID = in.Record.TargetID
	}
	return importOutput{TemplateID: &tpl.UUID}, nil
}

// remove deletes the template and its record, unless a provider of the organization still uses the template; then
// both stay, as they do when AMP's own delete is refused.
func (i *templateImporter) remove(ctx context.Context, tx *gorm.DB, in importInput) error {
	err := i.templates.templateRepo.WithTx(tx).Delete(in.Handle, in.OUID)
	if errors.Is(err, gwerr.ErrLLMProviderTemplateInUse) {
		return nil
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to delete template: %w", err)
	}
	return i.imports.WithTx(tx).Delete(ctx, in.OUID, in.Record.TargetID)
}
