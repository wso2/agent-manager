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

package observability

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// coreKeySet is the key set the tests' core publishes.
const coreKeySet = `{"keys":[{"kty":"RSA","kid":"k1","use":"sig","alg":"RS256","n":"AQAB","e":"AQAB"}]}`

// TestPublicKeysRoute: observability-query gets the core's key set as it
// reads it, never cached; any other caller is refused, and a core that can't
// read its keys answers 503.
func TestPublicKeysRoute(t *testing.T) {
	keys := publicKeys{
		keys: func(context.Context) ([]byte, error) { return []byte(coreKeySet), nil },
		log:  slog.New(slog.DiscardHandler),
	}
	w := call(keys.serve, QueryWorkload, struct{}{})
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, coreKeySet, w.Body.String(), "the key set as the core reads it")
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

	for _, wl := range []string{"", "other", "-"} {
		w := call(keys.serve, wl, struct{}{})
		assert.Equal(t, http.StatusForbidden, w.Code, "workload %q", wl)
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		assert.NotContains(t, w.Body.String(), "AQAB")
	}

	keys.keys = func(context.Context) ([]byte, error) { return nil, errors.New("no key pairs loaded") }
	w = call(keys.serve, QueryWorkload, struct{}{})
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.NotContains(t, w.Body.String(), "no key pairs loaded")
}

// fakeTokens signs workload tokens as plain JSON and publishes coreKeySet.
type fakeTokens struct{}

func (fakeTokens) IssueWorkload(w modkit.Workload, ttl time.Duration) (string, time.Time, error) {
	buf, err := json.Marshal(w)
	return base64.RawURLEncoding.EncodeToString(buf), time.Now().Add(ttl), err
}

func (fakeTokens) VerifyWorkload(token string) (modkit.Workload, error) {
	var w modkit.Workload
	buf, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return w, err
	}
	return w, json.Unmarshal(buf, &w)
}

func (fakeTokens) PublicKeys(context.Context) ([]byte, error) { return []byte(coreKeySet), nil }

// TestPublicKeysRouteOnTheHost: on the core's internal server the route needs
// a token for this module with keys.read, answers observability-query's with
// the core's keys, and answers 401 module_inactive while the module is
// disabled.
func TestPublicKeysRouteOnTheHost(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate&_time_format=sqlite"
	db, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, dbmigrations.MigrateBaseline(db, "sqlite"))
	h := modhost.NewWith(db, "sqlite", slog.New(slog.DiscardHandler), []modkit.Module{New()})
	h.Attach(modhost.Deps{Tokens: fakeTokens{}})
	_, err = h.Migrate(ctx)
	require.NoError(t, err)
	require.NoError(t, h.Boot(ctx))
	_, err = h.Install(ctx, Name, false)
	require.NoError(t, err)

	fetch := func(wl modkit.Workload) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/m/observability/internal"+obsproto.PathKeys, strings.NewReader("{}"))
		if wl.Module != "" {
			token, _, err := fakeTokens{}.IssueWorkload(wl, time.Minute)
			require.NoError(t, err)
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeInternal().ServeHTTP(w, r)
		return w
	}
	query := modkit.Workload{Module: Name, Name: QueryWorkload, Instance: "q-0", Scopes: []string{
		obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport, obsproto.ScopeKeysRead,
	}}

	w := fetch(query)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, coreKeySet, w.Body.String())
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))

	assert.Equal(t, http.StatusUnauthorized, fetch(modkit.Workload{}).Code, "no token")
	withoutScope := query
	withoutScope.Scopes = []string{obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport}
	assert.Equal(t, http.StatusForbidden, fetch(withoutScope).Code, "without keys.read")
	readToken := modkit.Workload{Module: Name, Subject: obsproto.UserSubject("u1"), Scopes: []string{obsproto.ScopeTracesRead}}
	assert.Equal(t, http.StatusForbidden, fetch(readToken).Code, "a read token")
	otherModule := query
	otherModule.Module = "aigateway"
	assert.Equal(t, http.StatusForbidden, fetch(otherModule).Code, "another module's token")
	noWorkload := modkit.Workload{Module: Name, Subject: "run:x", Scopes: []string{obsproto.ScopeKeysRead}}
	assert.Equal(t, http.StatusForbidden, fetch(noWorkload).Code, "a token with the scope that names no workload")

	require.NoError(t, h.Disable(ctx, Name))
	w = fetch(query)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), modhost.ErrModuleInactive)
	assert.NotContains(t, w.Body.String(), "AQAB")
	require.NoError(t, h.Enable(ctx, Name))
	assert.Equal(t, http.StatusOK, fetch(query).Code, "enabled again")
}
