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

// Package kvv2 stores AMP credentials in a KV v2 secrets engine reached over
// the Vault HTTP API. OpenBao and HashiCorp Vault serve the same API for
// everything it uses (KV v2, token self-service, AppRole and capabilities), so
// both providers are this vault under a different Flavor.
package kvv2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/vault"
)

const (
	requestTimeout = 3 * time.Second
	// MaxValueBytes bounds a stored value so that its read response, which carries it base64-encoded with KV
	// metadata, always fits maxResponseBytes: a larger value could be written and then never read back.
	MaxValueBytes    = 3 << 20
	maxResponseBytes = (MaxValueBytes+2)/3*4 + 64<<10
	// namespaceHeader selects a Vault Enterprise or HCP Vault namespace.
	namespaceHeader = "X-Vault-Namespace"
)

var (
	mountName     = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	authMountName = regexp.MustCompile(`^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$`)
)

// Flavor is one server product the vault talks to. It sets the provider name
// recorded in secrets.provider, the name used in errors and logs, and the
// prefix of the settings the provider reads.
type Flavor struct {
	// Provider is the vault.Register name, at most vault.MaxProviderNameLen characters.
	Provider string
	// Product names the server in errors and logs.
	Product string
	// EnvPrefix starts every setting the provider reads, as in OPENBAO_ADDR.
	EnvPrefix string
	// PolicyFile is the policy the token needs, named in permission errors.
	PolicyFile string
	// Namespaces makes the provider read <EnvPrefix>_NAMESPACE.
	Namespaces bool
}

var (
	// OpenBao is a standalone OpenBao server.
	OpenBao = Flavor{Provider: "openbao", Product: "OpenBao", EnvPrefix: "OPENBAO", PolicyFile: "vault/openbao/policy.hcl", Namespaces: false}
	// HashiCorpVault is a HashiCorp Vault server, self-managed or HCP Vault Dedicated.
	HashiCorpVault = Flavor{Provider: "hcvault", Product: "HashiCorp Vault", EnvPrefix: "HCVAULT", PolicyFile: "vault/hashicorp/policy.hcl", Namespaces: true}
)

// key returns the flavor's setting with suffix, such as OPENBAO_ADDR.
func (f Flavor) key(suffix string) string { return f.EnvPrefix + "_" + suffix }

// Keys lists the settings the flavor's provider reads.
func (f Flavor) Keys() []string {
	keys := []string{
		f.key("ADDR"), f.key("AUTH_METHOD"), f.key("TOKEN"), f.key("APPROLE_MOUNT"),
		f.key("APPROLE_ROLE_ID"), f.key("APPROLE_SECRET_ID_FILE"), f.key("KV_MOUNT"), f.key("ALLOW_INSECURE_HTTP"),
	}
	if f.Namespaces {
		keys = append(keys, f.key("NAMESPACE"))
	}
	return keys
}

// Register registers the flavor's settings and its vault provider, built from
// those settings. Call it from the provider package's init.
func Register(f Flavor) {
	config.RegisterKeys(f.Keys()...)
	vault.Register(f.Provider, func(vault.Config) (vault.Vault, error) {
		return FromConfig(f)
	})
}

// FromConfig builds the flavor's vault from its settings.
func FromConfig(f Flavor) (*Vault, error) {
	var opts []Option
	if raw := strings.TrimSpace(config.Value(f.key("ALLOW_INSECURE_HTTP"))); raw != "" {
		allow, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, errors.New(f.key("ALLOW_INSECURE_HTTP") + " must be true or false")
		}
		if allow {
			opts = append(opts, AllowInsecureHTTP())
		}
	}
	if f.Namespaces {
		if ns := strings.TrimSpace(config.Value(f.key("NAMESPACE"))); ns != "" {
			opts = append(opts, Namespace(ns))
		}
	}
	auth, err := authFromConfig(f)
	if err != nil {
		return nil, err
	}
	return New(f, config.Value(f.key("ADDR")), auth, config.Value(f.key("KV_MOUNT")), opts...)
}

// authFromConfig builds the Auth <prefix>_AUTH_METHOD selects. Settings for the
// method not selected must be empty, so a half-switched configuration fails at
// startup rather than silently using the other method.
func authFromConfig(f Flavor) (Auth, error) {
	method := strings.ToLower(strings.TrimSpace(config.Value(f.key("AUTH_METHOD"))))
	appRoleSet := strings.TrimSpace(config.Value(f.key("APPROLE_ROLE_ID"))) != "" ||
		strings.TrimSpace(config.Value(f.key("APPROLE_SECRET_ID_FILE"))) != ""
	switch method {
	case "", AuthToken:
		if appRoleSet {
			return nil, fmt.Errorf("%s_APPROLE_* settings need %s=approle", f.EnvPrefix, f.key("AUTH_METHOD"))
		}
		return StaticToken(f, config.Value(f.key("TOKEN")))
	case AuthAppRole:
		if strings.TrimSpace(config.Value(f.key("TOKEN"))) != "" {
			return nil, fmt.Errorf("%s must be empty with %s=approle", f.key("TOKEN"), f.key("AUTH_METHOD"))
		}
		return AppRole(f, AppRoleConfig{
			Mount:        config.Value(f.key("APPROLE_MOUNT")),
			RoleID:       config.Value(f.key("APPROLE_ROLE_ID")),
			SecretIDFile: config.Value(f.key("APPROLE_SECRET_ID_FILE")),
		})
	default:
		return nil, errors.New(f.key("AUTH_METHOD") + " must be token or approle")
	}
}

// Option adjusts how New validates its configuration.
type Option func(*options)

type options struct {
	allowInsecureHTTP bool
	namespace         string
}

// AllowInsecureHTTP lets New accept a plain http:// origin on a non-loopback
// host, which sends the token unencrypted. It is for disposable development
// and test servers only, such as a dev server on a Docker bridge address.
func AllowInsecureHTTP() Option { return func(o *options) { o.allowInsecureHTTP = true } }

// Namespace sends every request, logins included, to the namespace ns, as
// Vault Enterprise and HCP Vault Dedicated need. Paths stay relative to it.
func Namespace(ns string) Option { return func(o *options) { o.namespace = ns } }

// isLoopback reports whether host is localhost or a loopback IP address.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Vault uses a separate KV path for each write, so a failed SQL transaction
// cannot overwrite the value referenced by a committed row.
type Vault struct {
	flavor    Flavor
	base      string // the server origin followed by /v1
	mount     string
	namespace string
	auth      Auth
	client    *http.Client
}

var _ vault.ReferenceVault = (*Vault)(nil)

// New returns a vault for the flavor's server at address. It accepts https://
// origins, and http:// only on a loopback host unless AllowInsecureHTTP is given.
func New(f Flavor, address string, auth Auth, mount string, opts ...Option) (*Vault, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New(f.key("ADDR") + " must be an HTTP or HTTPS origin")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) && !o.allowInsecureHTTP {
		return nil, fmt.Errorf("%s must use HTTPS unless it is a loopback address; set %s=true only for a disposable development or test server", f.key("ADDR"), f.key("ALLOW_INSECURE_HTTP"))
	}
	if auth == nil {
		return nil, errors.New(f.Product + " vault needs an auth method")
	}
	mount = strings.TrimSpace(mount)
	if mount == "" {
		mount = "secret"
	}
	if !mountName.MatchString(mount) {
		return nil, errors.New(f.key("KV_MOUNT") + " must be a single KV v2 mount name")
	}
	namespace := strings.Trim(strings.TrimSpace(o.namespace), "/")
	if o.namespace != "" && !validNamespace(namespace) {
		return nil, errors.New(f.key("NAMESPACE") + " must be a namespace path such as admin or admin/team")
	}
	return &Vault{
		flavor:    f,
		base:      strings.TrimRight(u.String(), "/") + "/v1",
		mount:     mount,
		namespace: namespace,
		auth:      auth.forClient(),
		client:    &http.Client{Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// validNamespace checks path components and HTTP header characters independently of auth mount names.
func validNamespace(path string) bool {
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || part == "." || part == ".." || strings.ContainsFunc(part, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		}) {
			return false
		}
	}
	return true
}

func (v *Vault) Provider() string { return v.flavor.Provider }

func (v *Vault) scope(ref vault.Ref) (string, error) {
	org, err := uuid.Parse(ref.OrgID)
	if err != nil || org == uuid.Nil || ref.SecretID == uuid.Nil {
		return "", errors.New(v.flavor.Product + " secret needs an organization and secret ID")
	}
	return "amp/" + org.String() + "/" + ref.SecretID.String() + "/", nil
}

func (v *Vault) checkReference(ref vault.Ref, path string) error {
	prefix, err := v.scope(ref)
	if err != nil {
		return err
	}
	suffix, ok := strings.CutPrefix(path, prefix)
	operation, err := uuid.Parse(suffix)
	if !ok || err != nil || operation == uuid.Nil || operation.String() != suffix {
		return errors.New(v.flavor.Product + " reference does not match the secret")
	}
	return nil
}

type secretData struct {
	Value []byte `json:"value"`
}

type writeRequest struct {
	Options casOptions `json:"options"`
	Data    secretData `json:"data"`
}

type casOptions struct {
	Version int `json:"cas"`
}

type readResponse struct {
	Data struct {
		Data secretData `json:"data"`
		// Metadata is what KV v2 adds to a read; KV v1 returns the stored map alone.
		Metadata *struct {
			Version int `json:"version"`
		} `json:"metadata"`
	} `json:"data"`
}

func (v *Vault) Reserve(ref vault.Ref) (string, error) {
	prefix, err := v.scope(ref)
	if err != nil {
		return "", err
	}
	if ref.OperationID == uuid.Nil {
		return "", errors.New(v.flavor.Product + " write needs an operation ID")
	}
	return prefix + ref.OperationID.String(), nil
}

// createVersion verifies the server committed the first version at this reserved path.
func (v *Vault) createVersion(ctx context.Context, path string, body writeRequest) error {
	var result struct {
		Data struct {
			Version int `json:"version"`
		} `json:"data"`
	}
	if err := v.request(ctx, http.MethodPost, "/data/"+path, body, &result); err != nil {
		return err
	}
	if result.Data.Version != 1 {
		return errors.New("KV v2 did not confirm creation of version 1")
	}
	return nil
}

// Abandon leaves a KV metadata tombstone. CAS=0 on Seal can no longer
// recreate a value even if its original HTTP request reached the server late.
func (v *Vault) Abandon(ctx context.Context, ref vault.Ref, path string) error {
	if err := v.checkReference(ref, path); err != nil {
		return err
	}
	// If this path was never written, win the CAS with a nonsecret placeholder.
	// If the writer won first, destroy its version instead. Writing to an
	// existing path needs the update capability, which the API's policy does
	// not grant, so the server answers 403 rather than a CAS 400 there. A denial alone does
	// not prove that a version exists. Destroy on an absent key may succeed.
	marker := writeRequest{Options: casOptions{Version: 0}, Data: secretData{Value: nil}}
	err := v.createVersion(ctx, path, marker)
	var status requestError
	if err != nil && (!errors.As(err, &status) || (status.code != http.StatusBadRequest && status.code != http.StatusForbidden)) {
		return err
	}
	if err != nil {
		var existing readResponse
		readErr := v.request(ctx, http.MethodGet, "/data/"+path, nil, &existing)
		if readErr != nil {
			if !errors.As(readErr, &status) || status.version != 1 {
				return fmt.Errorf("verify reserved version after marker conflict: %w", readErr)
			}
			if status.destroyed {
				return nil
			}
			// Soft deletion leaves version metadata and still requires permanent destruction.
		} else if existing.Data.Metadata == nil || existing.Data.Metadata.Version != 1 {
			return errors.New("cannot verify reserved version before destroy")
		}
	}
	return v.request(ctx, http.MethodPut, "/destroy/"+path, struct {
		Versions []int `json:"versions"`
	}{Versions: []int{1}}, nil)
}

// healthPath holds a fixed, nonsecret probe value that Check creates once and
// reads back. Only a KV v2 mount answers with the probe and its version
// metadata: a missing key and a missing mount both answer 404, and a KV v1
// mount stores and returns the write body without metadata, so neither 404
// nor a successful read alone shows the mount provides the CAS and versioned
// cleanup Seal and Abandon rely on.
const (
	healthPath  = "amp/healthz"
	healthProbe = "amp-healthz"
)

var _ vault.Checker = (*Vault)(nil)

func (v *Vault) Check(ctx context.Context) error { return v.check(ctx, true) }

var _ vault.ReadChecker = (*Vault)(nil)

// CheckRead verifies a reader without creating a probe on its mount.
func (v *Vault) CheckRead(ctx context.Context) error { return v.check(ctx, false) }

func (v *Vault) check(ctx context.Context, bootstrap bool) error {
	var out readResponse
	err := v.request(ctx, http.MethodGet, "/data/"+healthPath, nil, &out)
	var status requestError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		if status.version > 0 {
			// CAS=0 cannot recreate a deleted probe. Verify the mount directly
			// before allowing credentials to be written to new paths.
			if mountErr := v.checkReaderMount(ctx); mountErr != nil {
				return fmt.Errorf("KV v2 health probe %s is deleted or destroyed: %w", healthPath, mountErr)
			}
			return nil
		}
		if !status.missingKey {
			return fmt.Errorf("%w: the KV v2 mount does not exist", err)
		}
		if !bootstrap {
			return v.checkReaderMount(ctx)
		}
		// Create the probe. CAS=0 only creates, so concurrent checks cannot overwrite it; one that lost the race
		// sees 400 (CAS mismatch) or 403 (the policy grants create, not update) and reads the winner's probe.
		probe := writeRequest{Options: casOptions{Version: 0}, Data: secretData{Value: []byte(healthProbe)}}
		werr := v.request(ctx, http.MethodPost, "/data/"+healthPath, probe, nil)
		if werr != nil && (!errors.As(werr, &status) || (status.code != http.StatusBadRequest && status.code != http.StatusForbidden)) {
			return fmt.Errorf("create the %s health probe: %w", v.flavor.Product, werr)
		}
		out = readResponse{}
		err = v.request(ctx, http.MethodGet, "/data/"+healthPath, nil, &out)
	}
	if err != nil {
		return err
	}
	if out.Data.Metadata == nil || out.Data.Metadata.Version < 1 || string(out.Data.Data.Value) != healthProbe {
		return errors.New(v.flavor.Product + " mount is not KV v2: its health probe has no versioned value")
	}
	return nil
}

// checkReaderMount uses the CLI's mount preflight when the read succeeded far
// enough to report a missing key. It requires no policy grant outside the mount.
func (v *Vault) checkReaderMount(ctx context.Context) error {
	var out struct {
		Data struct {
			Path    string            `json:"path"`
			Type    string            `json:"type"`
			Options map[string]string `json:"options"`
		} `json:"data"`
	}
	if err := v.send(ctx, http.MethodGet, "/sys/internal/ui/mounts/"+v.mount+"/data/"+healthPath, nil, &out); err != nil {
		return fmt.Errorf("check the %s reader mount: %w", v.flavor.Product, err)
	}
	if out.Data.Path != v.mount+"/" || out.Data.Type != "kv" || out.Data.Options["version"] != "2" {
		return errors.New(v.flavor.Product + " reader mount is not KV v2")
	}
	return nil
}

var _ vault.WriteChecker = (*Vault)(nil)

// writeCapabilities are what saves and cleanup need on each kind of path under
// amp/, as granted by the flavor's policy file.
var writeCapabilities = []struct {
	kind string
	need []string
}{
	{kind: "data", need: []string{"create", "read"}},
	{kind: "destroy", need: []string{"update"}},
	{kind: "metadata", need: []string{"delete"}},
}

// CheckWrite runs Check, then asks the server whether the token may create,
// destroy and delete values under amp/. Check alone passes once the probe
// exists for a token that can only read it, while saves and cleanup fail.
func (v *Vault) CheckWrite(ctx context.Context) error {
	if err := v.Check(ctx); err != nil {
		return err
	}
	// Probe a representative credential without writing it. A policy granting
	// only the health key must not advertise a writable store.
	sample := "amp/" + uuid.NewString() + "/" + uuid.NewString() + "/" + uuid.NewString()
	paths := make([]string, len(writeCapabilities))
	for i, c := range writeCapabilities {
		paths[i] = v.mount + "/" + c.kind + "/" + sample
	}
	var out map[string]json.RawMessage
	if err := v.send(ctx, http.MethodPost, "/sys/capabilities-self", map[string][]string{"paths": paths}, &out); err != nil {
		return fmt.Errorf("check the %s token's capabilities: %w", v.flavor.Product, err)
	}
	var missing []string
	for i, c := range writeCapabilities {
		var granted []string
		if raw, ok := out[paths[i]]; !ok || json.Unmarshal(raw, &granted) != nil {
			return errors.New(v.flavor.Product + " capabilities response does not cover the checked paths")
		}
		if slices.Contains(granted, "root") {
			continue
		}
		for _, need := range c.need {
			if !slices.Contains(granted, need) {
				missing = append(missing, need+" on "+c.kind)
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s token lacks %s for amp/ paths; give it the policy in %s", v.flavor.Product, strings.Join(missing, ", "), v.flavor.PolicyFile)
	}
	return nil
}

func (v *Vault) Seal(ctx context.Context, ref vault.Ref, value []byte, _ *vault.Sealed) (vault.Sealed, error) {
	if len(value) == 0 {
		return vault.Sealed{}, vault.ErrEmptyValue
	}
	if len(value) > MaxValueBytes {
		return vault.Sealed{}, fmt.Errorf("%s secret value is %d bytes, more than the %d allowed", v.flavor.Product, len(value), MaxValueBytes)
	}
	path, err := v.Reserve(ref)
	if err != nil {
		return vault.Sealed{}, err
	}
	// Health checks are independent of readiness. Never send a credential
	// until the versioned probe or mount preflight confirms KV v2.
	if err := v.Check(ctx); err != nil {
		return vault.Sealed{}, fmt.Errorf("verify mount before writing credential: %w", err)
	}
	body := writeRequest{Options: casOptions{Version: 0}, Data: secretData{Value: value}}
	if err := v.createVersion(ctx, path, body); err != nil {
		return vault.Sealed{}, err
	}
	return vault.Sealed{Ciphertext: nil, KeyID: "", ExternalRef: path}, nil
}

func (v *Vault) Open(ctx context.Context, ref vault.Ref, sealed vault.Sealed) ([]byte, error) {
	if err := v.checkReference(ref, sealed.ExternalRef); err != nil {
		return nil, err
	}
	var out readResponse
	if err := v.request(ctx, http.MethodGet, "/data/"+sealed.ExternalRef, nil, &out); err != nil {
		return nil, err
	}
	if len(out.Data.Data.Value) == 0 {
		return nil, errors.New(v.flavor.Product + " response has no secret value")
	}
	return out.Data.Data.Value, nil
}

func (v *Vault) Destroy(ctx context.Context, ref vault.Ref, sealed vault.Sealed) error {
	if err := v.checkReference(ref, sealed.ExternalRef); err != nil {
		return err
	}
	return v.request(ctx, http.MethodDelete, "/metadata/"+sealed.ExternalRef, nil, nil)
}

type requestError struct {
	product string
	method  string
	code    int
	// missingKey is a 404 whose body is KV's empty error list, as opposed to one naming a path no mount serves.
	missingKey bool
	version    int
	destroyed  bool
}

func (e requestError) Error() string {
	return fmt.Sprintf("%s %s returned HTTP %d", e.product, e.method, e.code)
}

// request sends a KV request for path under the mount.
func (v *Vault) request(ctx context.Context, method, path string, body, out any) error {
	return v.send(ctx, method, "/"+v.mount+path, body, out)
}

// send sends a request for path under /v1 with the current token.
// A 403 can mean the token expired or was revoked, or that the policy denies
// this operation; Abandon and Check rely on the second. When the auth method
// can get a new token, the token itself is checked: only if it is no longer
// valid is a new one obtained and the request retried, once.
func (v *Vault) send(ctx context.Context, method, path string, body, out any) error {
	tok, err := v.auth.token(ctx, v)
	if err != nil {
		return err
	}
	err = v.call(ctx, method, path, tok, body, out)
	var status requestError
	if !errors.As(err, &status) || status.code != http.StatusForbidden || !v.tokenRevoked(ctx, tok) {
		return err
	}
	if !v.auth.invalidate(ctx, tok) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if tok, err = v.auth.token(ctx, v); err != nil {
		return err
	}
	return v.call(ctx, method, path, tok, body, out)
}

// tokenRevoked reports whether the server no longer accepts tok at all. A
// token can always look itself up, so a 403 there means it expired or was revoked.
func (v *Vault) tokenRevoked(ctx context.Context, tok string) bool {
	if v.auth.method() == AuthToken {
		return false
	}
	err := v.call(ctx, http.MethodGet, "/auth/token/lookup-self", tok, nil, nil)
	var status requestError
	return errors.As(err, &status) && status.code == http.StatusForbidden
}

// call sends one request to path under /v1, with tok unless it is empty.
func (v *Vault) call(ctx context.Context, method, path, tok string, body, out any) error {
	product := v.flavor.Product
	var source io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s request: %w", product, err)
		}
		source = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.base+path, source)
	if err != nil {
		return fmt.Errorf("build %s request: %w", product, err)
	}
	if tok != "" {
		req.Header.Set("X-Vault-Token", tok)
	}
	if v.namespace != "" {
		req.Header.Set(namespaceHeader, v.namespace)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", product, method, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		// A provider error body can contain sensitive request data, so only its shape is kept.
		reqErr := requestError{product: product, method: method, code: res.StatusCode, missingKey: false, version: 0, destroyed: false}
		if res.StatusCode == http.StatusNotFound {
			var body struct {
				Data struct {
					Metadata struct {
						Version   int  `json:"version"`
						Destroyed bool `json:"destroyed"`
					} `json:"metadata"`
				} `json:"data"`
				Errors *[]json.RawMessage `json:"errors"`
			}
			if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body) == nil {
				reqErr.missingKey = body.Errors != nil && len(*body.Errors) == 0
				reqErr.version = body.Data.Metadata.Version
				reqErr.destroyed = body.Data.Metadata.Destroyed
			}
		}
		return reqErr
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseBytes)).Decode(out); err != nil {
			return fmt.Errorf("decode %s response: %w", product, err)
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	}
	return nil
}
