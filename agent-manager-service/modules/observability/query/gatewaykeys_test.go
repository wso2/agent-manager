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
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// testGatewayKey is a key for gateway gw-1 of org org-id.
func testGatewayKey() GatewayKey {
	return GatewayKey{ID: uuid.NewString(), OrgID: "org-id", GatewayID: "gw-1"}
}

// verifyGatewayKey checks key against keys as the collector's port 4319
// does: ES256, the gateway issuer and audience, and not expired.
func verifyGatewayKey(key string, keys map[string]*ecdsa.PublicKey) (jwt.MapClaims, error) {
	c := jwt.MapClaims{}
	_, err := jwt.NewParser(jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.GatewayKeyIssuer),
		jwt.WithAudience(obsproto.GatewayKeyAudience), jwt.WithExpirationRequired()).
		ParseWithClaims(key, c, func(t *jwt.Token) (any, error) {
			kid, _ := t.Header["kid"].(string)
			pub, ok := keys[kid]
			if !ok {
				return nil, errors.New("unknown kid")
			}
			return pub, nil
		})
	return c, err
}

// signGateway signs k with s.
func signGateway(t *testing.T, s *Signer, k GatewayKey) string {
	t.Helper()
	key, err := s.SignGatewayKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// TestGatewayKeyVerifiesAtTheKeysURLAndNamesItsGateway: a gateway key
// verifies against the keys URL with the gateway issuer and audience, names
// its gateway, organization and ID, and is valid for 100 years.
func TestGatewayKeyVerifiesAtTheKeysURLAndNamesItsGateway(t *testing.T) {
	s, _ := newSigner(t)
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	k := testGatewayKey()
	key := signGateway(t, s, k)
	_, body := keysURL(t, s)
	claims, err := verifyGatewayKey(key, publicKeys(t, body))
	if err != nil {
		t.Fatalf("the gateway key doesn't verify against the keys URL: %v", err)
	}
	want := jwt.MapClaims{
		"iss": obsproto.GatewayKeyIssuer, "aud": obsproto.GatewayKeyAudience, "sub": "gw-1", "org_id": "org-id", "jti": k.ID,
		"iat": float64(now.Unix()), "nbf": float64(now.Unix()), "exp": float64(now.Add(100 * 365 * 24 * time.Hour).Unix()),
	}
	if !reflect.DeepEqual(claims, want) {
		t.Errorf("claims = %v\nwant     %v", claims, want)
	}
	parsed, _, err := jwt.NewParser().ParseUnverified(key, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header["kid"] != k.ID || parsed.Header["alg"] != "ES256" {
		t.Errorf("header = %v", parsed.Header)
	}
	if len(publicKeys(t, body)) != 2 {
		t.Errorf("keys URL = %s, want the signer's key and the gateway key", body)
	}
}

// TestEachPortRefusesTheOthersKeys: a gateway key fails the agent port's
// check and an agent key fails the gateway port's, though both verify
// against the same keys URL.
func TestEachPortRefusesTheOthersKeys(t *testing.T) {
	s, _ := newSigner(t)
	gatewayKey := signGateway(t, s, testGatewayKey())
	agentKey, err := s.SignAgentKey(testAgentKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, s)
	keys := publicKeys(t, body)
	if _, err := verifyAgentKey(gatewayKey, keys); !errors.Is(err, jwt.ErrTokenInvalidIssuer) {
		t.Errorf("a gateway key on the agent port: %v, want the issuer refused", err)
	}
	if _, err := verifyGatewayKey(agentKey, keys); !errors.Is(err, jwt.ErrTokenInvalidIssuer) && !errors.Is(err, jwt.ErrTokenInvalidAudience) {
		t.Errorf("an agent key on the gateway port: %v, want it refused", err)
	}
	if _, err := verifyAgentKey(agentKey, keys); err != nil {
		t.Errorf("an agent key on the agent port: %v", err)
	}
}

// TestCancelledGatewayKeysLeaveTheKeysURL: cancelling one key removes only
// it; cancelling a gateway's keys removes all of them and no other
// gateway's or organization's.
func TestCancelledGatewayKeysLeaveTheKeysURL(t *testing.T) {
	s, _ := newSigner(t)
	first, second := testGatewayKey(), testGatewayKey()
	otherGateway := GatewayKey{ID: uuid.NewString(), OrgID: "org-id", GatewayID: "gw-2"}
	otherOrg := GatewayKey{ID: uuid.NewString(), OrgID: "org-2", GatewayID: "gw-1"}
	keys := map[string]string{}
	for _, k := range []GatewayKey{first, second, otherGateway, otherOrg} {
		keys[k.ID] = signGateway(t, s, k)
	}
	verifies := func(id string) bool {
		_, body := keysURL(t, s)
		_, err := verifyGatewayKey(keys[id], publicKeys(t, body))
		return err == nil
	}

	for name, c := range map[string][3]string{
		"another gateway's key":      {"org-id", "gw-1", otherGateway.ID},
		"another organization's key": {"org-id", "gw-1", otherOrg.ID},
		"no such key":                {"org-id", "gw-1", uuid.NewString()},
		"a key ID that is no UUID":   {"org-id", "gw-1", "../" + first.ID},
	} {
		if n, err := s.CancelGatewayKeys(c[0], c[1], c[2]); err != nil || n != 0 {
			t.Errorf("cancel %s = %d, %v, want nothing to do", name, n, err)
		}
	}
	if n, err := s.CancelGatewayKeys("org-id", "gw-1", first.ID); err != nil || n != 1 {
		t.Fatalf("cancel one = %d, %v", n, err)
	}
	if verifies(first.ID) || !verifies(second.ID) {
		t.Error("cancelling one key didn't remove exactly it")
	}
	if n, err := s.CancelGatewayKeys("org-id", "gw-1", ""); err != nil || n != 1 {
		t.Fatalf("cancel the gateway's = %d, %v", n, err)
	}
	if verifies(second.ID) || !verifies(otherGateway.ID) || !verifies(otherOrg.ID) {
		t.Error("cancelling a gateway's keys didn't remove exactly its keys")
	}
	if n, err := s.CancelGatewayKeys("org-id", "gw-1", ""); err != nil || n != 0 {
		t.Errorf("cancelling again = %d, %v, want nothing to do", n, err)
	}
	if _, err := s.CancelGatewayKeys("", "gw-1", ""); err == nil {
		t.Error("a cancel with no organization was carried out")
	}
	if _, err := s.CancelGatewayKeys("org-id", "", ""); err == nil {
		t.Error("a cancel with no gateway was carried out")
	}
}

// TestAGatewayKeySignedTwiceKeepsTheFirst: a key.sign delivered again for an
// ID already signed is refused and leaves the first public half, so the key
// amp-api kept still verifies.
func TestAGatewayKeySignedTwiceKeepsTheFirst(t *testing.T) {
	s, _ := newSigner(t)
	k := testGatewayKey()
	first := signGateway(t, s, k)
	file := filepath.Join(s.gatewayDir, k.ID+".json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if key, err := s.SignGatewayKey(k); err == nil || key != "" {
		t.Errorf("signing %s again = %q, %v, want an error and no key", k.ID, key, err)
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(before) {
		t.Errorf("the public half changed: %v", err)
	}
	_, body := keysURL(t, s)
	if _, err := verifyGatewayKey(first, publicKeys(t, body)); err != nil {
		t.Errorf("the first key after a second sign: %v", err)
	}
}

// TestACancelWhoseKeyFileCannotBeReadFails: a cancel by key ID whose file
// can't be read returns an error, so it is tried again, and removes nothing.
func TestACancelWhoseKeyFileCannotBeReadFails(t *testing.T) {
	s, _ := newSigner(t)
	signGateway(t, s, testGatewayKey())
	id := uuid.NewString()
	unreadable := filepath.Join(s.gatewayDir, id+".json")
	if err := os.Mkdir(unreadable, 0o700); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CancelGatewayKeys("org-id", "gw-1", id); err == nil || n != 0 {
		t.Errorf("cancel = %d, %v, want an error and nothing removed", n, err)
	}
	if _, err := os.Stat(unreadable); err != nil {
		t.Errorf("the unreadable file was removed: %v", err)
	}
}

// TestACancelOfAGatewaysKeysRemovesTheReadableOnes: a key file that can't be
// read doesn't keep the gateway's other keys, and the cancel still fails so it
// is tried again.
func TestACancelOfAGatewaysKeysRemovesTheReadableOnes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file with no permissions")
	}
	s, _ := newSigner(t)
	k := testGatewayKey()
	signGateway(t, s, k)
	if err := os.WriteFile(filepath.Join(s.gatewayDir, uuid.NewString()+".json"), []byte("{}"), 0o000); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CancelGatewayKeys(k.OrgID, k.GatewayID, ""); err == nil || n != 1 {
		t.Errorf("cancel = %d, %v, want the readable key removed and an error", n, err)
	}
	if _, err := os.Stat(filepath.Join(s.gatewayDir, k.ID+".json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the readable key is still there: %v", err)
	}
}

// TestGatewayKeysOutliveARestart: a gateway key signed before a restart
// still verifies after it.
func TestGatewayKeysOutliveARestart(t *testing.T) {
	first, path := newSigner(t)
	key := signGateway(t, first, testGatewayKey())
	again, err := LoadSigner(path)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, again)
	if _, err := verifyGatewayKey(key, publicKeys(t, body)); err != nil {
		t.Errorf("a gateway key after a restart: %v", err)
	}
}

// TestGatewayKeyIDMustBeAUUID: an ID that isn't a UUID, which names the
// key's file, or a key with no organization or gateway, is refused and
// leaves no file.
func TestGatewayKeyIDMustBeAUUID(t *testing.T) {
	s, path := newSigner(t)
	for _, k := range []GatewayKey{
		{ID: "../../signing-key", OrgID: "org-id", GatewayID: "gw-1"},
		{ID: "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA", OrgID: "org-id", GatewayID: "gw-1"},
		{ID: uuid.NewString(), GatewayID: "gw-1"},
		{ID: uuid.NewString(), OrgID: "org-id"},
	} {
		if _, err := s.SignGatewayKey(k); err == nil {
			t.Errorf("%+v was signed", k)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("the signing folder holds %d files, want only the key", len(entries))
	}
}

// TestGatewayKeysAreHiddenWhileTheModuleIsOff: while the module is off the
// keys URL serves no gateway key either.
func TestGatewayKeysAreHiddenWhileTheModuleIsOff(t *testing.T) {
	s, _ := newSigner(t)
	module := newFakeModule()
	s.RefuseWhileOff(module)
	key := signGateway(t, s, testGatewayKey())
	module.turn(true)
	if _, body := keysURL(t, s); string(body) != `{"keys":[]}` {
		t.Errorf("keys URL while off = %s, want an empty set", body)
	}
	module.turn(false)
	_, body := keysURL(t, s)
	if _, err := verifyGatewayKey(key, publicKeys(t, body)); err != nil {
		t.Errorf("a gateway key once the module is on again: %v", err)
	}
}

// TestAStrayFileDoesNotStopTheKeysURL: a file in the gateway keys folder
// that isn't a public half is skipped.
func TestAStrayFileDoesNotStopTheKeysURL(t *testing.T) {
	s, _ := newSigner(t)
	key := signGateway(t, s, testGatewayKey())
	for name, body := range map[string]string{uuid.NewString() + ".json": "{", "notes.txt": "x", uuid.NewString() + ".json.tmp": "{}"} {
		if err := os.WriteFile(filepath.Join(s.gatewayDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, body := keysURL(t, s)
	if code != 200 {
		t.Fatalf("GET /keys = %d", code)
	}
	if _, err := verifyGatewayKey(key, publicKeys(t, body)); err != nil {
		t.Errorf("a gateway key beside stray files: %v", err)
	}
}

// privateEncodings are the ways a private key could be written down.
func privateEncodings(t *testing.T, key *ecdsa.PrivateKey) []string {
	t.Helper()
	raw, err := key.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	sec1, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{string(raw), hex.EncodeToString(raw), new(big.Int).SetBytes(raw).String()}
	for _, b := range [][]byte{raw, pkcs8, sec1} {
		out = append(out, base64.RawURLEncoding.EncodeToString(b), base64.StdEncoding.EncodeToString(b))
	}
	out = append(out, string(pem.EncodeToMemory(&pem.Block{Type: signingKeyPEM, Bytes: pkcs8})))
	return out
}

// TestGatewayKeyPrivateHalfIsKeptNowhere: once a gateway key is signed and
// returned, its private half is in no file of the signing folder, in no log
// line and in nothing returned to amp-api.
func TestGatewayKeyPrivateHalfIsKeptNowhere(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	signer, path := newSigner(t)
	var made []*ecdsa.PrivateKey
	signer.newKey = func() (*ecdsa.PrivateKey, error) {
		k, err := newP256Key()
		made = append(made, k)
		return k, err
	}
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	c.Handle(obsproto.KindKeySign, NewKeySigner(c, signer, c.log).Sign)
	run(t, c)
	key := signedOver(t, f, f.accepted(t), pair, gatewaySign(uuid.NewString(), pair))
	if len(made) != 1 {
		t.Fatalf("made %d key pairs, want one", len(made))
	}

	var stored strings.Builder
	err = filepath.WalkDir(filepath.Dir(path), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		stored.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range privateEncodings(t, made[0]) {
		for where, text := range map[string]string{"the signing folder": stored.String(), "the log": logs.String(), "the returned key": key} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds the gateway key's private half", where)
			}
		}
	}
	for _, part := range strings.Split(key, ".") {
		if strings.Contains(logs.String(), part) {
			t.Errorf("a part of the gateway key is logged:\n%s", logs.String())
		}
	}
}
