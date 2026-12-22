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

package services

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// projectIDTTL is how long a project's ID is reused before it is looked up
// again.
const projectIDTTL = 30 * time.Second

// ProjectIdentities looks up the IDs of projects. Settings name projects, and
// a project created later can take a deleted one's name; the ID tells them
// apart.
type ProjectIdentities struct {
	oc          client.OpenChoreoClient
	provisioner PublisherCredentialProvisioner
	now         func() time.Time

	mu    sync.Mutex
	cache map[projectIDKey]cachedProjectID
}

type projectIDKey struct{ ouID, name string }

type cachedProjectID struct {
	id      string
	expires time.Time
}

// NewProjectIdentities creates a ProjectIdentities.
func NewProjectIdentities(oc client.OpenChoreoClient, provisioner PublisherCredentialProvisioner) *ProjectIdentities {
	return &ProjectIdentities{oc: oc, provisioner: provisioner, now: time.Now, cache: map[projectIDKey]cachedProjectID{}}
}

// Bind returns the current ID of each named project, always looked up afresh.
// A name no project has fails with utils.ErrInvalidInput.
func (p *ProjectIdentities) Bind(ctx context.Context, ouID string, names []string) (map[string]string, error) {
	out := make(map[string]string, len(names))
	for _, name := range names {
		id, err := p.lookup(ctx, p.oc, ouID, name)
		if errors.Is(err, utils.ErrProjectNotFound) {
			return nil, fmt.Errorf("%w: project %q does not exist", utils.ErrInvalidInput, name)
		}
		if err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, nil
}

// Current returns the ID of the project of that name, or
// utils.ErrProjectNotFound. It serves API requests.
func (p *ProjectIdentities) Current(ctx context.Context, ouID, name string) (string, error) {
	if id, ok := p.cached(ouID, name); ok {
		return id, nil
	}
	return p.lookup(ctx, p.oc, ouID, name)
}

// CurrentInBackground is Current for work outside a request, which uses the
// organization's own credentials where it has them.
func (p *ProjectIdentities) CurrentInBackground(ctx context.Context, ouID, name string) (string, error) {
	if id, ok := p.cached(ouID, name); ok {
		return id, nil
	}
	oc := p.oc
	if p.provisioner.IsThunderMode() {
		var err error
		if oc, err = p.provisioner.GetOCClientForOrg(ctx, ouID); err != nil {
			return "", fmt.Errorf("failed to get the organization's client: %w", err)
		}
	}
	return p.lookup(ctx, oc, ouID, name)
}

// dropReplaced takes project out of the projects d is available to when the
// one of that name is not the one d was made available to. d is the caller's
// copy. current is Current or CurrentInBackground.
func dropReplaced(
	ctx context.Context, d *models.EventDestination, project string,
	current func(ctx context.Context, ouID, name string) (string, error),
) error {
	if !d.BoundTo(project) {
		return nil // nothing to compare, so no lookup
	}
	id, err := current(ctx, d.OUID, project)
	if err != nil && !errors.Is(err, utils.ErrProjectNotFound) {
		return err
	}
	d.DropReplacedProject(project, id)
	return nil
}

func (p *ProjectIdentities) cached(ouID, name string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.cache[projectIDKey{ouID, name}]
	return c.id, ok && p.now().Before(c.expires)
}

func (p *ProjectIdentities) lookup(ctx context.Context, oc client.OpenChoreoClient, ouID, name string) (string, error) {
	project, err := oc.GetProject(ctx, ouID, name)
	if err != nil {
		if errors.Is(err, utils.ErrProjectNotFound) || errors.Is(err, utils.ErrNotFound) {
			return "", fmt.Errorf("project %s: %w", name, utils.ErrProjectNotFound)
		}
		return "", fmt.Errorf("failed to get project %s: %w", name, err)
	}
	if project.UUID == "" {
		return "", fmt.Errorf("project %s has no ID", name)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for key, c := range p.cache {
		if !now.Before(c.expires) {
			delete(p.cache, key)
		}
	}
	p.cache[projectIDKey{ouID, name}] = cachedProjectID{id: project.UUID, expires: now.Add(projectIDTTL)}
	return project.UUID, nil
}
