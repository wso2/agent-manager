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

package query

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// keysInterval is how often public keys are downloaded.
	keysInterval = 5 * time.Minute
	// gatewayKeysInterval is how often the gateway keys are downloaded, and
	// so about how long a cancelled gateway key keeps working.
	gatewayKeysInterval = 30 * time.Second
	// keysRetry is how soon a failed download is tried again.
	keysRetry = 10 * time.Second
	// keysTimeout bounds one download.
	keysTimeout = 10 * time.Second
	// maxKeySetBytes caps a downloaded key set.
	maxKeySetBytes = 1 << 20
)

// fetchState is where the key downloads stand; the fetcher logs each change.
type fetchState int

const (
	fetchGood fetchState = iota
	fetchFailed
	fetchInvalid
	fetchUnwritable
	fetchOff
)

// offKid is the kid of the key the keys file holds while the module is off.
const offKid = "observability-off"

// noGatewayKeysKid is the kid of the key the gateway keys file holds while
// there are no gateway keys: the collector refuses a file with no key.
const noGatewayKeysKid = "no-gateway-keys"

// moduleState is whether the core has the module on, from the heartbeats.
type moduleState interface {
	Off() bool
	Changed() <-chan struct{}
}

// KeyFetcher keeps keys current with the public keys at a URL. With a
// module, it puts a key that verifies nothing in their place while the
// module is off, so every token is refused.
type KeyFetcher struct {
	// keysName names the keys in the log.
	keysName string
	// file names the keys file in the log, and holds names its keys.
	file  string
	holds string
	// source, when set, downloads the keys in place of the URL.
	source func(context.Context) ([]byte, error)
	// emptyOK takes an empty key set as no keys, stored as a key that
	// verifies nothing, instead of a bad answer.
	emptyOK bool
	// waiting is set while source has no token to download with yet.
	waiting bool
	// url is the keys' address. Empty, the address is found: the one
	// issuer's discovery document names, looked up again (lookUp) after a
	// download from it fails.
	url    string
	issuer string
	found  string
	lookUp bool
	every  time.Duration
	retry  time.Duration
	client *http.Client
	keys   *Keys
	log    *slog.Logger
	now    func() time.Time
	state  fetchState
	module moduleState
	// offKeys and noKeys are keys that verify nothing, made when first needed.
	offKeys map[string]*rsa.PublicKey
	noKeys  map[string]*rsa.PublicKey
}

// newKeyFetcher downloads the JWK Set at keysURL into keys. It checks an
// https server's certificate and follows no redirect.
func newKeyFetcher(whose, keysURL string, every time.Duration, keys *Keys, log *slog.Logger) *KeyFetcher {
	client := &http.Client{
		Timeout:       keysTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &KeyFetcher{
		keysName: whose + "'s public keys", file: "the keys file", holds: "agent key", url: keysURL, every: every, retry: keysRetry,
		client: client, keys: keys, log: log, now: time.Now,
	}
}

// CheckKeysURL refuses a URL keys can't be downloaded from.
func CheckKeysURL(keysURL string) error {
	u, err := url.Parse(keysURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("must be an http or https URL with no login")
	}
	return nil
}

// StartKeys downloads amp-api's public keys from keysURL into the keys file at
// path until ctx ends, or, while module is off, a key that verifies nothing.
// It returns the keys once they hold a set: at once from a good file,
// otherwise after the first good download or once the module is off, so a
// service with no keys never listens. ok is false when ctx ends first.
func StartKeys(ctx context.Context, keysURL, path string, module moduleState, log *slog.Logger) (keys *Keys, ok bool) {
	keys, err := LoadKeys(path)
	if err != nil {
		log.Warn("observability-query: no good keys file yet; waiting for amp-api's public keys before serving", "error", err)
		keys = NewKeys(path)
	}
	f := newKeyFetcher("amp-api", keysURL, keysInterval, keys, log)
	f.module = module
	go f.Run(ctx)
	select {
	case <-keys.Ready():
		return keys, true
	case <-ctx.Done():
		return nil, false
	}
}

// StartUserKeys downloads the identity provider's public keys until ctx ends,
// and keeps them in memory only: from keysURL, or, when it is empty, from the
// address issuer's discovery document names.
func StartUserKeys(ctx context.Context, keysURL, issuer string, log *slog.Logger) *Keys {
	keys := NewKeys("")
	f := newKeyFetcher("the identity provider", keysURL, keysInterval, keys, log)
	f.issuer = issuer
	go f.Run(ctx)
	return keys
}

// StartGatewayKeys downloads the gateway keys' public keys through session
// into the gateway keys file at path every 30 seconds until ctx ends: none
// while amp-api serves none, and, while the module is off, a key that
// verifies nothing. A good file is kept until the first download; without
// one the file holds a key that verifies nothing, so the collector can start.
func StartGatewayKeys(ctx context.Context, session *Session, path string, log *slog.Logger) (*Keys, error) {
	f, err := newGatewayKeyFetcher(session, path, log)
	if err != nil {
		return nil, err
	}
	go f.Run(ctx)
	return f.keys, nil
}

// newGatewayKeyFetcher downloads the gateway keys through session into the
// file at path, which it first writes with a key that verifies nothing unless
// it holds good keys.
func newGatewayKeyFetcher(session *Session, path string, log *slog.Logger) (*KeyFetcher, error) {
	f := newKeyFetcher("", "", gatewayKeysInterval, nil, log)
	f.keysName, f.file, f.holds = "the gateway keys' public keys", "the gateway keys file", "gateway key"
	f.emptyOK, f.module = true, session
	f.source = func(ctx context.Context) ([]byte, error) {
		return session.Get(ctx, obsproto.EndpointGatewayKeys, maxKeySetBytes)
	}
	keys, err := LoadKeys(path)
	if err != nil {
		keys = NewKeys(path)
		none, err := f.none()
		if err != nil {
			return nil, err
		}
		if _, err := keys.store(none, time.Time{}); err != nil {
			return nil, fmt.Errorf("gateway keys file: %w", err)
		}
	}
	f.keys = keys
	return f, nil
}

// Run downloads the keys again and again until ctx ends, and at once when the
// module turns off or on. Nothing else starts a download.
func (f *KeyFetcher) Run(ctx context.Context) {
	var changed <-chan struct{}
	if f.module != nil {
		changed = f.module.Changed()
	}
	for {
		f.Fetch(ctx)
		wait := f.every
		switch {
		case f.waiting:
			wait = standByPoll
		case f.state != fetchGood && f.state != fetchOff:
			wait = f.retry
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-time.After(wait):
		}
	}
}

// Fetch downloads the keys once and, when they are a good set, stores them.
// Any failure keeps the last good keys. While the module is off it stores
// the key that verifies nothing instead.
func (f *KeyFetcher) Fetch(ctx context.Context) {
	if f.module != nil && f.module.Off() {
		f.storeOff()
		return
	}
	raw, err := f.download(ctx)
	if ctx.Err() != nil {
		return
	}
	// No token yet, or amp-api down: the session says so itself.
	if f.waiting = errors.Is(err, errStandBy); f.waiting {
		return
	}
	if err != nil {
		f.enter(fetchFailed, err)
		return
	}
	keys, err := parseKeySet(raw)
	if err != nil && f.emptyOK && emptyKeySet(raw) {
		keys, err = f.none()
	}
	if err != nil {
		f.lookUp = true
		f.enter(fetchInvalid, err)
		return
	}
	changed, err := f.keys.store(keys, f.now())
	if err != nil {
		f.enter(fetchUnwritable, err)
		return
	}
	if changed {
		f.log.Info("observability-query: wrote "+f.keysName+" to "+f.file, "keys", len(keys))
	}
	f.enter(fetchGood, nil)
}

// storeOff makes a key that verifies nothing the keys file and the keys in
// use, keeping their age.
func (f *KeyFetcher) storeOff() {
	if f.state == fetchOff {
		return
	}
	if f.offKeys == nil {
		k, err := verifiesNothing(offKid)
		if err != nil {
			f.enter(fetchUnwritable, err)
			return
		}
		f.offKeys = k
	}
	if _, err := f.keys.store(f.offKeys, time.Time{}); err != nil {
		f.enter(fetchUnwritable, err)
		return
	}
	f.enter(fetchOff, nil)
}

// none is the key that stands for no keys, the same on every call.
func (f *KeyFetcher) none() (map[string]*rsa.PublicKey, error) {
	if f.noKeys == nil {
		k, err := verifiesNothing(noGatewayKeysKid)
		if err != nil {
			return nil, err
		}
		f.noKeys = k
	}
	return f.noKeys, nil
}

// verifiesNothing is a new public key named kid whose private key is dropped,
// so nothing can sign for it.
func verifiesNothing(kid string) (map[string]*rsa.PublicKey, error) {
	k, err := rsa.GenerateKey(rand.Reader, minKeyBits)
	if err != nil {
		return nil, err
	}
	return map[string]*rsa.PublicKey{kid: &k.PublicKey}, nil
}

// emptyKeySet reports whether b is a JWK Set with no keys.
func emptyKeySet(b []byte) bool {
	var set struct {
		Keys *[]json.RawMessage `json:"keys"`
	}
	return json.Unmarshal(b, &set) == nil && set.Keys != nil && len(*set.Keys) == 0
}

// download is the body at the fetcher's URL, or, when it has none, at the
// one the issuer's discovery document names. That one is kept while downloads
// from it work, and looked up again after one fails or isn't a key set.
func (f *KeyFetcher) download(ctx context.Context) ([]byte, error) {
	if f.source != nil {
		return f.source(ctx)
	}
	keysURL := f.url
	if keysURL == "" {
		if f.found == "" || f.lookUp {
			u, err := discoverKeysURL(ctx, f.client, f.issuer)
			if err != nil {
				return nil, fmt.Errorf("the discovery document of %s: %w", f.issuer, err)
			}
			if u != f.found {
				f.log.Info("observability-query: found "+f.keysName+" address in its discovery document", "url", u)
			}
			f.found, f.lookUp = u, false
		}
		keysURL = f.found
	}
	b, err := f.get(ctx, keysURL)
	f.lookUp = err != nil
	return b, err
}

// get is the body at keysURL, at most 1 MiB.
func (f *KeyFetcher) get(ctx context.Context, keysURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, keysURL, nil)
	if err != nil {
		return nil, errors.New("invalid keys URL")
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, redact(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxKeySetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the answer: %w", err)
	}
	if len(b) > maxKeySetBytes {
		return nil, errors.New("the answer is over 1 MiB")
	}
	return b, nil
}

// enter moves to state s, logging the move; staying put logs nothing.
func (f *KeyFetcher) enter(s fetchState, err error) {
	if s == f.state {
		return
	}
	f.state = s
	const kept = "; kept the last good keys"
	switch s {
	case fetchGood:
		f.log.Info("observability-query: downloading " + f.keysName + " again")
	case fetchFailed:
		f.log.Warn("observability-query: downloading "+f.keysName+" failed"+kept, "error", err)
	case fetchInvalid:
		f.log.Warn("observability-query: "+f.keysName+" hold no good key set"+kept, "error", err)
	case fetchUnwritable:
		f.log.Error("observability-query: writing "+f.file+" failed"+kept, "error", err)
	case fetchOff:
		f.log.Warn("observability-query: the module is off; " + f.file + " holds a key that verifies nothing, so the collector refuses every " + f.holds)
	}
}

// store makes keys the keys file, if there is one, and the keys in use, good
// as of at (a zero at keeps the last). The file is replaced only when the keys differ; changed says
// whether they did.
func (k *Keys) store(keys map[string]*rsa.PublicKey, at time.Time) (changed bool, err error) {
	if k.path == "" {
		k.set(keys, at)
		return false, nil
	}
	raw, err := encodeKeySet(keys)
	if err != nil {
		return false, fmt.Errorf("keys file: %w", err)
	}
	if cur, err := os.ReadFile(k.path); err != nil || !bytes.Equal(cur, raw) {
		if err := replaceFile(k.path, raw); err != nil {
			return false, fmt.Errorf("keys file: %w", err)
		}
		changed = true
	}
	k.set(keys, at)
	return changed, nil
}

// encodeKeySet is keys as a JWK Set, sorted by kid.
func encodeKeySet(keys map[string]*rsa.PublicKey) ([]byte, error) {
	type jwk struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		N   string `json:"n"`
		E   string `json:"e"`
	}
	set := struct {
		Keys []jwk `json:"keys"`
	}{}
	b64 := base64.RawURLEncoding.EncodeToString
	for _, kid := range slices.Sorted(maps.Keys(keys)) {
		k := keys[kid]
		set.Keys = append(set.Keys, jwk{
			Kty: "RSA", Kid: kid, Use: "sig", Alg: "RS256",
			N: b64(k.N.Bytes()), E: b64(big.NewInt(int64(k.E)).Bytes()),
		})
	}
	return json.Marshal(set)
}

// replaceFile replaces path with data, mode 0644, by renaming a synced file
// from the same folder over it, so a reader sees the old file or the new one.
func replaceFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
