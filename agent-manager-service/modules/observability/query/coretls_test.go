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
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// selfSignedServer serves 200 with a self-signed certificate for localhost,
// as amp-api makes its internal one.
func selfSignedServer(t *testing.T) *httptest.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{"test"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// reaches reports whether c connects to url.
func reaches(t *testing.T, c *http.Client, url string) error {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

// client is an HTTP client that checks certificates as CoreTLS says for the server at url.
func client(t *testing.T, url string, skipVerify bool) *http.Client {
	t.Helper()
	cfg, err := CoreTLS("wss"+strings.TrimPrefix(url, "https")+"/connect", skipVerify)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
}

func TestCoreTLSRefusesASelfSignedCertificateByDefault(t *testing.T) {
	srv := selfSignedServer(t)
	var unknown x509.UnknownAuthorityError
	if err := reaches(t, client(t, srv.URL, false), srv.URL); !errors.As(err, &unknown) {
		t.Errorf("a self-signed certificate = %v, want an unknown authority", err)
	}
}

func TestCoreTLSSkipsTheCheckOnlyWhenTold(t *testing.T) {
	srv := selfSignedServer(t)
	if err := reaches(t, client(t, srv.URL, true), srv.URL); err != nil {
		t.Errorf("a self-signed certificate with the check skipped: %v", err)
	}
}

func TestCoreTLSRefusals(t *testing.T) {
	for name, url := range map[string]string{
		"ws":       "ws://amp-api:9243/api/internal/v1/ws/observability/connect",
		"https":    "https://amp-api:9243/api/internal/v1/ws/observability/connect",
		"no host":  "wss:///connect",
		"a login":  "wss://u:p@amp-api:9243/",
		"a query":  "wss://amp-api:9243/connect?credential=x",
		"a hash":   "wss://amp-api:9243/connect#x",
		"garbage":  "://",
		"no value": "",
	} {
		for _, skip := range []bool{false, true} {
			if _, err := CoreTLS(url, skip); err == nil {
				t.Errorf("%s (skip %v): accepted", name, skip)
			}
		}
	}
}
