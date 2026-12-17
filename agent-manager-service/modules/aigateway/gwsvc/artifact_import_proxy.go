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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	// importedLLMProxyCreator is the creator recorded on an imported LLM proxy.
	importedLLMProxyCreator = "gateway-import"
	msgNoProvider           = "LLM provider %q does not exist in Agent Control Plane"
	// msgLLMProxyNameTaken is the failure for a name and version another LLM proxy of the organization holds.
	msgLLMProxyNameTaken = "an LLM proxy named %q version %q already exists in Agent Control Plane"
)

// importedLLMProxy is what an import keeps of a pushed LLM proxy.
type importedLLMProxy struct {
	DisplayName    string
	Version        string
	Context        *string
	Vhost          *string
	ProviderHandle string
	// Auth is the primary provider's credential, and AuthPath the path of its auth object in the pushed document.
	Auth       *gwmodels.UpstreamAuth
	AuthPath   []string
	Resilience *gwmodels.Resilience
	Policies   []gwmodels.LLMPolicy
	Security   *gwmodels.SecurityConfig
}

// decodeImportedLLMProxy reads a pushed LlmProxy and its metadata. The primary provider is spec.provider or, in the
// canonical shape, the spec.providers entry that is primary.
func decodeImportedLLMProxy(cfg json.RawMessage) (importedLLMProxy, importMetadata, error) {
	type providerEntry struct {
		ID        string          `json:"id"`
		IsPrimary bool            `json:"isPrimary"`
		Auth      json.RawMessage `json:"auth"`
	}
	var doc struct {
		Metadata importMetadata `json:"metadata"`
		Spec     struct {
			DisplayName string                   `json:"displayName"`
			Version     string                   `json:"version"`
			Context     string                   `json:"context"`
			VHost       string                   `json:"vhost"`
			Provider    *providerEntry           `json:"provider"`
			Providers   []providerEntry          `json:"providers"`
			Resilience  *gwmodels.Resilience     `json:"resilience"`
			Policies    []gwmodels.LLMPolicy     `json:"policies"`
			Security    *gwmodels.SecurityConfig `json:"security"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return importedLLMProxy{}, importMetadata{}, newItemError("configuration is not a valid %s", kindLLMProxy)
	}
	spec := doc.Spec
	var primary *providerEntry
	path := []string{"spec", "provider", "auth"}
	primaries := 0
	for i := range spec.Providers {
		if spec.Providers[i].IsPrimary {
			primaries++
			if primary == nil {
				primary, path = &spec.Providers[i], []string{"spec", "providers", strconv.Itoa(i), "auth"}
			}
		}
	}
	// The two shapes are exclusive, and the canonical one names exactly one primary.
	if primaries > 1 || (len(spec.Providers) > 0 && (primaries == 0 || spec.Provider != nil)) {
		return importedLLMProxy{}, importMetadata{}, newItemError("%s needs exactly one primary provider", kindLLMProxy)
	}
	if spec.Provider != nil && spec.Provider.ID != "" {
		primary, path = spec.Provider, []string{"spec", "provider", "auth"}
	}
	if spec.DisplayName == "" || spec.Version == "" || primary == nil || primary.ID == "" {
		return importedLLMProxy{}, importMetadata{}, newItemError("%s needs a displayName, a version and a provider", kindLLMProxy)
	}
	out := importedLLMProxy{
		DisplayName: spec.DisplayName, Version: spec.Version, ProviderHandle: primary.ID, AuthPath: path,
		Resilience: spec.Resilience,
	}
	if len(primary.Auth) > 0 && !bytes.Equal(bytes.TrimSpace(primary.Auth), []byte("null")) {
		if err := json.Unmarshal(primary.Auth, &out.Auth); err != nil {
			return importedLLMProxy{}, importMetadata{}, newItemError("the provider's auth is not a valid %s auth", kindLLMProxy)
		}
	}
	dropEmptyAuthValue(out.Auth)
	if spec.Context != "" {
		out.Context = &spec.Context
	}
	if spec.VHost != "" {
		out.Vhost = &spec.VHost
	}
	out.Security, out.Policies = importedLLMSecurity(spec.Security, spec.Policies)
	return out, doc.Metadata, nil
}

// withoutOtherProviderAuthValues is cfg with the credential of every auth under spec.additionalProviders and
// spec.providers removed, so the content a placement records holds none. The primary's auth is replaced afterwards.
// Keys match in any case, as the typed decode does.
func withoutOtherProviderAuthValues(cfg json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	for k, v := range doc {
		spec, ok := v.(map[string]any)
		if !ok || !strings.EqualFold(k, "spec") {
			continue
		}
		for sk, sv := range spec {
			list, ok := sv.([]any)
			if !ok || (!strings.EqualFold(sk, "additionalProviders") && !strings.EqualFold(sk, "providers")) {
				continue
			}
			for _, entry := range list {
				scrubEntryAuth(entry)
			}
		}
	}
	return json.Marshal(doc)
}

// scrubEntryAuth drops the credential fields of the auth a provider entry holds.
func scrubEntryAuth(entry any) {
	fields, _ := entry.(map[string]any)
	for k, v := range fields {
		auth, ok := v.(map[string]any)
		if !ok || !strings.EqualFold(k, "auth") {
			continue
		}
		for ak := range auth {
			if strings.EqualFold(ak, "value") || strings.EqualFold(ak, "policyParams") {
				delete(auth, ak)
			}
		}
	}
}

// withSealedAuth is the configuration cfg with the value at path set to auth, or removed when auth is nil. A path
// segment names a key, or an index where the value is an array. Every other field stays as pushed.
func withSealedAuth(cfg json.RawMessage, auth *gwmodels.UpstreamAuth, path ...string) (json.RawMessage, error) {
	if bytes.HasPrefix(bytes.TrimSpace(cfg), []byte("[")) {
		return withSealedAuthInArray(cfg, auth, path)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		obj = map[string]json.RawMessage{}
	}
	key := path[0]
	// The typed decode matches keys in any case, so a variant here would keep the pushed credential beside the reference.
	for k := range obj {
		if k != key && strings.EqualFold(k, key) {
			return nil, newItemError("configuration has %q where %q is expected", k, key)
		}
	}
	switch {
	case len(path) > 1:
		child, ok := obj[key]
		if !ok && auth == nil {
			return json.Marshal(obj)
		}
		if !ok {
			child = json.RawMessage(`{}`)
		}
		next, err := withSealedAuth(child, auth, path[1:]...)
		if err != nil {
			return nil, err
		}
		obj[key] = next
	case auth == nil:
		delete(obj, key)
	default:
		raw, err := json.Marshal(auth)
		if err != nil {
			return nil, err
		}
		obj[key] = raw
	}
	return json.Marshal(obj)
}

func withSealedAuthInArray(cfg json.RawMessage, auth *gwmodels.UpstreamAuth, path []string) (json.RawMessage, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(cfg, &list); err != nil {
		return nil, err
	}
	i, err := strconv.Atoi(path[0])
	if err != nil || i < 0 || i >= len(list) || len(path) < 2 {
		return nil, newItemError("configuration has no entry %q where one is expected", path[0])
	}
	next, err := withSealedAuth(list[i], auth, path[1:]...)
	if err != nil {
		return nil, err
	}
	list[i] = next
	return json.Marshal(list)
}

// llmProxyImporter keeps a gateway's LLM proxies as module proxies of a project; the core knows nothing of them.
// The gateway's own copy is a placement on the proxy, so the Agent Control Plane never renders it.
type llmProxyImporter struct {
	svc *ArtifactImportService
}

func (i *llmProxyImporter) kind() string { return kindLLMProxy }

// imported finds the proxy of the item's handle, when an import marked it. It reads outside any transaction.
func (i *llmProxyImporter) imported(ctx context.Context, in importInput) (*gwmodels.LLMProxy, error) {
	s := i.svc
	proxy, err := s.llmProxies.GetByIDCtx(ctx, in.Handle, in.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		//nolint:nilnil // no proxy of the handle is a valid answer
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read LLM proxy %q: %w", in.Handle, err)
	}
	mark, err := s.imports.Mark(ctx, nil, in.OUID, proxy.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the mark of LLM proxy %q: %w", in.Handle, err)
	}
	if mark == nil {
		//nolint:nilnil // an unmarked proxy is not an import
		return nil, nil
	}
	return proxy, nil
}

// unchanged is true when this gateway's placement of the proxy already holds this revision and status. A module-only
// row has no core snapshot, so the id it reports is the proxy's own.
func (i *llmProxyImporter) unchanged(ctx context.Context, in importInput) (string, bool) {
	proxy, err := i.imported(ctx, in)
	if err != nil || proxy == nil {
		return "", false
	}
	placed, ok := in.Snapshot.Placed[proxy.UUID]
	if !ok || placed.Revision != in.Revision || placed.Status != in.Status {
		return "", false
	}
	_, meta, err := decodeImportedLLMProxy(in.Config)
	if err != nil {
		return "", false
	}
	ref := importProjectRef(meta)
	if ref == "" {
		return "", false
	}
	project, err := findImportProject(ctx, i.svc.core, in.OUID, ref)
	if err != nil || !strings.EqualFold(project.ID, proxy.ProjectUUID.String()) {
		return "", false
	}
	return proxy.UUID.String(), true
}

// apply writes the proxy and this gateway's placement in one ordinary transaction.
func (i *llmProxyImporter) apply(ctx context.Context, in importInput) importOutcome {
	s := i.svc
	cfg, meta, err := decodeImportedLLMProxy(in.Config)
	if err != nil {
		return importOutcome{Err: err}
	}
	ref := importProjectRef(meta)
	if ref == "" {
		return importOutcome{Err: newItemError("%s needs a project", kindLLMProxy)}
	}
	project, err := findImportProject(ctx, s.core, in.OUID, ref)
	if err != nil {
		return importOutcome{Err: err}
	}
	projectID, err := uuid.Parse(project.ID)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("project id is not a UUID: %w", err)}
	}
	provider, err := s.providers.GetByHandle(ctx, cfg.ProviderHandle, in.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return importOutcome{Err: newItemError(msgNoProvider, cfg.ProviderHandle)}
	}
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to get provider %q: %w", cfg.ProviderHandle, err)}
	}
	scrubbed, err := withoutOtherProviderAuthValues(in.Config)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to encode the content of LLM proxy %q: %w", in.Handle, err)}
	}

	// An external vault stages the credential and reruns the transaction, which must then write the same path.
	newID := uuid.Must(uuid.NewV7())
	var id string
	err = modkit.WithSecretTransaction(ctx, s.db, s.secrets, func(ctx context.Context, tx *gorm.DB) error {
		proxy, refresh, err := i.write(ctx, tx, in, cfg, projectID, provider.UUID, newID)
		if err != nil {
			return err
		}
		if err := i.mark(ctx, tx, in, proxy.UUID, refresh); err != nil {
			return err
		}
		// The stored credential is sealed, so the placement holds its reference, never the pushed value.
		content, err := withSealedAuth(scrubbed, proxy.Configuration.UpstreamAuth, cfg.AuthPath...)
		if err != nil {
			return fmt.Errorf("failed to encode the content of LLM proxy %q: %w", in.Handle, err)
		}
		id = proxy.UUID.String()
		return i.place(ctx, tx, in, proxy.UUID, content)
	})
	if errors.Is(err, gwrepo.ErrImportRemoved) {
		// The gateway removed the proxy while this older push ran, so the transaction rolled back.
		return importOutcome{ID: id}
	}
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id}
}

// write creates the proxy with the id newID, or rewrites an import's runtime when the push is not older than what this
// gateway runs or its removal there.
// refresh reports whether the proxy's settings were written.
func (i *llmProxyImporter) write(
	ctx context.Context, tx *gorm.DB, in importInput, cfg importedLLMProxy, projectID, providerID, newID uuid.UUID,
) (proxy *gwmodels.LLMProxy, refresh bool, err error) {
	s := i.svc
	// Every gateway's import, and a delete, lock the row first, so they take turns on whichever row holds the handle.
	locked, err := lockLLMProxyHandle(ctx, tx, in.OUID, in.Handle)
	if err != nil {
		return nil, false, err
	}
	stored, err := s.llmProxies.GetByIDInTx(ctx, tx, in.Handle, in.OUID)
	if err == nil && locked == 0 {
		// Created after the lock found no row: lock it too, and read it again under its lock.
		if err := lockLLMProxy(ctx, tx, stored.UUID); err != nil {
			return nil, false, fmt.Errorf("failed to lock LLM proxy %q: %w", in.Handle, err)
		}
		created := stored.UUID
		if stored, err = s.llmProxies.GetByIDInTx(ctx, tx, in.Handle, in.OUID); err == nil && stored.UUID != created {
			return nil, false, fmt.Errorf("LLM proxy %q changed while it was imported", in.Handle)
		}
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, fmt.Errorf("failed to read LLM proxy %q: %w", in.Handle, err)
	}
	pushed := pushedLLMProxy(cfg, projectID, providerID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := i.checkNameFree(ctx, tx, in, cfg, nil); err != nil {
			return nil, false, err
		}
		pushed.UUID, pushed.CreatedBy = newID, importedLLMProxyCreator
		if err := s.llmProxies.CreateInTx(ctx, tx, pushed, in.Handle, cfg.DisplayName, cfg.Version, in.OUID); err != nil {
			return nil, false, fmt.Errorf("failed to create LLM proxy %q: %w", in.Handle, err)
		}
		return pushed, true, nil
	}
	mark, err := s.imports.Mark(ctx, tx, in.OUID, stored.UUID)
	if err != nil {
		return nil, false, fmt.Errorf("failed to read the mark of LLM proxy %q: %w", in.Handle, err)
	}
	if mark == nil {
		return nil, false, newItemError(msgUserTwin, in.Handle)
	}
	if stored.ProjectUUID != projectID {
		return nil, false, newItemError(msgOtherProject, "LLM proxy", in.Handle)
	}
	// Gateways share the proxy, so the newest revision any of them pushed wins.
	newest, err := s.deployments.NewestImportRevision(ctx, tx, in.OUID, stored.UUID)
	if err != nil {
		return nil, false, fmt.Errorf("failed to read the revisions of LLM proxy %q: %w", in.Handle, err)
	}
	if newest >= in.Revision {
		return stored, false, nil
	}
	removed, err := s.deployments.ImportRemovedAfter(ctx, tx, i.placement(in, stored.UUID), in.Revision)
	if err != nil {
		return nil, false, fmt.Errorf("failed to read the placement of LLM proxy %q: %w", in.Handle, err)
	}
	if removed {
		return stored, false, nil
	}
	if err := i.checkNameFree(ctx, tx, in, cfg, &stored.UUID); err != nil {
		return nil, false, err
	}
	// The description and the OpenAPI document are the Agent Control Plane's, so they stay.
	pushed.UUID, pushed.CreatedBy, pushed.Status = stored.UUID, stored.CreatedBy, stored.Status
	pushed.Description, pushed.OpenAPISpec = stored.Description, stored.OpenAPISpec
	if err := s.llmProxies.UpdateInTx(ctx, tx, pushed, in.OUID); err != nil {
		return nil, false, fmt.Errorf("failed to update LLM proxy %q: %w", in.Handle, err)
	}
	return pushed, true, nil
}

// pushedLLMProxy is the proxy a pushed spec describes. Its auth is a copy, since sealing rewrites it and a retried
// transaction must seal the pushed value again.
func pushedLLMProxy(cfg importedLLMProxy, projectID, providerID uuid.UUID) *gwmodels.LLMProxy {
	var auth *gwmodels.UpstreamAuth
	if cfg.Auth != nil {
		copied := *cfg.Auth
		auth = &copied
	}
	return &gwmodels.LLMProxy{
		ProjectUUID: projectID, ProviderUUID: providerID,
		Configuration: gwmodels.LLMProxyConfig{
			Name: cfg.DisplayName, Version: cfg.Version, Context: cfg.Context, Vhost: cfg.Vhost,
			Provider: providerID.String(), UpstreamAuth: auth, Resilience: cfg.Resilience,
			Security: cfg.Security, Policies: cfg.Policies,
		},
	}
}

// lockLLMProxyHandle locks, for the rest of tx, the row of the LLM proxy that holds handle, if one does, and returns
// how many rows it locked.
func lockLLMProxyHandle(ctx context.Context, tx *gorm.DB, ouID, handle string) (int64, error) {
	n, err := dbx.LockRows(tx.WithContext(ctx), gwmodels.LLMProxy{}.TableName(), "status", "id IN (?)",
		tx.Session(&gorm.Session{NewDB: true}).Model(&gwmodels.Artifact{}).Select("id").
			Where("handle = ? AND org_id = ? AND kind = ?", handle, ouID, gwmodels.KindLLMProxy))
	if err != nil {
		return 0, fmt.Errorf("failed to lock LLM proxy %q: %w", handle, err)
	}
	return n, nil
}

// checkNameFree refuses a name and version another LLM proxy of the organization holds, which the artifacts table's
// unique key (organization, kind, name, version) would otherwise reject.
func (i *llmProxyImporter) checkNameFree(
	ctx context.Context, tx *gorm.DB, in importInput, cfg importedLLMProxy, self *uuid.UUID,
) error {
	q := tx.WithContext(ctx).Model(&gwmodels.Artifact{}).
		Where("org_id = ? AND kind = ? AND name = ? AND version = ?", in.OUID, gwmodels.KindLLMProxy, cfg.DisplayName, cfg.Version)
	if self != nil {
		q = q.Where("id <> ?", *self)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return fmt.Errorf("failed to check the name of the imported LLM proxy: %w", err)
	}
	if n > 0 {
		return newItemError(msgLLMProxyNameTaken, cfg.DisplayName, cfg.Version)
	}
	return nil
}

// mark marks the proxy imported, with no core row. A proxy already marked keeps its label unless the push refreshes it.
func (i *llmProxyImporter) mark(ctx context.Context, tx *gorm.DB, in importInput, proxy uuid.UUID, refresh bool) error {
	s := i.svc
	existing, err := s.imports.Mark(ctx, tx, in.OUID, proxy)
	if err != nil {
		return fmt.Errorf("failed to read the mark of LLM proxy %q: %w", in.Handle, err)
	}
	if existing != nil && !refresh {
		return nil
	}
	if err := s.imports.MarkImported(ctx, tx, gwmodels.ImportedArtifact{
		ArtifactUUID: proxy, OUID: in.OUID, SourceLabel: in.SourceLabel,
	}); err != nil {
		return fmt.Errorf("failed to mark LLM proxy %q imported: %w", in.Handle, err)
	}
	return nil
}

func (i *llmProxyImporter) placement(in importInput, proxy uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: in.OUID, ArtifactUUID: proxy, Kind: gwmodels.KindLLMProxy, Handle: in.Handle},
		GatewayUUID: in.Gateway.UUID,
	}
}

// place records the gateway's copy as a placement on the proxy.
func (i *llmProxyImporter) place(ctx context.Context, tx *gorm.DB, in importInput, proxy uuid.UUID, content []byte) error {
	_, err := i.svc.deployments.RecordImported(ctx, tx, i.placement(in, proxy), &gwmodels.Deployment{Content: content},
		in.Status, in.Revision)
	if err != nil {
		return fmt.Errorf("failed to record the placement of LLM proxy %q: %w", in.Handle, err)
	}
	return nil
}

// remove records that this gateway no longer runs the proxy. The proxy and its marks stay.
func (i *llmProxyImporter) remove(ctx context.Context, in importInput) importOutcome {
	s := i.svc
	proxy, err := i.imported(ctx, in)
	if err != nil {
		return importOutcome{Err: err}
	}
	if proxy == nil {
		return importOutcome{}
	}
	at := in.UpdatedAt
	if at.IsZero() {
		at = time.Now()
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := s.deployments.RecordImportRemoved(ctx, tx, i.placement(in, proxy.UUID), at)
		return err
	})
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to record the removal of LLM proxy %q: %w", in.Handle, err)}
	}
	return importOutcome{ID: proxy.UUID.String()}
}
