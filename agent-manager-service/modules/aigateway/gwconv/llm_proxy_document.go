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

package gwconv

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// KindLlmProxy is the kind of an LLM proxy document.
const KindLlmProxy = "LlmProxy"

// LLMProxyDocument renders a proxy as its document; project and provider are the handles the model only holds as UUIDs.
// managed is the mark of a proxy a gateway created and still manages, or nil.
func LLMProxyDocument(
	model *gwmodels.LLMProxy, project, provider string, placement []gwmodels.DeploymentSummary,
	managed *gwmodels.ImportedArtifact,
) (apiv1.LlmProxyDocument, error) {
	if model == nil || model.Handle == "" {
		return apiv1.LlmProxyDocument{}, errors.New("LLM proxy has no handle: cannot name the document")
	}

	// Bridged through JSON so the nested policy, security and resilience types are not mapped by hand.
	raw, err := json.Marshal(ConvertModelToSpecLLMProxyConfig(model.Configuration))
	if err != nil {
		return apiv1.LlmProxyDocument{}, fmt.Errorf("marshal proxy %s: %w", model.UUID, err)
	}
	var spec apiv1.LlmProxySpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return apiv1.LlmProxyDocument{}, fmt.Errorf("unmarshal proxy %s into its document spec: %w", model.UUID, err)
	}
	spec.Provider = provider
	if model.Description != "" {
		description := model.Description
		spec.Description = &description
	}
	if model.OpenAPISpec != "" {
		openapi := model.OpenAPISpec
		spec.Openapi = &openapi
	}
	// Reporting the declared placement keeps a read-edit-write round trip from undeploying.
	if placement != nil {
		gateways := make([]string, 0, len(placement))
		for _, p := range placement {
			// Handles, the form a document writes, so a GET, edit and PUT (or a diff against Git) is stable.
			gateways = append(gateways, p.GatewayName)
		}
		spec.Gateways = gateways
	}

	meta := apiv1.GatewayDocumentMetadata{Name: model.Handle, Annotations: modkit.ProjectAnnotations(project)}
	if uid := model.UUID.String(); uid != "" {
		meta.Uid = &uid
	}
	if !model.CreatedAt.IsZero() {
		created := model.CreatedAt
		meta.CreationTimestamp = &created
	}

	return apiv1.LlmProxyDocument{
		ApiVersion: GroupVersion,
		Kind:       KindLlmProxy,
		Metadata:   meta,
		Spec:       spec,
		Status:     withManaged(resourceStatus(placement, model.CreatedBy, model.UpdatedAt), managed, importEditable),
	}, nil
}

// LLMProxyList renders a page of proxies as the list envelope; providers maps a provider UUID to its handle and marks
// holds the proxies a gateway created and still manages.
func LLMProxyList(
	models []*gwmodels.LLMProxy, project string, providers map[uuid.UUID]string,
	placement map[uuid.UUID][]gwmodels.DeploymentSummary, marks map[uuid.UUID]gwmodels.ImportedArtifact,
	limit, offset, total int,
) (apiv1.LLMProxyListResponse, error) {
	docs := make([]apiv1.LlmProxyDocument, 0, len(models))
	for _, m := range models {
		var managed *gwmodels.ImportedArtifact
		if mark, ok := marks[m.UUID]; ok {
			managed = &mark
		}
		doc, err := LLMProxyDocument(m, project, providers[m.ProviderUUID], placement[m.UUID], managed)
		if err != nil {
			return apiv1.LLMProxyListResponse{}, err
		}
		doc.Spec.Openapi = nil
		docs = append(docs, doc)
	}

	count := int32(len(docs))
	lim, off, tot := int32(limit), int32(offset), int32(total)
	return apiv1.LLMProxyListResponse{
		Count:      &count,
		List:       docs,
		Pagination: &apiv1.Pagination{Limit: &lim, Offset: &off, Total: &tot},
	}, nil
}

// LLMProxyFromDocument turns a posted document into the create request; spec.provider stays a handle for the caller to resolve.
func LLMProxyFromDocument(body []byte) (apiv1.LlmProxyDocument, apiv1.CreateLLMProxyRequest, error) {
	doc, rawSpec, err := decodeLLMProxyDocument(body)
	if err != nil {
		return doc, apiv1.CreateLLMProxyRequest{}, err
	}
	return doc, llmProxyRequest(doc, rawSpec), nil
}

// LLMProxyUpdateFromDocument turns a PUT body into the document and the replacing request. The raw body tells an
// absent spec.gateways, which leaves the placement alone, from an empty one, which undeploys everywhere.
func LLMProxyUpdateFromDocument(body []byte) (apiv1.LlmProxyDocument, apiv1.CreateLLMProxyRequest, error) {
	doc, rawSpec, err := decodeLLMProxyDocument(body)
	if err != nil {
		return doc, apiv1.CreateLLMProxyRequest{}, err
	}
	if !declares(rawSpec, "gateways") {
		doc.Spec.Gateways = nil
	} else if doc.Spec.Gateways == nil {
		return doc, apiv1.CreateLLMProxyRequest{}, fmt.Errorf(
			"%w: spec.gateways must be an array; use [] to undeploy everywhere", ErrDocument)
	}
	return doc, llmProxyRequest(doc, rawSpec), nil
}

// llmProxyRequest builds the service's request from a checked document.
func llmProxyRequest(doc apiv1.LlmProxyDocument, rawSpec json.RawMessage) apiv1.CreateLLMProxyRequest {
	var config apiv1.LLMProxyConfig
	// The spec decoded once already, so decoding its config projection cannot fail.
	_ = json.Unmarshal(rawSpec, &config)
	name, version, provider := doc.Metadata.Name, doc.Spec.Version, doc.Spec.Provider
	config.Name, config.Version, config.Provider = &name, &version, &provider

	return apiv1.CreateLLMProxyRequest{
		Description:   doc.Spec.Description,
		ProviderUuid:  "",
		Openapi:       doc.Spec.Openapi,
		Configuration: config,
	}
}

// decodeLLMProxyDocument decodes a body and checks the parts a Go type cannot.
func decodeLLMProxyDocument(body []byte) (apiv1.LlmProxyDocument, json.RawMessage, error) {
	var doc apiv1.LlmProxyDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return doc, nil, fmt.Errorf("%w: %w", ErrDocument, err)
	}
	if doc.ApiVersion != GroupVersion {
		return doc, nil, fmt.Errorf("%w: apiVersion must be %q, got %q", ErrDocument, GroupVersion, doc.ApiVersion)
	}
	if doc.Kind != KindLlmProxy {
		return doc, nil, fmt.Errorf("%w: kind must be %q on this route, got %q", ErrDocument, KindLlmProxy, doc.Kind)
	}
	if strings.TrimSpace(doc.Metadata.Name) == "" {
		return doc, nil, fmt.Errorf("%w: metadata.name is required - it is the proxy's handle", ErrDocument)
	}
	if modkit.ProjectOf(doc.Metadata.Annotations) == "" {
		return doc, nil, fmt.Errorf("%w: metadata.annotations[%q] is required - it names the proxy's project",
			ErrDocument, modkit.AnnotationProjectID)
	}
	if err := modkit.CheckAnnotations(doc.Metadata.Annotations); err != nil {
		return doc, nil, fmt.Errorf("%w: %w", ErrDocument, err)
	}
	if strings.TrimSpace(doc.Spec.Provider) == "" {
		return doc, nil, fmt.Errorf("%w: spec.provider is required", ErrDocument)
	}
	if strings.TrimSpace(doc.Spec.Version) == "" {
		return doc, nil, fmt.Errorf("%w: spec.version is required", ErrDocument)
	}
	rawSpec, err := rawSpecOf(body)
	if err != nil {
		return doc, nil, err
	}
	return doc, rawSpec, nil
}

// LLMProxySpecChanged reports whether a PUT body changes anything the proxy's document renders other than its
// description and placement; a field the body leaves out is unchanged.
func LLMProxySpecChanged(current apiv1.LlmProxyDocument, body []byte) (bool, error) {
	rawSpec, err := rawSpecOf(body)
	if err != nil {
		return false, err
	}
	return gwutil.SpecChanged(current.Spec, rawSpec, "description", "gateways")
}
