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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
)

// The gateway's kind names for Models and model endpoints, which are also AMP's artifact kinds.
const (
	kindModel         = gwmodels.KindModel
	kindModelEndpoint = gwmodels.KindModelEndpoint
)

// pushedModelEndpointSpec is the part of a gateway's ModelEndpoint AMP keeps. The gateway's resilience, vhost and
// fault policies stay in the recorded deployment only.
type pushedModelEndpointSpec struct {
	DisplayName     string `json:"displayName"`
	Version         string `json:"version"`
	Context         string `json:"context"`
	InboundTemplate string `json:"inboundTemplate"`
	// Policies is nil when the gateway's list is absent, which the gateway serves with api-key-auth.
	Policies     *[]gwmodels.GatewayPolicy `json:"policies"`
	Transformers []pushedModelTransformer  `json:"transformers"`
}

type pushedModelTransformer struct {
	Provider *string                `json:"provider"`
	Template *string                `json:"template"`
	Type     string                 `json:"type"`
	Version  *string                `json:"version"`
	Params   map[string]interface{} `json:"params"`
}

// pushedModelSpec is the part of a gateway's Model AMP keeps. A target's auth, a credential, is never kept.
type pushedModelSpec struct {
	DisplayName   string                   `json:"displayName"`
	Version       string                   `json:"version"`
	ModelName     string                   `json:"modelName"`
	Endpoints     []string                 `json:"endpoints"`
	Targets       []pushedModelTarget      `json:"targets"`
	Routing       *gwmodels.ModelRouting   `json:"routing"`
	Policies      []gwmodels.GatewayPolicy `json:"policies"`
	FaultPolicies []gwmodels.GatewayPolicy `json:"faultPolicies"`
}

type pushedModelTarget struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Alias    string `json:"alias"`
}

type pushedSpecDoc[T any] struct {
	Spec T `json:"spec"`
}

// modelRepo is the Model repository in the push's transaction.
func modelRepo(ctx context.Context, tx *gorm.DB) (context.Context, gwrepo.ModelRepository) {
	return gwtx.With(ctx, tx), gwrepo.NewModelRepo(tx)
}

// importedProviderID resolves a provider the gateway names by handle to AMP's provider; an unknown one fails the item.
func importedProviderID(ctx context.Context, repo gwrepo.ModelRepository, ouID, handle, field string) (uuid.UUID, error) {
	if handle == "" {
		return uuid.Nil, newItemError("%s names no provider", field)
	}
	id, err := repo.ArtifactID(ctx, ouID, gwmodels.KindLLMProvider, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, newItemError("%s: LLM provider %q does not exist in Agent Manager", field, handle)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to resolve provider: %w", err)
	}
	return id, nil
}

// checkImportedNameVersion fails the item when another artifact of the organization holds the name and version,
// which the artifacts table's unique key would otherwise reject.
func checkImportedNameVersion(tx *gorm.DB, artifacts gwrepo.ArtifactRepository, in importInput, name, version string) error {
	var self *uuid.UUID
	if in.Existing != nil {
		self = &in.Existing.UUID
	}
	taken, err := artifacts.WithTx(tx).NameVersionTaken(in.OUID, name, version, self)
	if err != nil {
		return err
	}
	if taken {
		return newItemError("an artifact named %q version %q already exists in Agent Manager", name, version)
	}
	return nil
}

// modelEndpointImporter keeps a gateway's model endpoints, the default `openai` endpoint each gateway provisions
// included, as endpoints of the organization. The gateway runs each one, so AMP never renders or places it.
type modelEndpointImporter struct {
	artifacts gwrepo.ArtifactRepository
}

func (i *modelEndpointImporter) artifactKind() string { return gwmodels.KindModelEndpoint }

func (i *modelEndpointImporter) deployed(_ context.Context, _ *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
	if in.Existing == nil {
		return gwmodels.ArtifactRef{}, false, nil
	}
	return endpointRef(in.OUID, in.Existing.UUID, in.Existing.Handle), true, nil
}

// apply creates the endpoint, or rewrites an import a newer push describes; its description is AMP's and is kept.
// Otherwise it writes nothing, and only the gateway's deployment is recorded.
func (i *modelEndpointImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc pushedSpecDoc[pushedModelEndpointSpec]
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindModelEndpoint)
	}
	ctx, repo := modelRepo(ctx, tx)

	var stored *gwmodels.ModelEndpoint
	if in.Existing != nil {
		var err error
		if stored, err = repo.GetEndpoint(ctx, in.OUID, in.Existing.UUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to get model endpoint: %w", err)
		}
	}
	if in.Existing == nil || in.Mode == writeFullMetadata {
		cfg, err := i.config(ctx, tx, repo, in, doc.Spec)
		if err != nil {
			return importOutput{}, err
		}
		if stored == nil {
			stored = &gwmodels.ModelEndpoint{OrgID: in.OUID, CreatedBy: importedBy, Configuration: cfg}
			if err := repo.CreateEndpoint(ctx, stored); err != nil {
				return importOutput{}, fmt.Errorf("failed to create model endpoint: %w", err)
			}
			if err := i.artifacts.MarkImported(tx, in.OUID, stored.UUID); err != nil {
				return importOutput{}, fmt.Errorf("failed to mark model endpoint imported: %w", err)
			}
		} else {
			stored.Configuration = cfg
			if err := repo.UpdateEndpoint(ctx, stored); err != nil {
				return importOutput{}, fmt.Errorf("failed to update model endpoint: %w", err)
			}
		}
	}
	return importOutput{Deployed: endpointRef(in.OUID, stored.UUID, in.Handle), Content: in.Config}, nil
}

// config is the endpoint configuration a push describes. Transformers name providers by handle, which AMP keeps as
// its provider ids; an api-key-auth policy is the endpoint's API key security, as AMP's own endpoints keep it.
func (i *modelEndpointImporter) config(
	ctx context.Context, tx *gorm.DB, repo gwrepo.ModelRepository, in importInput, spec pushedModelEndpointSpec,
) (gwmodels.ModelEndpointConfig, error) {
	if spec.DisplayName == "" || spec.Version == "" {
		return gwmodels.ModelEndpointConfig{}, newItemError("%s needs a displayName and a version", kindModelEndpoint)
	}
	if spec.Context == "" && in.Handle == gwmodels.DefaultModelEndpointHandle {
		spec.Context = gwmodels.DefaultModelEndpointContext
	}
	if spec.Context == "" {
		return gwmodels.ModelEndpointConfig{}, newItemError("%s needs a context", kindModelEndpoint)
	}
	if spec.InboundTemplate == "" {
		spec.InboundTemplate = gwmodels.ModelInboundOpenAI
	}
	if err := checkImportedNameVersion(tx, i.artifacts, in, spec.DisplayName, spec.Version); err != nil {
		return gwmodels.ModelEndpointConfig{}, err
	}
	cfg := gwmodels.ModelEndpointConfig{
		Name: spec.DisplayName, Handle: in.Handle, Version: spec.Version, Context: normalizeModelContext(spec.Context),
		InboundFormat: spec.InboundTemplate, Security: gwmodels.ModelEndpointSecurity{Enabled: spec.Policies == nil},
	}
	if spec.Policies != nil {
		for _, p := range *spec.Policies {
			if p.Name == apiKeyAuthPolicyName {
				cfg.Security.Enabled = true
				continue
			}
			cfg.Policies = append(cfg.Policies, p)
		}
	}
	for n, t := range spec.Transformers {
		entry := gwmodels.ModelEndpointTransformer{Type: t.Type, Version: t.Version, Params: t.Params, Template: t.Template}
		if t.Provider != nil {
			id, err := importedProviderID(ctx, repo, in.OUID, *t.Provider, fmt.Sprintf("transformers[%d]", n))
			if err != nil {
				return gwmodels.ModelEndpointConfig{}, err
			}
			resolved := id.String()
			entry.ProviderID, entry.Template = &resolved, nil
		}
		cfg.Transformers = append(cfg.Transformers, entry)
	}
	return cfg, nil
}

func endpointRef(ouID string, id uuid.UUID, handle string) gwmodels.ArtifactRef {
	return gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindModelEndpoint, Handle: handle}
}

// modelImporter keeps a gateway's Models as Models of the organization. The gateway runs each one, so AMP never
// renders or places it; AMP may still change its description and issue its API keys.
type modelImporter struct {
	artifacts gwrepo.ArtifactRepository
}

func (i *modelImporter) artifactKind() string { return gwmodels.KindModel }

func (i *modelImporter) deployed(_ context.Context, _ *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
	if in.Existing == nil {
		return gwmodels.ArtifactRef{}, false, nil
	}
	return modelRef(in.OUID, in.Existing.UUID, in.Existing.Handle), true, nil
}

// apply creates the Model, or rewrites an import a newer push describes; its description is AMP's and is kept.
// Otherwise it writes nothing, and only the gateway's deployment is recorded. The recorded content never holds a
// target's credential.
func (i *modelImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc pushedSpecDoc[pushedModelSpec]
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindModel)
	}
	content, err := withoutTargetAuth(in.Config)
	if err != nil {
		return importOutput{}, err
	}
	ctx, repo := modelRepo(ctx, tx)

	var stored *gwmodels.Model
	if in.Existing != nil {
		if stored, err = repo.GetModel(ctx, in.OUID, in.Existing.UUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to get model: %w", err)
		}
	}
	if in.Existing == nil || in.Mode == writeFullMetadata {
		m, err := i.model(ctx, tx, repo, in, doc.Spec)
		if err != nil {
			return importOutput{}, err
		}
		if stored == nil {
			m.CreatedBy = importedBy
			if err := repo.CreateModel(ctx, m); err != nil {
				return importOutput{}, fmt.Errorf("failed to create model: %w", err)
			}
			if err := i.artifacts.MarkImported(tx, in.OUID, m.UUID); err != nil {
				return importOutput{}, fmt.Errorf("failed to mark model imported: %w", err)
			}
		} else {
			m.UUID, m.Description, m.CreatedBy, m.Status = stored.UUID, stored.Description, stored.CreatedBy, stored.Status
			if err := repo.UpdateModel(ctx, m); err != nil {
				return importOutput{}, fmt.Errorf("failed to update model: %w", err)
			}
		}
		stored = m
	}
	return importOutput{Deployed: modelRef(in.OUID, stored.UUID, in.Handle), Content: content}, nil
}

// model is the Model a push describes, with its targets' providers and its endpoints resolved in AMP.
func (i *modelImporter) model(
	ctx context.Context, tx *gorm.DB, repo gwrepo.ModelRepository, in importInput, spec pushedModelSpec,
) (*gwmodels.Model, error) {
	if spec.DisplayName == "" || spec.Version == "" || spec.ModelName == "" {
		return nil, newItemError("%s needs a displayName, a version and a modelName", kindModel)
	}
	if len(spec.Targets) == 0 {
		return nil, newItemError("%s needs at least one target", kindModel)
	}
	if err := checkImportedNameVersion(tx, i.artifacts, in, spec.DisplayName, spec.Version); err != nil {
		return nil, err
	}
	self := uuid.Nil
	if in.Existing != nil {
		self = in.Existing.UUID
	}
	taken, err := repo.ModelNameTaken(ctx, in.OUID, spec.ModelName, self)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, newItemError("another model of the organization already serves the model name %q", spec.ModelName)
	}
	if len(spec.Endpoints) == 0 {
		spec.Endpoints = []string{gwmodels.DefaultModelEndpointHandle}
	}
	for _, handle := range spec.Endpoints {
		if handle == gwmodels.DefaultModelEndpointHandle {
			continue
		}
		if _, err := repo.GetEndpointByHandle(ctx, in.OUID, handle); errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, newItemError("model endpoint %q does not exist in Agent Manager", handle)
		} else if err != nil {
			return nil, fmt.Errorf("failed to get model endpoint: %w", err)
		}
	}
	m := &gwmodels.Model{
		OrgID: in.OUID, ModelName: spec.ModelName,
		Configuration: gwmodels.ModelConfig{
			Name: spec.DisplayName, Handle: in.Handle, Version: spec.Version, Endpoints: spec.Endpoints,
			Routing: spec.Routing, Policies: spec.Policies, FaultPolicies: spec.FaultPolicies,
		},
	}
	for n, t := range spec.Targets {
		id, err := importedProviderID(ctx, repo, in.OUID, t.Provider, fmt.Sprintf("targets[%d]", n))
		if err != nil {
			return nil, err
		}
		target := gwmodels.ModelTarget{OrgID: in.OUID, Position: n, ProviderID: id, UpstreamName: t.Name}
		if t.Alias != "" {
			alias := t.Alias
			target.Alias = &alias
		}
		m.Targets = append(m.Targets, target)
	}
	return m, nil
}

func modelRef(ouID string, id uuid.UUID, handle string) gwmodels.ArtifactRef {
	return gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindModel, Handle: handle}
}

// withoutTargetAuth is the Model configuration with each target's auth removed: it is a credential, and AMP neither
// keeps nor shows it.
func withoutTargetAuth(cfg json.RawMessage) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &obj); err != nil {
		return nil, newItemError("configuration is not a JSON object")
	}
	for k := range obj {
		if k != "spec" && strings.EqualFold(k, "spec") {
			return nil, newItemError("configuration has %q where %q is expected", k, "spec")
		}
	}
	raw, ok := obj["spec"]
	if !ok {
		return cfg, nil
	}
	var spec map[string]json.RawMessage
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, newItemError("configuration's spec is not a JSON object")
	}
	var targets []map[string]json.RawMessage
	if t, ok := spec["targets"]; ok {
		if err := json.Unmarshal(t, &targets); err != nil {
			return nil, newItemError("configuration's spec.targets is not a list")
		}
	}
	for _, t := range targets {
		for k := range t {
			if strings.EqualFold(k, "auth") {
				delete(t, k)
			}
		}
	}
	if targets != nil {
		b, err := json.Marshal(targets)
		if err != nil {
			return nil, err
		}
		spec["targets"] = b
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	obj["spec"] = b
	return json.Marshal(obj)
}
