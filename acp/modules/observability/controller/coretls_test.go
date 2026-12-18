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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// selfSignedServer serves 200 with a self-signed certificate for localhost,
// as acp-api makes its internal one.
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
		"ws":       "ws://acp-api:9243/api/internal/v1/ws/observability/connect",
		"https":    "https://acp-api:9243/api/internal/v1/ws/observability/connect",
		"no host":  "wss:///connect",
		"a login":  "wss://u:p@acp-api:9243/",
		"a query":  "wss://acp-api:9243/connect?credential=x",
		"a hash":   "wss://acp-api:9243/connect#x",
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

// newCA makes a CA certificate and its key.
func newCA(t *testing.T, name string) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return ca, key
}

// caFolder is a folder holding ca's PEM file, as OBSERVABILITY_CORE_CA_DIR names one.
func caFolder(t *testing.T, ca *x509.Certificate) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The plane's Compose folder adds OBSERVABILITY_CORE_CA_DIR to SSL_CERT_DIR. Go reads that variable once per process
// and only on Linux, so each check runs in a new copy of the test binary.
func TestCoreTLSTrustsACAInTheCertFolder(t *testing.T) {
	if url := os.Getenv("CONTROLLER_CA_TEST_URL"); url != "" {
		err := reaches(t, client(t, url, false), url)
		if want := os.Getenv("CONTROLLER_CA_TEST_WANT"); (want == "trusted") != (err == nil) {
			t.Fatalf("want %s, got %v", want, err)
		}
		return
	}
	if runtime.GOOS != "linux" {
		t.Skip("Go reads SSL_CERT_DIR only on Linux")
	}
	ca, caKey := newCA(t, "test company CA")
	other, _ := newCA(t, "another CA")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "acp-api"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	for want, dir := range map[string]string{"trusted": caFolder(t, ca), "refused": caFolder(t, other)} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCoreTLSTrustsACAInTheCertFolder$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), "SSL_CERT_DIR=/etc/ssl/certs:"+dir, "CONTROLLER_CA_TEST_URL="+srv.URL, "CONTROLLER_CA_TEST_WANT="+want)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestCoreTLSTrustsACAInTheCertFolder") {
			t.Errorf("with the folder of the CA that is %s: %v\n%s", want, err, out)
		}
	}
}
