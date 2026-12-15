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
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const testPortalOU = "0190a000-0000-7000-8000-000000000001"

// testPortalKey is a dummy portal access key: 64 hex characters, as the registry requires.
var testPortalKey = strings.Repeat("a1b2c3d4", 8)

func newTestRegistry(repo *PortalRepositoryMock, secrets *fakeSecrets) *registryService {
	svc := NewRegistryService(repo, secrets, true, discardLogger()).(*registryService)
	// No DNS in unit tests: a host name resolves to a private address; an IP literal is
	// still checked as given.
	svc.resolvePrivate = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if _, err := netip.ParseAddr(host); err == nil {
			return portalclient.ResolvePrivateAllowed(ctx, host)
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.10")}, nil
	}
	return svc
}

func validPortalInput() PortalInput {
	return PortalInput{
		Name:      "Partners Portal",
		Handle:    "partners",
		URL:       "https://partners.example.internal:9545/",
		PublicURL: "https://localhost:9545/api-portal/default",
		SharedKey: testPortalKey,
	}
}

// storedPortal is a registered portal whose key is in secrets.
func storedPortal(t *testing.T, secrets *fakeSecrets, status string) *Portal {
	t.Helper()
	p := &Portal{
		ID: uuid.New(), OrgID: testPortalOU, Handle: "partners", DisplayName: "Partners",
		URL: "https://partners.example.internal:9545", Status: status,
		UpdatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	require.NoError(t, secrets.Put(context.Background(), testPortalOU, sharedKeyPath(p), testPortalKey))
	return p
}

func TestAPIPortalService_Create(t *testing.T) {
	var created *Portal
	repo := &PortalRepositoryMock{
		GetByURLFunc: func(context.Context, string, string) (*Portal, error) { return nil, gorm.ErrRecordNotFound },
		CreateFunc: func(_ context.Context, p *Portal, also TxStep) error {
			created = p
			return also(nil)
		},
	}
	secrets := newFakeSecrets()
	svc := newTestRegistry(repo, secrets)

	p, err := svc.Create(context.Background(), testPortalOU, validPortalInput())
	require.NoError(t, err)
	require.Same(t, created, p)
	assert.Equal(t, testPortalOU, p.OrgID)
	assert.Equal(t, "partners", p.Handle)
	assert.Equal(t, "https://partners.example.internal:9545", p.URL, "trailing slash trimmed")
	assert.Equal(t, PortalStatusActive, p.Status)
	require.NotNil(t, p.PublicURL)

	key, err := secrets.Get(context.Background(), testPortalOU, sharedKeyPath(p))
	require.NoError(t, err)
	assert.Equal(t, testPortalKey, key, "the key goes to the secret store, inside the create")

	target, err := svc.Target(context.Background(), p)
	require.NoError(t, err)
	assert.Equal(t, "SharedKey "+testPortalKey, target.Authorization)
	assert.Equal(t, p.URL, target.BaseURL)
}

// The name and description limits count characters, as the database columns and
// the console do: a description in a non-Latin script fits by its characters.
func TestAPIPortalService_LimitsCountCharacters(t *testing.T) {
	repo := &PortalRepositoryMock{
		GetByURLFunc: func(context.Context, string, string) (*Portal, error) { return nil, gorm.ErrRecordNotFound },
		CreateFunc:   func(_ context.Context, _ *Portal, also TxStep) error { return also(nil) },
	}
	in := validPortalInput()
	in.Name = strings.Repeat("න", maxPortalNameLength)
	in.Description = strings.Repeat("ශ", maxPortalDescriptionLength)
	_, err := newTestRegistry(repo, newFakeSecrets()).Create(context.Background(), testPortalOU, in)
	require.NoError(t, err)

	in.Description += "ශ"
	_, err = newTestRegistry(repo, newFakeSecrets()).Create(context.Background(), testPortalOU, in)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

func TestAPIPortalService_CreateKeepsTheKeyAsTyped(t *testing.T) {
	repo := &PortalRepositoryMock{
		GetByURLFunc: func(context.Context, string, string) (*Portal, error) { return nil, gorm.ErrRecordNotFound },
		CreateFunc:   func(_ context.Context, _ *Portal, also TxStep) error { return also(nil) },
	}
	secrets := newFakeSecrets()
	svc := newTestRegistry(repo, secrets)
	in := validPortalInput()
	in.SharedKey = strings.ToUpper(testPortalKey)
	p, err := svc.Create(context.Background(), testPortalOU, in)
	require.NoError(t, err)
	target, err := svc.Target(context.Background(), p)
	require.NoError(t, err)
	assert.Equal(t, "SharedKey "+strings.ToUpper(testPortalKey), target.Authorization,
		"the portal hashes the key's text as is")

	// Spaces around a pasted key are dropped, as the API Control Plane does.
	in.Handle, in.URL, in.SharedKey = "partners-eu", "https://eu.example.com", " "+testPortalKey+"\n"
	p, err = svc.Create(context.Background(), testPortalOU, in)
	require.NoError(t, err)
	target, err = svc.Target(context.Background(), p)
	require.NoError(t, err)
	assert.Equal(t, "SharedKey "+testPortalKey, target.Authorization)
}

func TestAPIPortalService_CreateRejectsInvalidInput(t *testing.T) {
	cases := map[string]func(in *PortalInput){
		"empty name":             func(in *PortalInput) { in.Name = " " },
		"uppercase handle":       func(in *PortalInput) { in.Handle = "Partners" },
		"short handle":           func(in *PortalInput) { in.Handle = "ab" },
		"handle ends in hyphen":  func(in *PortalInput) { in.Handle = "partners-" },
		"handle double hyphen":   func(in *PortalInput) { in.Handle = "partners--eu" },
		"http url":               func(in *PortalInput) { in.URL = "http://portal.example.com" },
		"url with credentials":   func(in *PortalInput) { in.URL = "https://user:pw@portal.example.com" },
		"url with query":         func(in *PortalInput) { in.URL = "https://portal.example.com?x=1" },
		"url with api-portal":    func(in *PortalInput) { in.URL = "https://portal.example.com/api-portal" },
		"relative url":           func(in *PortalInput) { in.URL = "portal.example.com" },
		"public url ftp":         func(in *PortalInput) { in.PublicURL = "ftp://portal.example.com" },
		"short key":              func(in *PortalInput) { in.SharedKey = "abc" },
		"non-hex key":            func(in *PortalInput) { in.SharedKey = strings.Repeat("z", 64) },
		"public url without org": func(in *PortalInput) { in.PublicURL = "https://portal.example.com" },
		"public url no org name": func(in *PortalInput) { in.PublicURL = "https://portal.example.com/api-portal/" },
		"long description":       func(in *PortalInput) { in.Description = strings.Repeat("d", 1024) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// CreateFunc nil: the repository must not be reached.
			secrets := newFakeSecrets()
			svc := newTestRegistry(&PortalRepositoryMock{}, secrets)
			in := validPortalInput()
			mutate(&in)
			_, err := svc.Create(context.Background(), testPortalOU, in)
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Zero(t, secrets.len(), "no key is stored for a refused registration")
		})
	}
}

func TestAPIPortalService_CreateRefusesPrivateAddressUnlessAllowed(t *testing.T) {
	svc := NewRegistryService(&PortalRepositoryMock{}, newFakeSecrets(), false, discardLogger())
	in := validPortalInput()
	in.URL = "https://127.0.0.1:9545"
	_, err := svc.Create(context.Background(), testPortalOU, in)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// With private addresses allowed, a portal may be on a private network, but never at the cloud
// metadata endpoint: that is refused when the portal is saved, not only when it is called.
func TestAPIPortalService_CreateRefusesMetadataEvenWithPrivateAllowed(t *testing.T) {
	svc := NewRegistryService(&PortalRepositoryMock{}, newFakeSecrets(), true, discardLogger())
	in := validPortalInput()
	in.URL = "https://169.254.169.254"
	_, err := svc.Create(context.Background(), testPortalOU, in)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

func TestAPIPortalService_CreateHandleTaken(t *testing.T) {
	repo := &PortalRepositoryMock{
		GetByURLFunc: func(context.Context, string, string) (*Portal, error) { return nil, gorm.ErrRecordNotFound },
		CreateFunc:   func(context.Context, *Portal, TxStep) error { return ErrPortalHandleTaken },
	}
	_, err := newTestRegistry(repo, newFakeSecrets()).Create(context.Background(), testPortalOU, validPortalInput())
	assert.ErrorIs(t, err, ErrPortalHandleTaken)
}

func TestAPIPortalService_CreateRefusesAPortalTheOrgHasAlready(t *testing.T) {
	existing := Portal{Handle: "partners-old", URL: "https://partners.example.internal:9545"}
	repo := &PortalRepositoryMock{
		GetByURLFunc: func(_ context.Context, _, url string) (*Portal, error) {
			if url == existing.URL {
				return &existing, nil
			}
			return nil, gorm.ErrRecordNotFound
		},
		CreateFunc: func(context.Context, *Portal, TxStep) error { t.Fatal("nothing is stored"); return nil },
	}
	svc := newTestRegistry(repo, newFakeSecrets())
	for _, typed := range []string{
		"https://partners.example.internal:9545",
		"https://PARTNERS.example.internal:9545/",
		"HTTPS://partners.example.internal:9545//",
	} {
		in := validPortalInput()
		in.URL = typed
		_, err := svc.Create(context.Background(), testPortalOU, in)
		require.ErrorIs(t, err, ErrPortalURLTaken, typed)
		assert.Contains(t, err.Error(), `"partners-old"`, "names the registration that has it")
	}
}

func TestAPIPortalService_UpdateRefusesAnotherRegistrationsURL(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	other := Portal{Handle: "internal", URL: "https://internal.example.com"}
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) {
			cp := *stored
			return &cp, nil
		},
		GetByURLFunc: func(_ context.Context, _, url string) (*Portal, error) {
			for _, p := range []Portal{*stored, other} {
				if p.URL == url {
					return &p, nil
				}
			}
			return nil, gorm.ErrRecordNotFound
		},
		UpdateFunc: func(context.Context, *Portal, time.Time, TxStep) error { return nil },
	}
	svc := newTestRegistry(repo, secrets)

	taken := "https://Internal.example.com:443/"
	_, err := svc.Update(context.Background(), testPortalOU, "partners", PortalUpdate{URL: &taken})
	require.ErrorIs(t, err, ErrPortalURLTaken)

	own := "https://partners.example.internal:9545/"
	_, err = svc.Update(context.Background(), testPortalOU, "partners", PortalUpdate{URL: &own})
	require.NoError(t, err, "its own URL is not taken")
}

func TestCanonicalPortalURL(t *testing.T) {
	cases := map[string]string{
		"https://Portal.Example.com/":           "https://portal.example.com",
		"https://portal.example.com:443":        "https://portal.example.com",
		"https://portal.example.com:9543/":      "https://portal.example.com:9543",
		"https://portal.example.com/devportal/": "https://portal.example.com/devportal",
		"https://[::1]:9543":                    "https://[::1]:9543",
	}
	for in, want := range cases {
		got, err := parsePortalURL(in, "url", false)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	got, err := parsePortalURL("http://portal.example.com:80/", "publicUrl", true)
	require.NoError(t, err)
	assert.Equal(t, "http://portal.example.com", got)
}

func TestValidatePublicURLKeepsTheOrganization(t *testing.T) {
	cases := map[string]string{
		"https://Portal.Example.com:443/api-portal/acme/":                       "https://portal.example.com/api-portal/acme",
		"http://localhost:9546/api-portal/acme-5103b0":                          "http://localhost:9546/api-portal/acme-5103b0",
		"https://portal.example.com/api-portal/acme/views/default/mcp/deepwiki": "https://portal.example.com/api-portal/acme",
		"https://example.com/dev/api-portal/default":                            "https://example.com/dev/api-portal/default",
	}
	for in, want := range cases {
		got, err := validatePublicURL(in)
		require.NoError(t, err, in)
		require.NotNil(t, got, in)
		assert.Equal(t, want, *got, in)
	}
	none, err := validatePublicURL("  ")
	require.NoError(t, err)
	assert.Nil(t, none, "empty means none")
}

// A URL within the limit as typed can outgrow its column once escaped: that is a validation error, not a 500.
func TestPortalURLsAreLimitedOnceEscaped(t *testing.T) {
	org := strings.Repeat("é", 120) // 240 bytes typed, 720 once escaped
	_, err := validatePublicURL("https://portal.example.com/api-portal/" + org)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	_, err = parsePortalURL("https://portal.example.com/"+org, "spec.url", false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
}

func TestAPIPortalService_Get(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		repo := &PortalRepositoryMock{
			GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return nil, gorm.ErrRecordNotFound },
		}
		_, err := newTestRegistry(repo, newFakeSecrets()).Get(context.Background(), testPortalOU, "x")
		assert.ErrorIs(t, err, ErrPortalNotFound)
	})
	t.Run("a real error is not masked as not found", func(t *testing.T) {
		boom := errors.New("connection reset")
		repo := &PortalRepositoryMock{
			GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return nil, boom },
		}
		_, err := newTestRegistry(repo, newFakeSecrets()).Get(context.Background(), testPortalOU, "x")
		assert.ErrorIs(t, err, boom)
		assert.NotErrorIs(t, err, ErrPortalNotFound)
	})
}

func TestAPIPortalService_UpdateRotatesKey(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	readAt := stored.UpdatedAt
	newKey := strings.Repeat("ab", 32)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		UpdateFunc: func(_ context.Context, _ *Portal, at time.Time, also TxStep) error {
			assert.Equal(t, readAt, at, "the update is conditional on the version read")
			require.NotNil(t, also, "a rotation writes the key in the update's transaction")
			return also(nil)
		},
	}
	svc := newTestRegistry(repo, secrets)
	empty := ""
	p, err := svc.Update(context.Background(), testPortalOU, "partners", PortalUpdate{SharedKey: &newKey, PublicURL: &empty})
	require.NoError(t, err)
	assert.Nil(t, p.PublicURL, "an empty publicUrl clears it")
	target, err := svc.Target(context.Background(), p)
	require.NoError(t, err)
	assert.Equal(t, "SharedKey "+newKey, target.Authorization)
}

func TestAPIPortalService_UpdateWithoutKeyLeavesItAlone(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		UpdateFunc: func(_ context.Context, _ *Portal, _ time.Time, also TxStep) error {
			assert.Nil(t, also, "no key change, no secret write")
			return nil
		},
	}
	name := "Renamed"
	p, err := newTestRegistry(repo, secrets).Update(context.Background(), testPortalOU, "partners", PortalUpdate{Name: &name})
	require.NoError(t, err)
	assert.Equal(t, "Renamed", p.DisplayName)
}

func TestAPIPortalService_UpdateConflict(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		UpdateFunc: func(context.Context, *Portal, time.Time, TxStep) error {
			return fmt.Errorf("%w: changed", httpx.ErrConflict)
		},
	}
	name := "Renamed"
	_, err := newTestRegistry(repo, secrets).Update(context.Background(), testPortalOU, "partners", PortalUpdate{Name: &name})
	assert.ErrorIs(t, err, httpx.ErrConflict)
}

func TestAPIPortalService_DeleteRemovesTheKey(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		DeleteFunc: func(_ context.Context, _ string, _ uuid.UUID, also TxStep) (bool, error) {
			return true, also(nil)
		},
	}
	require.NoError(t, newTestRegistry(repo, secrets).Delete(context.Background(), testPortalOU, "partners"))
	assert.Zero(t, secrets.len(), "the key goes with the portal")
}

// A listing saved while the portal was going trips the foreign key: the
// delete answers a conflict to retry, and the key stays.
func TestAPIPortalService_DeleteRaceIsAConflict(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		DeleteFunc: func(context.Context, string, uuid.UUID, TxStep) (bool, error) {
			return false, fmt.Errorf("%w: try again", httpx.ErrConflict)
		},
	}
	err := newTestRegistry(repo, secrets).Delete(context.Background(), testPortalOU, "partners")
	assert.ErrorIs(t, err, httpx.ErrConflict)
	assert.Equal(t, 1, secrets.len())
}

// fakePortalSecretRemover records the webhook secrets a portal delete removes.
type fakePortalSecretRemover struct {
	called [2]string
	err    error
}

func (f *fakePortalSecretRemover) deletePortalSecrets(_ context.Context, orgID, portalID string) error {
	f.called = [2]string{orgID, portalID}
	return f.err
}

// As Platform API: a deleted portal's webhook secrets go with it, after the row. They are
// found by the portal's id, which a portal added again with the same handle doesn't share.
func TestAPIPortalService_DeleteRemovesTheWebhookSecret(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		DeleteFunc: func(_ context.Context, _ string, _ uuid.UUID, also TxStep) (bool, error) {
			return true, also(nil)
		},
	}
	reg := newTestRegistry(repo, secrets)
	webhooks := &fakePortalSecretRemover{}
	reg.webhooks = webhooks
	require.NoError(t, reg.Delete(context.Background(), testPortalOU, "partners"))
	assert.Equal(t, [2]string{testPortalOU, stored.ID.String()}, webhooks.called)
}

// A portal that is still registered keeps its webhook secret.
func TestAPIPortalService_FailedDeleteKeepsTheWebhookSecret(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		DeleteFunc: func(context.Context, string, uuid.UUID, TxStep) (bool, error) {
			return false, errors.New("db down")
		},
	}
	reg := newTestRegistry(repo, secrets)
	webhooks := &fakePortalSecretRemover{}
	reg.webhooks = webhooks
	require.Error(t, reg.Delete(context.Background(), testPortalOU, "partners"))
	assert.Equal(t, [2]string{}, webhooks.called, "a live portal keeps its secret")
}

// The portal is gone even when its webhook secret could not be removed: the
// failure is logged and the delete stands.
func TestAPIPortalService_WebhookSecretFailureDoesNotFailTheDelete(t *testing.T) {
	secrets := newFakeSecrets()
	stored := storedPortal(t, secrets, PortalStatusActive)
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) { return stored, nil },
		DeleteFunc: func(_ context.Context, _ string, _ uuid.UUID, also TxStep) (bool, error) {
			return true, also(nil)
		},
	}
	reg := newTestRegistry(repo, secrets)
	reg.webhooks = &fakePortalSecretRemover{err: errors.New("secret store down")}
	require.NoError(t, reg.Delete(context.Background(), testPortalOU, "partners"))
}

func TestAPIPortalService_UpdateStatusRejectsUnknownStatus(t *testing.T) {
	err := newTestRegistry(&PortalRepositoryMock{}, newFakeSecrets()).
		UpdateStatus(context.Background(), testPortalOU, "partners", "deleting")
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

func TestKeyFingerprint(t *testing.T) {
	fp := keyFingerprint(testPortalKey)
	assert.True(t, strings.HasPrefix(fp, "sha256:"))
	assert.True(t, strings.HasSuffix(fp, testPortalKey[60:]))
	assert.NotContains(t, fp, testPortalKey[:16], "never the key itself")
}

// The request timeout is checked as seconds: a number too big for a duration is refused, not wrapped around.
func TestLoadSettingsBoundsTheRequestTimeout(t *testing.T) {
	settingsWith := func(v string) func(string) string {
		return func(key string) string {
			if key == SettingRequestTimeoutSeconds {
				return v
			}
			return ""
		}
	}
	for _, bad := range []string{"0", "301", "10000000000", "x"} {
		_, err := loadSettings(settingsWith(bad))
		assert.Error(t, err, bad)
	}
	s, err := loadSettings(settingsWith("300"))
	require.NoError(t, err)
	assert.Equal(t, 300*time.Second, s.timeout)
}

// A portal's key that can't be read leaves the portal unavailable, as on Platform API.
func TestTargetWithoutAKeyIsUnavailable(t *testing.T) {
	svc := newTestRegistry(&PortalRepositoryMock{}, newFakeSecrets())
	_, err := svc.Target(context.Background(), &Portal{OrgID: testPortalOU, Handle: "partners", URL: "https://p.example.com"})
	assert.ErrorIs(t, err, ErrPortalUnavailable)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "the cause stays in the chain")
	assert.NotContains(t, err.Error(), modkit.ErrNotFound.Error(), "but not in the message")
}

// A pending portal's URL can't change, as on Platform API.
func TestPendingPortalKeepsItsURL(t *testing.T) {
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*Portal, error) {
			return &Portal{OrgID: testPortalOU, Handle: "partners", URL: "https://partners.example.internal:9545", Status: PortalStatusPending}, nil
		},
	}
	moved := "https://elsewhere.example.internal:9545"
	_, err := newTestRegistry(repo, newFakeSecrets()).Update(context.Background(), testPortalOU, "partners", PortalUpdate{URL: &moved})
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// A handle no portal could have is refused before any read.
func TestRegistryRefusesUnstorableHandles(t *testing.T) {
	_, err := newTestRegistry(&PortalRepositoryMock{}, newFakeSecrets()).Get(context.Background(), testPortalOU, "part\x00ners")
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}
