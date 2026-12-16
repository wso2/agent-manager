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

package vaulttest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/vault"
)

// ExternalProvider is the provider name External records.
const ExternalProvider = "test-external"

// ErrInjected is what External returns for a failure a test asked for.
var ErrInjected = errors.New("injected vault failure")

// External is an in-memory external vault that versions each entry the way a
// cloud secret manager does: Seal writes a new version and returns a reference
// to it, and Destroy removes only the version it is given. Tests can make the
// next calls fail.
type External struct {
	mu       sync.Mutex
	versions map[string][]byte
	retired  map[string]struct{}

	// FailSeal and FailDestroy make that many following calls fail.
	FailSeal    int
	FailDestroy int
	// Destroyed lists every reference Destroy removed, in order.
	Destroyed []string
	// OnOpen, when set, runs at the start of every Open, outside the vault's lock.
	OnOpen func()
}

var _ vault.ExternalVault = (*External)(nil)

// NewExternal returns an empty External.
func NewExternal() *External {
	return &External{versions: map[string][]byte{}, retired: map[string]struct{}{}}
}

func (e *External) Provider() string { return ExternalProvider }

func (e *External) PromotionReference(ref vault.Ref) (string, error) {
	if ref.OperationID == uuid.Nil {
		return "", errors.New("promotion operation ID is required")
	}
	return "amp/" + ref.OrgID + "/" + ref.OwnerKind + "/" + ref.SecretID.String() + "#" + ref.OperationID.String(), nil
}

func (e *External) Seal(ctx context.Context, ref vault.Ref, plaintext []byte, _ *vault.Sealed) (vault.Sealed, error) {
	path, err := e.PromotionReference(ref)
	if err != nil {
		return vault.Sealed{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return vault.Sealed{}, err
	}
	if e.FailSeal > 0 {
		e.FailSeal--
		return vault.Sealed{}, ErrInjected
	}
	if _, removed := e.retired[path]; removed {
		return vault.Sealed{}, errors.New("promotion was canceled")
	}
	if value, exists := e.versions[path]; exists && !bytes.Equal(value, plaintext) {
		return vault.Sealed{}, errors.New("promotion already stored a different value")
	}
	e.versions[path] = slices.Clone(plaintext)
	return vault.Sealed{ExternalRef: path}, nil
}

func (e *External) Open(_ context.Context, _ vault.Ref, sealed vault.Sealed) ([]byte, error) {
	if e.OnOpen != nil {
		e.OnOpen()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	value, ok := e.versions[sealed.ExternalRef]
	if !ok {
		return nil, fmt.Errorf("vault entry %s does not exist", sealed.ExternalRef)
	}
	return slices.Clone(value), nil
}

func (e *External) Destroy(_ context.Context, _ vault.Ref, sealed vault.Sealed) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.FailDestroy > 0 {
		e.FailDestroy--
		return ErrInjected
	}
	delete(e.versions, sealed.ExternalRef)
	if strings.HasPrefix(sealed.ExternalRef, "amp/") {
		e.retired[sealed.ExternalRef] = struct{}{}
	}
	e.Destroyed = append(e.Destroyed, sealed.ExternalRef)
	return nil
}

// Has reports whether the version ref names is stored.
func (e *External) Has(ref string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.versions[ref]
	return ok
}

// Len is how many versions are stored.
func (e *External) Len() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.versions)
}

// Value returns the stored value of the version ref names.
func (e *External) Value(ref string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return string(e.versions[ref])
}

// LocalAndExternal returns the local vault under Key and an External, set to
// seal new values with the External.
func LocalAndExternal(t testing.TB) (*vault.Vaults, *External) {
	t.Helper()
	local, err := vault.NewLocal(Key)
	if err != nil {
		t.Fatalf("building the test vault: %v", err)
	}
	external := NewExternal()
	return vault.Of(external, local), external
}
