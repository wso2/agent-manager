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
	"context"
	"io"
	"log/slog"
	"sync"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
)

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeSecrets is an in-memory modkit.Secrets keyed by organization and path.
// In(tx) returns the same store: tests check what is stored, not the
// transaction, which the repository's integration tests cover.
type fakeSecrets struct {
	mu     sync.Mutex
	values map[string]string
}

var _ modkit.Secrets = (*fakeSecrets)(nil)

func newFakeSecrets() *fakeSecrets { return &fakeSecrets{values: map[string]string{}} }

func (*fakeSecrets) Prepare(ctx context.Context, _, _, _ string) (context.Context, error) {
	return ctx, nil
}

func (s *fakeSecrets) Put(_ context.Context, orgID, path, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[orgID+"|"+path] = value
	return nil
}

func (s *fakeSecrets) Get(_ context.Context, orgID, path string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[orgID+"|"+path]
	if !ok {
		return "", modkit.ErrNotFound
	}
	return v, nil
}

func (s *fakeSecrets) Delete(_ context.Context, orgID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, orgID+"|"+path)
	return nil
}

func (s *fakeSecrets) In(*gorm.DB) modkit.Secrets { return s }

func (s *fakeSecrets) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.values)
}

// stubCredentials is a hand-written Credentials.
type stubCredentials struct{}

func (stubCredentials) Target(_ context.Context, p *Portal) (portalclient.Target, error) {
	return portalclient.Target{BaseURL: p.URL, Authorization: "SharedKey test"}, nil
}
