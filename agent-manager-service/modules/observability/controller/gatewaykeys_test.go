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
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io/fs"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/planedb"
)

// A gateway's organization and ID, another gateway of it, and another organization, as amp-api names them.
const (
	gwOrg      = "0a000000-0000-4000-8000-000000000000"
	gwOne      = "0b000000-0000-4000-8000-000000000001"
	gwTwo      = "0b000000-0000-4000-8000-000000000002"
	gwOtherOrg = "0c000000-0000-4000-8000-000000000000"
)

// testGatewayKey is a key for gateway gwOne of gwOrg.
func testGatewayKey() GatewayKey {
	return GatewayKey{ID: uuid.NewString(), OrgID: gwOrg, GatewayID: gwOne}
}

// verifyGatewayKey checks key against keys as the collector's port 4319
// does: ES256, the gateway issuer and audience, and not expired.
func verifyGatewayKey(key string, keys map[string]*ecdsa.PublicKey) (jwt.MapClaims, error) {
	c := jwt.MapClaims{}
	_, err := jwt.NewParser(jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.KeyIssuer),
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
	key, err := s.SignGatewayKey(context.Background(), k)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// verifiesAtKeysURL reports whether s's keys URL verifies key as a gateway key.
func verifiesAtKeysURL(t *testing.T, s *Signer, key string) bool {
	t.Helper()
	_, body := keysURL(t, s)
	_, err := verifyGatewayKey(key, publicKeys(t, body))
	return err == nil
}

// storedGatewayKeys is how many public halves db holds.
func storedGatewayKeys(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table(gatewayKeysTable).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// TestGatewayKeyVerifiesAtTheKeysURLAndNamesItsGateway: a gateway key
// verifies against the keys URL with the gateway issuer and audience, names
// its gateway, organization and ID, and is valid for 100 years.
func TestGatewayKeyVerifiesAtTheKeysURLAndNamesItsGateway(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		s, _ := newSignerOn(t, db)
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
			"iss": obsproto.KeyIssuer, "aud": obsproto.GatewayKeyAudience, "sub": gwOne, "org_id": gwOrg, "jti": k.ID,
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
	})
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
	if _, err := verifyAgentKey(gatewayKey, keys); !errors.Is(err, jwt.ErrTokenInvalidAudience) {
		t.Errorf("a gateway key on the agent port: %v, want the audience refused", err)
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
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		s, _ := newSignerOn(t, db)
		first, second := testGatewayKey(), testGatewayKey()
		otherGateway := GatewayKey{ID: uuid.NewString(), OrgID: gwOrg, GatewayID: gwTwo}
		otherOrg := GatewayKey{ID: uuid.NewString(), OrgID: gwOtherOrg, GatewayID: gwOne}
		keys := map[string]string{}
		for _, k := range []GatewayKey{first, second, otherGateway, otherOrg} {
			keys[k.ID] = signGateway(t, s, k)
		}
		verifies := func(id string) bool { return verifiesAtKeysURL(t, s, keys[id]) }

		for name, c := range map[string][3]string{
			"another gateway's key":        {gwOrg, gwOne, otherGateway.ID},
			"another organization's key":   {gwOrg, gwOne, otherOrg.ID},
			"no such key":                  {gwOrg, gwOne, uuid.NewString()},
			"a key ID that is no UUID":     {gwOrg, gwOne, "../" + first.ID},
			"an organization that is none": {"org-id", gwOne, first.ID},
			"a gateway that is none":       {gwOrg, "gw-1", ""},
		} {
			if n, err := s.CancelGatewayKeys(ctx, c[0], c[1], c[2]); err != nil || n != 0 {
				t.Errorf("cancel %s = %d, %v, want nothing to do", name, n, err)
			}
		}
		if n, err := s.CancelGatewayKeys(ctx, gwOrg, gwOne, first.ID); err != nil || n != 1 {
			t.Fatalf("cancel one = %d, %v", n, err)
		}
		if verifies(first.ID) || !verifies(second.ID) {
			t.Error("cancelling one key didn't remove exactly it")
		}
		if n, err := s.CancelGatewayKeys(ctx, gwOrg, gwOne, ""); err != nil || n != 1 {
			t.Fatalf("cancel the gateway's = %d, %v", n, err)
		}
		if verifies(second.ID) || !verifies(otherGateway.ID) || !verifies(otherOrg.ID) {
			t.Error("cancelling a gateway's keys didn't remove exactly its keys")
		}
		if n, err := s.CancelGatewayKeys(ctx, gwOrg, gwOne, ""); err != nil || n != 0 {
			t.Errorf("cancelling again = %d, %v, want nothing to do", n, err)
		}
		if _, err := s.CancelGatewayKeys(ctx, "", gwOne, ""); err == nil {
			t.Error("a cancel with no organization was carried out")
		}
		if _, err := s.CancelGatewayKeys(ctx, gwOrg, "", otherGateway.ID); err == nil {
			t.Error("a cancel of a key with no gateway was carried out")
		}
		if n, err := s.CancelGatewayKeys(ctx, gwOrg, "", ""); err != nil || n != 1 {
			t.Fatalf("cancel the organization's = %d, %v", n, err)
		}
		if verifies(otherGateway.ID) || !verifies(otherOrg.ID) {
			t.Error("cancelling an organization's keys didn't remove exactly its keys")
		}
	})
}

// TestGatewayKeyOrganizationAndGatewayMatchInAnyCase: a key signed for an
// organization and gateway in capitals is cancelled by their lowercase IDs,
// on either database.
func TestGatewayKeyOrganizationAndGatewayMatchInAnyCase(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		s, _ := newSignerOn(t, db)
		k := GatewayKey{ID: uuid.NewString(), OrgID: strings.ToUpper(gwOrg), GatewayID: strings.ToUpper(gwOne)}
		key := signGateway(t, s, k)
		if n, err := s.CancelGatewayKeys(context.Background(), gwOrg, gwOne, ""); err != nil || n != 1 {
			t.Fatalf("cancel = %d, %v, want the key removed", n, err)
		}
		if verifiesAtKeysURL(t, s, key) {
			t.Error("a cancelled gateway key still verifies")
		}
	})
}

// TestAGatewayKeySignedTwiceKeepsTheFirst: a key.sign delivered again for an
// ID already signed is refused and leaves the first public half, so the key
// amp-api kept still verifies.
func TestAGatewayKeySignedTwiceKeepsTheFirst(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		s, _ := newSignerOn(t, db)
		k := testGatewayKey()
		first := signGateway(t, s, k)
		stored := func() string {
			var row gatewayKeyRow
			if err := db.Where("id = ?", k.ID).Take(&row).Error; err != nil {
				t.Fatal(err)
			}
			return row.PublicKey
		}
		before := stored()
		if key, err := s.SignGatewayKey(context.Background(), k); err == nil || key != "" {
			t.Errorf("signing %s again = %q, %v, want an error and no key", k.ID, key, err)
		}
		if stored() != before {
			t.Error("the public half changed")
		}
		if !verifiesAtKeysURL(t, s, first) {
			t.Error("the first key doesn't verify after a second sign")
		}
	})
}

// TestGatewayKeysOutliveARestart: a gateway key signed before a restart
// still verifies after it.
func TestGatewayKeysOutliveARestart(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		first, path := newSignerOn(t, db)
		key := signGateway(t, first, testGatewayKey())
		again, err := LoadSigner(path, db)
		if err != nil {
			t.Fatal(err)
		}
		if !verifiesAtKeysURL(t, again, key) {
			t.Error("a gateway key doesn't verify after a restart")
		}
	})
}

// TestTwoSignersShareGatewayKeys: two copies of observability-controller on one
// database, with the same signing key, serve the keys either signed, see a
// cancel made on the other, and refuse an ID the other signed.
func TestTwoSignersShareGatewayKeys(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		a, path := newSignerOn(t, db)
		b, err := LoadSigner(path, db)
		if err != nil {
			t.Fatal(err)
		}
		k := testGatewayKey()
		key := signGateway(t, a, k)
		if !verifiesAtKeysURL(t, b, key) {
			t.Fatal("a key signed on one copy doesn't verify at the other's keys URL")
		}
		if again, err := b.SignGatewayKey(ctx, k); err == nil || again != "" {
			t.Errorf("the other copy signed %s again = %q, %v, want an error and no key", k.ID, again, err)
		}
		if n, err := b.CancelGatewayKeys(ctx, gwOrg, gwOne, k.ID); err != nil || n != 1 {
			t.Fatalf("cancel on the other copy = %d, %v", n, err)
		}
		if verifiesAtKeysURL(t, a, key) || verifiesAtKeysURL(t, b, key) {
			t.Error("a key cancelled on one copy still verifies")
		}
	})
}

// TestGatewayKeyNeedsUUIDs: a key whose ID isn't a UUID in its canonical
// form, or whose organization or gateway isn't a UUID or is missing, is
// refused and stores nothing.
func TestGatewayKeyNeedsUUIDs(t *testing.T) {
	s, _ := newSigner(t)
	for _, k := range []GatewayKey{
		{ID: "../../signing-key", OrgID: gwOrg, GatewayID: gwOne},
		{ID: "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA", OrgID: gwOrg, GatewayID: gwOne},
		{ID: uuid.NewString(), GatewayID: gwOne},
		{ID: uuid.NewString(), OrgID: gwOrg},
		{ID: uuid.NewString(), OrgID: "org-id", GatewayID: gwOne},
		{ID: uuid.NewString(), OrgID: gwOrg, GatewayID: "gw-1"},
	} {
		if _, err := s.SignGatewayKey(context.Background(), k); err == nil {
			t.Errorf("%+v was signed", k)
		}
	}
	if n := storedGatewayKeys(t, s.db); n != 0 {
		t.Errorf("the database holds %d gateway keys, want none", n)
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
	if !verifiesAtKeysURL(t, s, key) {
		t.Error("a gateway key doesn't verify once the module is on again")
	}
}

// TestKeysURLServesTheSigningKeyWhileGatewayKeysCannotBeRead: while the
// database can't be read, the keys URL serves the signing key alone, so
// agents' keys still verify, and KeySet returns the error.
func TestKeysURLServesTheSigningKeyWhileGatewayKeysCannotBeRead(t *testing.T) {
	s, _ := newSigner(t)
	gatewayKey := signGateway(t, s, testGatewayKey())
	agentKey, err := s.SignAgentKey(testAgentKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	planedb.Close(s.db)
	if _, err := s.KeySet(context.Background()); err == nil {
		t.Error("KeySet with the database closed returned no error")
	}
	code, body := keysURL(t, s)
	if code != 200 {
		t.Fatalf("GET /keys = %d, want 200", code)
	}
	keys := publicKeys(t, body)
	if len(keys) != 1 {
		t.Errorf("keys URL = %s, want the signing key alone", body)
	}
	if _, err := verifyAgentKey(agentKey, keys); err != nil {
		t.Errorf("an agent key while the database is down: %v", err)
	}
	if _, err := verifyGatewayKey(gatewayKey, keys); err == nil {
		t.Error("a gateway key verified with no gateway key served")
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
// returned, its private half is in no file of the signing folder or of the
// plane's database, in no log line and in nothing returned to amp-api.
func TestGatewayKeyPrivateHalfIsKeptNowhere(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	dbDir := t.TempDir()
	db, err := planedb.Open(context.Background(), planedb.Config{File: filepath.Join(dbDir, "observability.db")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { planedb.Close(db) })
	signer, path := newSignerOn(t, db)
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
	if storedGatewayKeys(t, db) != 1 {
		t.Fatal("the public half was not stored")
	}

	var stored strings.Builder
	for _, dir := range []string{filepath.Dir(path), dbDir} {
		err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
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
	}
	for _, secret := range privateEncodings(t, made[0]) {
		for where, text := range map[string]string{"the signing folder or database": stored.String(), "the log": logs.String(), "the returned key": key} {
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
