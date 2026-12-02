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

package aihub

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/aihubspec"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// The document envelope the control plane's resources share, as the AI Gateway's
// documents do (gwconv.GroupVersion).
const (
	GroupVersion  = "ai-control-plane.choreolabs.com/v1"
	KindAPIPortal = "ApiPortal"
)

// Paging of the portal list, the same bounds as the AI Gateway's lists.
const (
	defaultListLimit = 20
	maxListLimit     = 100
)

// toAPIPortalDocument renders a registration as its document. The shared key is
// never part of it.
func toAPIPortalDocument(p *Portal) aihubspec.ApiPortalDocument {
	meta := aihubspec.DocumentMetadata{
		Name: p.Handle, Uid: nil, CreationTimestamp: nil, UpdateTimestamp: nil, CreatedBy: nil, Origin: nil,
	}
	if p.ID != uuid.Nil {
		uid := p.ID.String()
		meta.Uid = &uid
	}
	if p.CreatedBy != nil && *p.CreatedBy != "" {
		meta.CreatedBy = p.CreatedBy
	}
	if !p.CreatedAt.IsZero() {
		created := p.CreatedAt
		meta.CreationTimestamp = &created
	}
	if !p.UpdatedAt.IsZero() {
		updated := p.UpdatedAt
		meta.UpdateTimestamp = &updated
	}
	displayName, url, orgHandle := p.DisplayName, p.URL, p.OrgHandle
	description := valueOrEmpty(p.Description)
	return aihubspec.ApiPortalDocument{
		ApiVersion: GroupVersion,
		Kind:       KindAPIPortal,
		Metadata:   meta,
		Spec: aihubspec.ApiPortalSpec{
			DisplayName: &displayName,
			Description: &description,
			Url:         &url,
			PublicUrl:   p.PublicURL,
			OrgHandle:   &orgHandle,
			// The shared key is write-only: it is never returned.
			SharedKey: nil,
		},
		Status: &aihubspec.ApiPortalStatus{State: p.Status},
	}
}

// toAPIPortalList renders one page of the organization's portals. list holds them all
// (an organization has at most maxPortalsPerOrg); limit and offset are already bounded.
func toAPIPortalList(list []Portal, limit, offset int) aihubspec.ApiPortalListResponse {
	total := len(list)
	start := min(offset, total)
	end := min(start+limit, total)
	docs := make([]aihubspec.ApiPortalDocument, 0, end-start)
	for i := start; i < end; i++ {
		docs = append(docs, toAPIPortalDocument(&list[i]))
	}
	//nolint:gosec // bounded by maxPortalsPerOrg and maxListLimit
	count, l, o, t := int32(len(docs)), int32(limit), int32(offset), int32(total)
	return aihubspec.ApiPortalListResponse{
		Count:      count,
		List:       docs,
		Pagination: &aihubspec.Pagination{Limit: &l, Offset: &o, Total: &t},
	}
}

// portalInputFromDocument turns a posted document into the registration to create.
// Fields the service checks (lengths, URLs, the key) are left to it.
func portalInputFromDocument(doc aihubspec.ApiPortalDocument) (PortalInput, error) {
	if err := checkAPIPortalDocument(doc); err != nil {
		return PortalInput{}, err
	}
	if doc.Spec.DisplayName == nil {
		return PortalInput{}, fmt.Errorf("%w: spec.displayName is required", httpx.ErrInvalidInput)
	}
	if doc.Spec.Url == nil {
		return PortalInput{}, fmt.Errorf("%w: spec.url is required", httpx.ErrInvalidInput)
	}
	return PortalInput{
		Name:        *doc.Spec.DisplayName,
		Handle:      doc.Metadata.Name,
		URL:         *doc.Spec.Url,
		Description: valueOrEmpty(doc.Spec.Description),
		PublicURL:   valueOrEmpty(doc.Spec.PublicUrl),
		OrgHandle:   valueOrEmpty(doc.Spec.OrgHandle),
		SharedKey:   valueOrEmpty(doc.Spec.SharedKey),
	}, nil
}

// portalUpdateFromDocument turns a PUT body into the update. metadata.name must be the
// portal in the path; spec fields left out keep their stored values.
func portalUpdateFromDocument(doc aihubspec.ApiPortalDocument, handle string) (PortalUpdate, error) {
	if err := checkAPIPortalDocument(doc); err != nil {
		return PortalUpdate{}, err
	}
	if doc.Metadata.Name != handle {
		return PortalUpdate{}, fmt.Errorf("%w: metadata.name %q does not match the API portal %q in the path",
			httpx.ErrInvalidInput, doc.Metadata.Name, handle)
	}
	return PortalUpdate{
		Name:        doc.Spec.DisplayName,
		Description: doc.Spec.Description,
		URL:         doc.Spec.Url,
		PublicURL:   doc.Spec.PublicUrl,
		OrgHandle:   doc.Spec.OrgHandle,
		SharedKey:   doc.Spec.SharedKey,
	}, nil
}

// checkAPIPortalDocument verifies the parts a Go type cannot.
func checkAPIPortalDocument(doc aihubspec.ApiPortalDocument) error {
	if doc.ApiVersion != GroupVersion {
		return fmt.Errorf("%w: apiVersion must be %q, got %q", httpx.ErrInvalidInput, GroupVersion, doc.ApiVersion)
	}
	if doc.Kind != KindAPIPortal {
		return fmt.Errorf("%w: kind must be %q on this route, got %q", httpx.ErrInvalidInput, KindAPIPortal, doc.Kind)
	}
	if strings.TrimSpace(doc.Metadata.Name) == "" {
		return fmt.Errorf("%w: metadata.name is required - it is the portal's handle", httpx.ErrInvalidInput)
	}
	return nil
}

// valueOrEmpty is *s, or "" when s is nil.
func valueOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
