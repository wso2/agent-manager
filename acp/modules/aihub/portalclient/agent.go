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

package portalclient

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"

	"gopkg.in/yaml.v3"
)

// Agent is the listing kind of an A2A agent: the portal's /agents collection,
// which takes a kind: Agent document and the agent's definition files.
// Exists, Delete and PutContent work on it as on MCP servers.
var Agent = ListingKind{Kind: "Agent", Collection: "agents"}

// agentAPIVersion is the kind: Agent document's apiVersion; the portal refuses any other.
const agentAPIVersion = "api-portal.api-platform.wso2.com/v1alpha1"

// AgentListing is what is pushed to the portal for an A2A agent.
type AgentListing struct {
	Listing
	// ReferenceID is this control plane's reference for the agent: the listing's
	// handle, as Platform API sends the artifact handle. Portal events carry it back
	// as api.ref_id.
	ReferenceID string
	// CardURL is where A2A clients read the agent's card: at the gateway, or the
	// agent's own when the gateway does not serve it. The portal shows it and
	// never fetches it.
	CardURL string
	// Card is the agent's A2A Agent Card, JSON, as read at CardURL. Nil sends
	// none: on an update the portal keeps the card it has.
	Card []byte
}

// agentEnvelope is the kind: Agent document. The portal rejects unknown
// fields and treats empty values as absent, so optional ones are omitted.
type agentEnvelope struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   metadataName `yaml:"metadata"`
	Spec       agentSpec    `yaml:"spec"`
}

type agentSpec struct {
	Types           []string `yaml:"types"`
	DisplayName     string   `yaml:"displayName,omitempty"`
	Version         string   `yaml:"version,omitempty"`
	Description     string   `yaml:"description,omitempty"`
	ReferenceID     string   `yaml:"referenceId,omitempty"`
	Status          string   `yaml:"status"`
	AgentVisibility string   `yaml:"agentVisibility"`
	// omitempty: as for MCP servers, the portal puts a listing in its default
	// view only when the key is absent.
	Labels              []string              `yaml:"labels,omitempty"`
	Tags                []string              `yaml:"tags,omitempty"`
	BusinessInformation *metadataBusinessInfo `yaml:"businessInformation,omitempty"`
	Interfaces          []agentInterface      `yaml:"interfaces"`
}

type agentInterface struct {
	Type      string                  `yaml:"type"`
	CardURL   string                  `yaml:"cardUrl,omitempty"`
	Endpoints agentInterfaceEndpoints `yaml:"endpoints"`
}

type agentInterfaceEndpoints struct {
	ProductionURL string `yaml:"productionUrl,omitempty"`
	SandboxURL    string `yaml:"sandboxUrl,omitempty"`
}

// CreateAgent adds an agent listing; UpdateAgent replaces the one with the
// same handle.
func (c *client) CreateAgent(ctx context.Context, t Target, l AgentListing) error {
	return c.pushAgent(ctx, t, http.MethodPost, collectionURL(t, Agent), l, false)
}

func (c *client) UpdateAgent(ctx context.Context, t Target, l AgentListing) error {
	return c.pushAgent(ctx, t, http.MethodPut, listingURL(t, Agent, l.Handle), l, true)
}

func (c *client) pushAgent(ctx context.Context, t Target, method, target string, l AgentListing, retry bool) error {
	body, contentType, err := buildAgentMultipart(l)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, t, method, target, body, contentType, retry)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return statusError(resp)
}

// agentDocument is the kind: Agent document for a listing, YAML.
func agentDocument(l AgentListing) ([]byte, error) {
	spec := agentSpec{
		Types:           []string{"API"},
		DisplayName:     l.DisplayName,
		Version:         l.Version,
		Description:     l.Description,
		ReferenceID:     l.ReferenceID,
		Status:          orDefault(l.Status, "PUBLISHED"),
		AgentVisibility: orDefault(l.AgentVisibility, "VISIBLE"),
		Labels:          l.Labels,
		Tags:            l.Tags,
		Interfaces: []agentInterface{{
			Type:      "A2A",
			CardURL:   l.CardURL,
			Endpoints: agentInterfaceEndpoints{ProductionURL: l.ProductionURL, SandboxURL: l.SandboxURL},
		}},
	}
	if l.Owners != (Owners{}) {
		spec.BusinessInformation = &metadataBusinessInfo{
			BusinessOwner:       l.Owners.BusinessOwner,
			BusinessOwnerEmail:  l.Owners.BusinessOwnerEmail,
			TechnicalOwner:      l.Owners.TechnicalOwner,
			TechnicalOwnerEmail: l.Owners.TechnicalOwnerEmail,
		}
	}
	doc, err := yaml.Marshal(agentEnvelope{
		APIVersion: agentAPIVersion,
		Kind:       Agent.Kind,
		Metadata:   metadataName{Name: l.Handle},
		Spec:       spec,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to encode the agent document: %w", err)
	}
	return doc, nil
}

// buildAgentMultipart builds the /agents upload: the document as an
// agent.yaml file in "metadata", and the Agent Card in "a2aDefinition".
func buildAgentMultipart(l AgentListing) ([]byte, string, error) {
	doc, err := agentDocument(l)
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := writeFilePart(mw, "metadata", "agent.yaml", "application/yaml", doc); err != nil {
		return nil, "", err
	}
	if l.Card != nil {
		if err := writeFilePart(mw, "a2aDefinition", "agent-card.json", "application/json", l.Card); err != nil {
			return nil, "", err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", fmt.Errorf("failed to build the agent request: %w", err)
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}

func writeFilePart(mw *multipart.Writer, field, fileName, contentType string, content []byte) error {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, fileName))
	h.Set("Content-Type", contentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		return fmt.Errorf("failed to build the agent request: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return fmt.Errorf("failed to build the agent request: %w", err)
	}
	return nil
}
