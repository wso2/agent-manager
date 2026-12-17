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
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// kindModel is the gateway's kind for a Model, which is also the module's artifact kind.
const kindModel = gwmodels.KindModel

// pushedModel is what the module reads of a pushed Model. A target's auth is a credential: it is never read, and
// the recorded placement leaves it out.
type pushedModel struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		DisplayName string          `json:"displayName"`
		Version     string          `json:"version"`
		ModelName   string          `json:"modelName"`
		Endpoints   []string        `json:"endpoints"`
		Routing     json.RawMessage `json:"routing"`
		Targets     []struct {
			Name     string `json:"name"`
			Provider string `json:"provider"`
			Alias    string `json:"alias"`
		} `json:"targets"`
		Policies      []gwmodels.GatewayPolicy `json:"policies"`
		FaultPolicies []gwmodels.GatewayPolicy `json:"faultPolicies"`
	} `json:"spec"`
}

// modelFromPush maps a pushed Model to the core's Model and the gateway config the module keeps of it. Targets name
// providers by handle, which the core resolves; check makes an unknown one the item's error first.
func modelFromPush(
	cfg json.RawMessage, check func(handle string) (string, error),
) (managedv1.ModelSpec, gwmodels.ModelGateway, error) {
	var doc pushedModel
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return managedv1.ModelSpec{}, gwmodels.ModelGateway{}, newItemError("configuration is not a valid %s", kindModel)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" || spec.ModelName == "" {
		return managedv1.ModelSpec{}, gwmodels.ModelGateway{},
			newItemError("%s needs a displayName, a version and a modelName", kindModel)
	}
	if len(spec.Targets) == 0 {
		return managedv1.ModelSpec{}, gwmodels.ModelGateway{}, newItemError("%s needs at least one target", kindModel)
	}
	m := managedv1.ModelSpec{
		Handle: doc.Metadata.Name, DisplayName: spec.DisplayName, Version: spec.Version, ModelName: spec.ModelName,
		Endpoints: spec.Endpoints,
	}
	for n, t := range spec.Targets {
		if _, err := check(t.Provider); err != nil {
			return managedv1.ModelSpec{}, gwmodels.ModelGateway{}, fmt.Errorf("targets[%d]: %w", n, err)
		}
		m.Targets = append(m.Targets, managedv1.ModelTarget{Provider: t.Provider, Name: t.Name, Alias: t.Alias})
	}
	m.Routing = spec.Routing // the core decodes and checks it
	gw := gwmodels.ModelGateway{
		CreatedBy: importedProviderCreator, Policies: spec.Policies, FaultPolicies: spec.FaultPolicies,
	}
	return m, gw, nil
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
	// Only spec.targets is cleaned of credentials, so another spelling the decoder would also read is refused.
	for k := range spec {
		if k != "targets" && strings.EqualFold(k, "targets") {
			return nil, newItemError("configuration has spec.%s where spec.targets is expected", k)
		}
	}
	t, ok := spec["targets"]
	if !ok {
		return cfg, nil
	}
	var targets []map[string]json.RawMessage
	if err := json.Unmarshal(t, &targets); err != nil {
		return nil, newItemError("configuration's spec.targets is not a list")
	}
	for _, target := range targets {
		for k := range target {
			if strings.EqualFold(k, "auth") {
				delete(target, k)
			}
		}
	}
	b, err := json.Marshal(targets)
	if err != nil {
		return nil, err
	}
	spec["targets"] = b
	if b, err = json.Marshal(spec); err != nil {
		return nil, err
	}
	obj["spec"] = b
	return json.Marshal(obj)
}

// modelImporter keeps a gateway's Models as core Models the module manages, placed on each gateway that pushed
// them. Only the description stays editable in AMP; the gateway serves the Model, so AMP never sends it anywhere.
type modelImporter struct {
	coreImport
}

func newModelImporter(s *ArtifactImportService) *modelImporter {
	return &modelImporter{coreImport{
		svc: s, coreKind: gwmodels.CoreKindModel, managedKind: string(managedv1.Model),
		artifactKind: gwmodels.KindModel, noun: "Model",
	}}
}

func (i *modelImporter) kind() string { return kindModel }

// apply writes the core Model, the module's rows and this gateway's placement in one managed unit. The endpoints
// it names must already be in AMP; the core refuses an unknown one, which is the item's error.
func (i *modelImporter) apply(ctx context.Context, in importInput) importOutcome {
	model, gwConfig, err := modelFromPush(in.Config, i.providerID(ctx, in.OUID))
	if err != nil {
		return importOutcome{Err: asItemError(err)}
	}
	content, err := withoutTargetAuth(in.Config)
	if err != nil {
		return importOutcome{Err: asItemError(err)}
	}
	item := managedv1.Item[managedv1.ModelSpec]{Spec: model, Revision: in.Revision, SourceLabel: in.SourceLabel}
	return i.run(ctx, in, content,
		func(u modkit.ManagedTx) (modkit.ApplyResult, error) { return managedv1.Apply(u, managedv1.Model, item) },
		func(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
			return gwrepo.SaveModelGatewayTx(ctx, tx, id, in.OUID, in.Handle, model.Version, gwConfig)
		})
}
