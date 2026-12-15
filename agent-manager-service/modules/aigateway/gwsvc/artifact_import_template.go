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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// gatewayTemplate is the part of a pushed LlmProviderTemplate the core's template and the module's token
// extraction keep.
type gatewayTemplate struct {
	Spec gatewayTemplateSpec `json:"spec"`
}

type gatewayTemplateSpec struct {
	DisplayName      string                         `json:"displayName"`
	PromptTokens     *gwmodels.ExtractionIdentifier `json:"promptTokens"`
	CompletionTokens *gwmodels.ExtractionIdentifier `json:"completionTokens"`
	TotalTokens      *gwmodels.ExtractionIdentifier `json:"totalTokens"`
	RemainingTokens  *gwmodels.ExtractionIdentifier `json:"remainingTokens"`
	RequestModel     *gwmodels.ExtractionIdentifier `json:"requestModel"`
	ResponseModel    *gwmodels.ExtractionIdentifier `json:"responseModel"`
	Metadata         *gatewayTemplateMetadata       `json:"metadata"`
}

// gatewayTemplateMetadata and gatewayTemplateAuth are the metadata a pushed template carries for the core.
type gatewayTemplateMetadata struct {
	EndpointURL    string               `json:"endpointUrl,omitempty"`
	Auth           *gatewayTemplateAuth `json:"auth,omitempty"`
	LogoURL        string               `json:"logoUrl,omitempty"`
	OpenapiSpecURL string               `json:"openapiSpecUrl,omitempty"`
}

type gatewayTemplateAuth struct {
	Type        string `json:"type,omitempty"`
	Header      string `json:"header,omitempty"`
	ValuePrefix string `json:"valuePrefix,omitempty"`
}

// tokenExtraction is the module's own part of the template: where the gateway finds token counts.
func (s gatewayTemplateSpec) tokenExtraction() gwmodels.TokenExtraction {
	return gwmodels.TokenExtraction{
		PromptTokens: s.PromptTokens, CompletionTokens: s.CompletionTokens, TotalTokens: s.TotalTokens,
		RemainingTokens: s.RemainingTokens, RequestModel: s.RequestModel, ResponseModel: s.ResponseModel,
	}
}

// coreSpec is the template the core keeps. Its description is left empty, so a person's description stays.
func (s gatewayTemplateSpec) coreSpec(handle string) managedv1.Template {
	t := managedv1.Template{Handle: handle, DisplayName: s.DisplayName}
	if m := s.Metadata; m != nil {
		t.EndpointURL, t.LogoURL, t.OpenAPISpecURL = m.EndpointURL, m.LogoURL, m.OpenapiSpecURL
		if m.Auth != nil {
			t.AuthType, t.AuthHeader, t.AuthValuePrefix = m.Auth.Type, m.Auth.Header, m.Auth.ValuePrefix
		}
	}
	return t
}

// templateImporter keeps a gateway's LLM provider templates as core templates the module manages. A built-in
// template's gateway copy is accepted as it is, and a template a person made is never overwritten.
type templateImporter struct {
	svc *ArtifactImportService
}

func (i *templateImporter) kind() string { return kindLLMProviderTemplate }

// unchanged is true when the module's row already holds this revision.
func (i *templateImporter) unchanged(_ context.Context, in importInput) (string, bool) {
	row, ok := in.Snapshot.Managed[coreKindName(string(managedv1.LLMProviderTemplate))][in.Handle]
	if !ok || row.Revision != in.Revision {
		return "", false
	}
	return row.ID, true
}

// apply writes the core template and the module's rows in one managed unit.
func (i *templateImporter) apply(ctx context.Context, in importInput) importOutcome {
	var doc gatewayTemplate
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutcome{Err: newItemError("configuration is not a valid %s", kindLLMProviderTemplate)}
	}
	s := i.svc
	item := managedv1.Item[managedv1.Template]{
		Spec: doc.Spec.coreSpec(in.Handle), Revision: in.Revision, SourceLabel: in.SourceLabel,
	}
	var id string
	var itemErr error
	err := s.managed.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		// The core reruns the function on a retry, so nothing carries over from an earlier run.
		id, itemErr = "", nil
		res, err := managedv1.Apply(u, managedv1.LLMProviderTemplate, item)
		var clash *modkit.ClashError
		if errors.As(err, &clash) {
			return i.refused(ctx, u, in, clash, &id, &itemErr)
		}
		if err != nil {
			return fmt.Errorf("failed to apply template %q: %w", in.Handle, err)
		}
		tx := u.Tx()
		if res.Outcome != modkit.OutcomeStale {
			if err := s.templateConfigs.PutTx(ctx, tx, in.OUID, in.Handle, doc.Spec.tokenExtraction()); err != nil {
				return fmt.Errorf("failed to store the token extraction of template %q: %w", in.Handle, err)
			}
		}
		if err := s.imports.PutClaim(ctx, tx, gwmodels.ImportClaim{
			OUID: in.OUID, Kind: gwmodels.CoreKindTemplate, Handle: in.Handle, CoreID: res.ID,
		}); err != nil {
			return fmt.Errorf("failed to claim template %q: %w", in.Handle, err)
		}
		if err := s.imports.ClearRefusedTemplate(ctx, tx, in.OUID, in.Gateway.UUID, in.Handle); err != nil {
			return fmt.Errorf("failed to clear the refusal of template %q: %w", in.Handle, err)
		}
		id = res.ID
		return nil
	})
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id, Err: itemErr}
}

// refused handles a template handle the core would not give the module. It returns nil after recording a
// released or refused item, so that record commits and the item's error is reported once the unit is done.
func (i *templateImporter) refused(
	ctx context.Context, u modkit.ManagedTx, in importInput, clash *modkit.ClashError, id *string, itemErr *error,
) error {
	s := i.svc
	tx := u.Tx()
	verdict, err := s.classifyClash(ctx, tx, in.OUID, gwmodels.CoreKindTemplate, in.Handle, clash)
	if err != nil {
		return err
	}
	switch verdict {
	case clashBuiltin:
		*id = clash.ID
		return nil
	case clashReleased:
		if err := dropReleasedImport(ctx, tx, s.imports, s.deployments, in.OUID, gwmodels.CoreKindTemplate, clash.ID); err != nil {
			return err
		}
	case clashUserTwin:
		if err := s.imports.RefuseTemplate(ctx, tx, in.OUID, in.Gateway.UUID, in.Handle); err != nil {
			return fmt.Errorf("failed to refuse template %q: %w", in.Handle, err)
		}
	}
	*itemErr = clashError(verdict, gwmodels.CoreKindTemplate, in.Handle, clash.Owner)
	return nil
}

// remove succeeds with no id: a gateway pushes no undeploy for a template.
func (i *templateImporter) remove(context.Context, importInput) importOutcome { return importOutcome{} }
