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
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
)

// gatewayKeyFetcher downloads the gateway keys through s into the file at
// path, or a new file when path is empty.
func gatewayKeyFetcher(t *testing.T, s *Session, path string) (*KeyFetcher, string, *lockedBuffer) {
	t.Helper()
	if path == "" {
		path = filepath.Join(t.TempDir(), "gateway-jwks.json")
	}
	log, logs := jsonLog()
	f, err := newGatewayKeyFetcher(s, path, log)
	if err != nil {
		t.Fatal(err)
	}
	return f, path, logs
}

// fileHolds reports whether the keys file at path names kid.
func fileHolds(path, kid string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(b), `"kid":"`+kid+`"`)
}

// TestGatewayKeysFileVerifiesNothingBeforeTheFirstDownload: with no file and
// no heartbeat yet, the file is written at once with a key that verifies
// nothing, so the collector can start.
func TestGatewayKeysFileVerifiesNothingBeforeTheFirstDownload(t *testing.T) {
	_, s, _ := newFakeCore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log, _ := jsonLog()
	path := filepath.Join(t.TempDir(), "gateway-jwks.json")
	if _, err := StartGatewayKeys(ctx, s, path, log); err != nil {
		t.Fatal(err)
	}
	if !fileHolds(path, noGatewayKeysKid) {
		t.Fatalf("gateway keys file = %s, want only the key that verifies nothing", readFile(t, path))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want 0644", info.Mode().Perm())
	}
}

// TestGatewayKeysAreDownloadedWithTheWorkloadToken: once the session has a
// token, the gateway keys amp-api serves replace the file, and an empty set
// puts the key that verifies nothing back.
func TestGatewayKeysAreDownloadedWithTheWorkloadToken(t *testing.T) {
	f, s, _ := newFakeCore(t)
	signer := querytest.NewSigner(t, "gw-1")
	f.gatewayKeys = querytest.KeySet(t, signer)
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	kf, path, logs := gatewayKeyFetcher(t, s, "")
	kf.Fetch(context.Background())
	if !verifies(t, kf.keys, signer) || !fileHolds(path, "gw-1") {
		t.Fatalf("gateway keys file = %s, want gateway key gw-1", readFile(t, path))
	}
	if !strings.Contains(logs.String(), "wrote the gateway keys' public keys to the gateway keys file") {
		t.Errorf("logs = %s, want the write named", logs.String())
	}
	f.mu.Lock()
	auth := f.auth[len(f.auth)-1]
	f.mu.Unlock()
	if auth != "Bearer workload-token" {
		t.Errorf("Authorization = %q, want the workload token", auth)
	}

	f.mu.Lock()
	f.gatewayKeys = []byte(`{"keys":[]}`)
	f.mu.Unlock()
	kf.Fetch(context.Background())
	if !fileHolds(path, noGatewayKeysKid) {
		t.Errorf("gateway keys file = %s, want only the key that verifies nothing", readFile(t, path))
	}
	if verifies(t, kf.keys, signer) {
		t.Error("a gateway key no longer served still verifies")
	}
}

// TestGatewayKeysKeepTheLastGoodOnes: a file from before is used until a
// download succeeds, and a failed or bad download leaves it as it was.
func TestGatewayKeysKeepTheLastGoodOnes(t *testing.T) {
	f, s, _ := newFakeCore(t)
	signer := querytest.NewSigner(t, "gw-1")
	path := filepath.Join(t.TempDir(), "gateway-jwks.json")
	querytest.WriteKeySet(t, path, signer)
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	kf, _, logs := gatewayKeyFetcher(t, s, path)
	for _, answer := range []struct {
		status int
		body   string
	}{{http.StatusInternalServerError, `{"keys":[]}`}, {http.StatusOK, `{"keys":[{"kty":"RSA","kid":"weak"}]}`}, {http.StatusOK, `not json`}} {
		f.mu.Lock()
		f.callStatus, f.gatewayKeys = answer.status, []byte(answer.body)
		f.mu.Unlock()
		kf.Fetch(context.Background())
		if !verifies(t, kf.keys, signer) || !fileHolds(path, "gw-1") {
			t.Errorf("after %d %s: gateway keys file = %s, want the last good keys kept", answer.status, answer.body, readFile(t, path))
		}
	}
	for _, want := range []string{"downloading the gateway keys' public keys failed; kept the last good keys", "the core answered gateway-keys with 500", "the gateway keys' public keys hold no good key set"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs = %s, want %q", logs.String(), want)
		}
	}
}

// TestGatewayKeysVerifyNothingWhileTheModuleIsOff: with the module off the
// file holds the off key, and the served keys come back once it is on.
func TestGatewayKeysVerifyNothingWhileTheModuleIsOff(t *testing.T) {
	f, s, _ := newFakeCore(t)
	signer := querytest.NewSigner(t, "gw-1")
	f.gatewayKeys = querytest.KeySet(t, signer)
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	kf, path, _ := gatewayKeyFetcher(t, s, "")
	s.mu.Lock()
	s.setOff(true)
	s.mu.Unlock()
	kf.Fetch(context.Background())
	if !fileHolds(path, offKid) || verifies(t, kf.keys, signer) {
		t.Errorf("gateway keys file = %s, want only the off key", readFile(t, path))
	}
	s.mu.Lock()
	s.setOff(false)
	s.mu.Unlock()
	kf.Fetch(context.Background())
	if !verifies(t, kf.keys, signer) {
		t.Errorf("gateway keys file = %s, want gw-1 back", readFile(t, path))
	}
}

// TestGatewayKeysWaitForAHeartbeat: with no token yet nothing is downloaded,
// and Run polls again soon rather than after its interval.
func TestGatewayKeysWaitForAHeartbeat(t *testing.T) {
	f, s, _ := newFakeCore(t)
	signer := querytest.NewSigner(t, "gw-1")
	f.gatewayKeys = querytest.KeySet(t, signer)
	kf, path, _ := gatewayKeyFetcher(t, s, "")
	kf.Fetch(context.Background())
	if !kf.waiting || !fileHolds(path, noGatewayKeysKid) {
		t.Fatalf("waiting = %v, file = %s; want waiting with the key that verifies nothing", kf.waiting, readFile(t, path))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go kf.Run(ctx)
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return verifies(t, kf.keys, signer) }, "gateway key gw-1 after the heartbeat")
}

// TestAGatewayKeysRefusalStandsTheSessionBy: a 401 drops the token, so the
// next download waits for a heartbeat, and the keys are kept.
func TestAGatewayKeysRefusalStandsTheSessionBy(t *testing.T) {
	f, s, _ := newFakeCore(t)
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.set(http.StatusOK, http.StatusUnauthorized)
	if _, err := s.Get(context.Background(), obsproto.EndpointGatewayKeys, maxKeySetBytes); !errors.Is(err, errStandBy) {
		t.Fatalf("Get = %v, want standing by", err)
	}
	if s.ready() {
		t.Error("the session kept its token after a 401")
	}
}

// TestSessionGetRefusesAnAnswerOverItsLimit: a body longer than the limit is
// an error, not a cut-short answer.
func TestSessionGetRefusesAnAnswerOverItsLimit(t *testing.T) {
	f, s, _ := newFakeCore(t)
	f.gatewayKeys = []byte(`{"keys":[` + strings.Repeat(" ", 64) + `]}`)
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), obsproto.EndpointGatewayKeys, 16); err == nil {
		t.Fatal("an answer over the limit was read")
	}
	b, err := s.Get(context.Background(), obsproto.EndpointGatewayKeys, 1024)
	if err != nil || !emptyKeySet(b) {
		t.Fatalf("Get = %s, %v; want the empty key set", b, err)
	}
}
