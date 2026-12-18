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

package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
)

// provider is an identity provider: its discovery document, which doc
// renders from the provider's own URL, and its keys at /keys, or, once
// moved, only at /moved-keys.
type provider struct {
	*httptest.Server
	discoveries atomic.Int32
	doc         atomic.Pointer[func(issuer string) (status int, body string)]
	moved       atomic.Bool
}

// goodDocument names the issuer itself and its keys at /keys.
func goodDocument(issuer string) (int, string) {
	return http.StatusOK, fmt.Sprintf(`{"issuer":%q,"jwks_uri":%q}`, issuer, issuer+"/keys")
}

func newProvider(t *testing.T, keys []byte) *provider {
	t.Helper()
	p := &provider{}
	good := goodDocument
	p.doc.Store(&good)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		p.discoveries.Add(1)
		status, body := (*p.doc.Load())(p.URL)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		if p.moved.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(keys)
	})
	mux.HandleFunc("GET /moved-keys", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(keys) })
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

// TestUserKeysAreFoundFromTheIssuer: with no keys address, the identity
// provider's keys come from the address its discovery document names, which
// is looked up once.
func TestUserKeysAreFoundFromTheIssuer(t *testing.T) {
	idp := controllertest.NewSigner(t, "idp-1")
	p := newProvider(t, controllertest.KeySet(t, idp))
	log, logs := jsonLog()
	keys := NewKeys()
	f := newKeyFetcher("the identity provider", "", keysInterval, keys, log)
	f.issuer = p.URL
	f.Fetch(context.Background())
	f.Fetch(context.Background())
	if !verifies(t, keys, idp) {
		t.Fatalf("the keys in use aren't the identity provider's:\n%s", logs.String())
	}
	if n := p.discoveries.Load(); n != 1 {
		t.Errorf("the discovery document was read %d times, want once", n)
	}
	if !strings.Contains(logs.String(), "found the identity provider's public keys address in its discovery document") ||
		!strings.Contains(logs.String(), p.URL+"/keys") {
		t.Errorf("the keys address isn't logged:\n%s", logs.String())
	}
}

// TestUserKeysAddressIsLookedUpAgainAfterAFailedDownload: when the address
// the discovery document named stops answering, the document is read again
// and the keys come from the address it names now.
func TestUserKeysAddressIsLookedUpAgainAfterAFailedDownload(t *testing.T) {
	idp := controllertest.NewSigner(t, "idp-1")
	p := newProvider(t, controllertest.KeySet(t, idp))
	log, logs := jsonLog()
	keys := NewKeys()
	f := newKeyFetcher("the identity provider", "", keysInterval, keys, log)
	f.issuer = p.URL
	f.Fetch(context.Background())
	p.moved.Store(true)
	moved := func(issuer string) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"issuer":%q,"jwks_uri":%q}`, issuer, issuer+"/moved-keys")
	}
	p.doc.Store(&moved)
	f.Fetch(context.Background())
	if n := p.discoveries.Load(); n != 1 || !verifies(t, keys, idp) {
		t.Fatalf("a failed download: %d lookups, want 1 and the last good keys kept:\n%s", n, logs.String())
	}
	f.Fetch(context.Background())
	f.Fetch(context.Background())
	if n := p.discoveries.Load(); n != 2 {
		t.Errorf("the discovery document was read %d times, want once more after the failed download", n)
	}
	if f.state != fetchGood || !strings.Contains(logs.String(), p.URL+"/moved-keys") {
		t.Errorf("the keys don't come from the new address (state %v):\n%s", f.state, logs.String())
	}
}

// TestUserKeysAddressIsLookedUpAgainAfterABadKeySet: an address that answers
// with something other than a key set is looked up again too.
func TestUserKeysAddressIsLookedUpAgainAfterABadKeySet(t *testing.T) {
	idp := controllertest.NewSigner(t, "idp-1")
	p := newProvider(t, controllertest.KeySet(t, idp))
	log, logs := jsonLog()
	keys := NewKeys()
	f := newKeyFetcher("the identity provider", "", keysInterval, keys, log)
	f.issuer = p.URL
	notKeys := func(issuer string) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"issuer":%q,"jwks_uri":%q}`, issuer, issuer+"/.well-known/openid-configuration")
	}
	p.doc.Store(&notKeys)
	f.Fetch(context.Background())
	if f.state != fetchInvalid {
		t.Fatalf("state %v after a body that isn't a key set, want invalid:\n%s", f.state, logs.String())
	}
	good := goodDocument
	p.doc.Store(&good)
	f.Fetch(context.Background())
	if f.state != fetchGood || !verifies(t, keys, idp) {
		t.Errorf("the keys don't come from the address looked up again (state %v):\n%s", f.state, logs.String())
	}
}

// TestStartKeysWaitsForTheDiscoveryDocument: an identity provider that
// isn't up yet is asked again, and its keys are used once it answers.
func TestStartKeysWaitsForTheDiscoveryDocument(t *testing.T) {
	idp := controllertest.NewSigner(t, "idp-1")
	p := newProvider(t, controllertest.KeySet(t, idp))
	down := func(string) (int, string) { return http.StatusServiceUnavailable, "" }
	p.doc.Store(&down)
	log, logs := jsonLog()
	keys := NewKeys()
	f := newKeyFetcher("the identity provider", "", time.Hour, keys, log)
	f.issuer, f.retry = p.URL, 10*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.Run(ctx)
	for deadline := time.Now().Add(5 * time.Second); p.discoveries.Load() < 3; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d lookups, want more after a failed one", p.discoveries.Load())
		}
	}
	good := goodDocument
	p.doc.Store(&good)
	select {
	case <-keys.Ready():
	case <-time.After(5 * time.Second):
		t.Fatalf("the identity provider's keys never arrived:\n%s", logs.String())
	}
	if !verifies(t, keys, idp) {
		t.Error("the keys in use aren't the identity provider's")
	}
	if !strings.Contains(logs.String(), "the discovery document of "+p.URL+": answered 503") {
		t.Errorf("the failed lookup isn't logged:\n%s", logs.String())
	}
}

// TestDiscoveryRefusals: a document that isn't the issuer's own, or names no
// keys address that can be downloaded, gives no address.
func TestDiscoveryRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		doc  func(issuer string) (int, string)
		want string
	}{
		"not found":  {func(string) (int, string) { return http.StatusNotFound, "" }, "answered 404"},
		"a redirect": {func(string) (int, string) { return http.StatusFound, "" }, "answered 302"},
		"not JSON":   {func(string) (int, string) { return http.StatusOK, "<html>" }, "not a discovery document"},
		"another issuer": {func(string) (int, string) {
			return http.StatusOK, `{"issuer":"https://other.example.com","jwks_uri":"https://other.example.com/keys"}`
		}, "names another issuer"},
		"no keys address": {func(issuer string) (int, string) {
			return http.StatusOK, fmt.Sprintf(`{"issuer":%q}`, issuer)
		}, "names no usable jwks_uri"},
		"a keys address that isn't http": {func(issuer string) (int, string) {
			return http.StatusOK, fmt.Sprintf(`{"issuer":%q,"jwks_uri":"file:///etc/passwd"}`, issuer)
		}, "names no usable jwks_uri"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvider(t, nil)
			p.doc.Store(&tc.doc)
			log, _ := jsonLog()
			f := newKeyFetcher("the identity provider", "", keysInterval, NewKeys(), log)
			got, err := discoverKeysURL(context.Background(), f.client, p.URL)
			if err == nil || err.Error() != tc.want || got != "" {
				t.Errorf("discoverKeysURL = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	log, _ := jsonLog()
	f := newKeyFetcher("the identity provider", "", keysInterval, NewKeys(), log)
	if _, err := discoverKeysURL(context.Background(), f.client, "http://127.0.0.1:1"); err == nil || strings.Contains(err.Error(), "127.0.0.1:1/") {
		t.Errorf("an unreachable issuer: %v, want an error without the URL", err)
	}
	if _, err := discoverKeysURL(context.Background(), f.client, "http://bad host"); err == nil || err.Error() != "invalid issuer" {
		t.Errorf("an issuer that is no URL: %v", err)
	}
}
