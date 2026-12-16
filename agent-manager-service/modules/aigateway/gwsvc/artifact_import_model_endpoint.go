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

// kindModelEndpoint is the gateway's kind for a model endpoint, which is also the module's artifact kind.
const kindModelEndpoint = gwmodels.KindModelEndpoint

// pushedModelEndpoint is what the module reads of a pushed ModelEndpoint. The gateway's resilience, vhost and fault
// policies stay in the recorded placement only.
type pushedModelEndpoint struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		DisplayName     string `json:"displayName"`
		Version         string `json:"version"`
		Context         string `json:"context"`
		InboundTemplate string `json:"inboundTemplate"`
		// Policies is nil when the gateway's list is absent, which the gateway serves with api-key-auth.
		Policies     *[]gwmodels.GatewayPolicy `json:"policies"`
		Transformers []struct {
			Provider *string        `json:"provider"`
			Template *string        `json:"template"`
			Type     string         `json:"type"`
			Version  *string        `json:"version"`
			Params   map[string]any `json:"params"`
		} `json:"transformers"`
	} `json:"spec"`
}

// modelEndpointFromPush maps a pushed ModelEndpoint to the core's endpoint and the gateway config the module keeps
// of it. A transformer names its provider by handle, which resolve turns into the core provider's id. The built-in
// `openai` defaults to its usual context, as the gateway provisions it there unless configured otherwise.
func modelEndpointFromPush(
	cfg json.RawMessage, resolve func(handle string) (string, error),
) (managedv1.ModelEndpointSpec, gwmodels.ModelEndpointGateway, error) {
	var doc pushedModelEndpoint
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return managedv1.ModelEndpointSpec{}, gwmodels.ModelEndpointGateway{},
			newItemError("configuration is not a valid %s", kindModelEndpoint)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" {
		return managedv1.ModelEndpointSpec{}, gwmodels.ModelEndpointGateway{},
			newItemError("%s needs a displayName and a version", kindModelEndpoint)
	}
	builtIn := doc.Metadata.Name == gwmodels.DefaultModelEndpointHandle
	if spec.Context == "" && builtIn {
		spec.Context = gwmodels.DefaultModelEndpointContext
	}
	if spec.Context == "" {
		return managedv1.ModelEndpointSpec{}, gwmodels.ModelEndpointGateway{},
			newItemError("%s needs a context", kindModelEndpoint)
	}
	if spec.InboundTemplate == "" {
		spec.InboundTemplate = gwmodels.ModelInboundOpenAI
	}
	endpoint := managedv1.ModelEndpointSpec{
		Handle: doc.Metadata.Name, DisplayName: spec.DisplayName, Version: spec.Version,
		Context: strings.TrimRight(spec.Context, "/"), InboundFormat: spec.InboundTemplate,
	}
	gw := gwmodels.ModelEndpointGateway{
		CreatedBy: importedProviderCreator, Security: gwmodels.ModelEndpointSecurity{Enabled: spec.Policies == nil},
	}
	if spec.Policies != nil {
		for _, p := range *spec.Policies {
			if p.Name == apiKeyAuthPolicyName {
				gw.Security.Enabled = true // AMP issues the endpoint's keys, as for its own endpoints
				continue
			}
			gw.Policies = append(gw.Policies, p)
		}
	}
	for n, t := range spec.Transformers {
		entry := gwmodels.ModelEndpointTransformer{Type: t.Type, Version: t.Version, Params: t.Params, Template: t.Template}
		if t.Provider != nil {
			id, err := resolve(*t.Provider)
			if err != nil {
				return managedv1.ModelEndpointSpec{}, gwmodels.ModelEndpointGateway{},
					fmt.Errorf("transformers[%d]: %w", n, err)
			}
			entry.ProviderID, entry.Template = &id, nil
		}
		gw.Transformers = append(gw.Transformers, entry)
	}
	return endpoint, gw, nil
}

// modelEndpointImporter keeps a gateway's model endpoints, the built-in `openai` each gateway provisions included,
// as core endpoints the module manages, with each gateway's own copy recorded as a placement. Every gateway pushes
// `openai`, so it is one row placed on each: the newest revision wins the row, and each placement keeps its gateway's
// context. AMP issues the endpoint's API keys, which reach the gateways that hold it.
type modelEndpointImporter struct {
	coreImport
}

func newModelEndpointImporter(s *ArtifactImportService) *modelEndpointImporter {
	return &modelEndpointImporter{coreImport{
		svc: s, coreKind: gwmodels.CoreKindModelEndpoint, managedKind: string(managedv1.ModelEndpoint),
		artifactKind: gwmodels.KindModelEndpoint, noun: "model endpoint",
	}}
}

func (i *modelEndpointImporter) kind() string { return kindModelEndpoint }

// apply writes the core endpoint, the module's rows and this gateway's placement in one managed unit.
func (i *modelEndpointImporter) apply(ctx context.Context, in importInput) importOutcome {
	endpoint, gwConfig, err := modelEndpointFromPush(in.Config, i.providerID(ctx, in.OUID))
	if err != nil {
		return importOutcome{Err: asItemError(err)}
	}
	item := managedv1.Item[managedv1.ModelEndpointSpec]{Spec: endpoint, Revision: in.Revision, SourceLabel: in.SourceLabel}
	return i.run(ctx, in, in.Config,
		func(u modkit.ManagedTx) (modkit.ApplyResult, error) {
			return managedv1.Apply(u, managedv1.ModelEndpoint, item)
		},
		func(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
			return gwrepo.SaveModelEndpointGatewayTx(ctx, tx, id, in.OUID, in.Handle, endpoint.Version, gwConfig)
		})
}
