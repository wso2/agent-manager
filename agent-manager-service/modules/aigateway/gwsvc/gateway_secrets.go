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

package gwsvc

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// secretReplacer returns what a deployment's YAML carries in place of the secretRef ref.
type secretReplacer func(ref deploymentSecret) (string, error)

// Only core lookups can supply a CredentialRef. YAML paths always use the module store.
type deploymentSecret struct {
	path string
	core modkit.CredentialRef
}

func coreSecret(ref modkit.CredentialRef) deploymentSecret {
	return deploymentSecret{path: "core:" + ref.Kind + "/" + ref.ID + "/" + ref.Endpoint, core: ref}
}

func (s *GatewayInternalAPIService) readDeploymentSecret(ctx context.Context, ouID string, ref deploymentSecret) (string, error) {
	if ref.core.IsZero() {
		if ref.path == gatewaySecretHandleKeyPath {
			return "", modkit.ErrNotFound
		}
		return s.readSecretRef(ctx, ouID, ref.path)
	}
	if ref.core.OrgID != ouID {
		return "", errors.New("credential organization mismatch")
	}
	return s.infraResourceMgr.ReadCredential(ctx, ref.core)
}

// deploymentSecretVersion is the store's tag for the stored version of ref, read from SQL without opening the vault. A
// store that keeps no versions is read instead, and the value's digest is its version, so handles still change
// with the value.
func (s *GatewayInternalAPIService) deploymentSecretVersion(ctx context.Context, ouID string, ref deploymentSecret) (string, error) {
	var version string
	err := modkit.ErrNotImplemented
	if ref.core.IsZero() {
		if ref.path == gatewaySecretHandleKeyPath {
			return "", modkit.ErrNotFound
		}
		if v, ok := s.secrets.(modkit.SecretVersioner); ok {
			version, err = v.Version(ctx, ouID, ref.path)
		}
	} else {
		if ref.core.OrgID != ouID {
			return "", errors.New("credential organization mismatch")
		}
		if v, ok := s.infraResourceMgr.(modkit.CredentialVersioner); ok {
			version, err = v.CredentialVersion(ctx, ref.core)
		}
	}
	if !errors.Is(err, modkit.ErrNotImplemented) {
		return version, err
	}
	value, err := s.readDeploymentSecret(ctx, ouID, ref)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(value))
	return "value:" + hex.EncodeToString(sum[:]), nil
}

// gatewaySecretStatus is the status the gateway syncs a secret in; it skips any other.
const gatewaySecretStatus = "ACTIVE"

// GatewaySecret is a secret an artifact deployed to the gateway refers to, as the gateway's secret sync reads it.
// Value is set only when the caller asked for values.
type GatewaySecret struct {
	UUID   string  `json:"uuid"`
	Handle string  `json:"handle"`
	Name   string  `json:"name"`
	Hash   string  `json:"hash"`
	Status string  `json:"status"`
	Value  *string `json:"value,omitempty"`
}

// validateSecretDeliveryProperty refuses a secretDelivery property that names no secret delivery.
func validateSecretDeliveryProperty(properties map[string]interface{}) error {
	raw, ok := properties[gwmodels.SecretDeliveryProperty]
	if !ok {
		return nil
	}
	if v, isString := raw.(string); isString && gwmodels.ValidSecretDelivery(v) {
		return nil
	}
	return httpx.NewInvalidInputError(
		fmt.Sprintf("Property %q must be %q or %q", gwmodels.SecretDeliveryProperty,
			gwmodels.SecretDeliveryInline, gwmodels.SecretDeliveryReference),
		"invalid secretDelivery property")
}

// gatewaySecretHandleKeyPath is where each organization's secret store keeps the key its handles are derived with.
const gatewaySecretHandleKeyPath = "gateway/secret-handle-key"

// gatewaySecretHandleKeyBytes is the length of a handle key.
const gatewaySecretHandleKeyBytes = 32

// gatewaySecretHandle names version of the secret at path, as the gateway stores it, under the organization's handle
// key. version is the store's tag for the stored value (deploymentSecretVersion), read from SQL, so an artifact is
// rendered without opening the vault, and a gateway keeps fetching artifacts, and serving the values it already
// holds, while the vault is unreachable. The handle changes with every write of the secret, so a gateway that cached
// the old one fetches the new one when the artifact is redeployed; the gateway never refetches a handle it already
// holds. hash is what the gateway compares on its reconnect sync. Both are keyed, so a handle seen in an artifact or
// a gateway log reveals nothing about the secret.
func gatewaySecretHandle(key []byte, path, version string) (handle, hash string) {
	digest := keyedDigest(key, "acp-gateway-secret-version\x00"+path+"\x00"+version)
	return gatewaySecretHandlePrefix(key, path) + digest[:16], digest
}

// gatewaySecretHandlePrefix is the part of path's handle that does not depend on its version, so a handle can be
// matched to its path without reading any secret.
func gatewaySecretHandlePrefix(key []byte, path string) string {
	return "acp-" + keyedDigest(key, "acp-gateway-secret-id\x00"+path)[:24] + "-"
}

func keyedDigest(key []byte, message string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

// gatewaySecretHandleKey returns the organization's handle key, creating it the first time one of its secrets is
// sent by reference. It is kept in the organization's secret store, with its credentials, and cached once read: it is
// never replaced, so replicas agree on it, and only the first use after a start needs the vault. It is created only if absent, so replicas creating it at the same
// moment all use the one that was stored first; a key one of them overwrote would leave handles no gateway can fetch.
func (s *GatewayInternalAPIService) gatewaySecretHandleKey(ctx context.Context, ouID string) ([]byte, error) {
	if cached, ok := s.handleKeys.Load(ouID); ok {
		return cached.([]byte), nil
	}
	stored, err := s.secrets.Get(ctx, ouID, gatewaySecretHandleKeyPath)
	if errors.Is(err, modkit.ErrNotFound) {
		creator, ok := s.secrets.(modkit.SecretCreator)
		if !ok {
			return nil, errors.New("the secret store cannot create the gateway secret handle key atomically")
		}
		fresh := make([]byte, gatewaySecretHandleKeyBytes)
		if _, err := rand.Read(fresh); err != nil {
			return nil, fmt.Errorf("failed to generate the gateway secret handle key: %w", err)
		}
		stored, err = creator.Create(ctx, ouID, gatewaySecretHandleKeyPath, hex.EncodeToString(fresh))
		if err != nil {
			return nil, fmt.Errorf("failed to store the gateway secret handle key: %w", err)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the gateway secret handle key: %w", err)
	}
	key, err := hex.DecodeString(stored)
	if err != nil || len(key) != gatewaySecretHandleKeyBytes {
		return nil, errors.New("the gateway secret handle key is malformed")
	}
	// The key is created once and never replaced, so every replica may keep it: rendering then needs no vault read.
	s.handleKeys.Store(ouID, key)
	return key, nil
}

// secretPlaceholder is the template the gateway resolves from its secret store.
func secretPlaceholder(handle string) string {
	return `{{ secret "` + handle + `" }}`
}

// secretReplacerFor returns what replaces a secretRef in the deployments the gateway fetches: the plaintext, or a
// {{ secret }} placeholder for a gateway that takes secrets by reference. The gateway and the handle key are looked
// up on the first secretRef only, so a deployment without one costs no query.
func (s *GatewayInternalAPIService) secretReplacerFor(ctx context.Context, ouID, gatewayID string) secretReplacer {
	delivery := ""
	var key []byte
	return func(ref deploymentSecret) (string, error) {
		if delivery == "" {
			d, err := s.gatewaySecretDelivery(ctx, ouID, gatewayID)
			if err != nil {
				return "", err
			}
			delivery = d
		}
		if delivery != gwmodels.SecretDeliveryReference {
			return s.readDeploymentSecret(ctx, ouID, ref)
		}
		version, err := s.deploymentSecretVersion(ctx, ouID, ref)
		if err != nil {
			return "", err
		}
		if key == nil {
			if key, err = s.gatewaySecretHandleKey(ctx, ouID); err != nil {
				return "", err
			}
		}
		handle, _ := gatewaySecretHandle(key, ref.path, version)
		return secretPlaceholder(handle), nil
	}
}

// gatewaySecretDelivery is the gateway's secret delivery.
func (s *GatewayInternalAPIService) gatewaySecretDelivery(ctx context.Context, ouID, gatewayID string) (string, error) {
	gateway, err := s.gatewayRepo.WithContext(ctx).GetByUUID(gatewayID)
	if err != nil {
		return "", fmt.Errorf("failed to get gateway: %w", err)
	}
	if gateway == nil {
		return "", gwerr.ErrGatewayNotFound
	}
	if gateway.OUID != ouID {
		return "", gwerr.ErrGatewaySecretNotFound
	}
	if err := validateSecretDeliveryProperty(gateway.Properties); err != nil {
		return "", err
	}
	return gateway.SecretDelivery(), nil
}

// ListGatewaySecrets lists the secrets the artifacts deployed to the gateway refer to, with their values when
// includeValues is set. A gateway that takes secrets inline has none to sync.
func (s *GatewayInternalAPIService) ListGatewaySecrets(
	ctx context.Context, ouID, gatewayID string, includeValues bool,
) ([]GatewaySecret, error) {
	secrets, err := s.gatewaySecrets(ctx, ouID, gatewayID, includeValues)
	if err != nil {
		return nil, err
	}
	out := make([]GatewaySecret, 0, len(secrets))
	for _, sec := range secrets {
		item := GatewaySecret{
			UUID:   uuid.NewSHA1(uuid.NameSpaceOID, []byte(sec.handle)).String(),
			Handle: sec.handle, Name: sec.handle, Hash: sec.hash, Status: gatewaySecretStatus,
		}
		if includeValues {
			value := sec.value
			item.Value = &value
		}
		out = append(out, item)
	}
	return out, nil
}

// GetGatewaySecretValue returns the value of the secret handle names, when an artifact deployed to the gateway
// refers to it. Any other handle, including one of another gateway or organization, is not found. Only the secret
// the handle names is read, so another artifact's missing or unreadable credential does not affect it.
func (s *GatewayInternalAPIService) GetGatewaySecretValue(ctx context.Context, ouID, gatewayID, handle string) (string, error) {
	var key []byte
	matchProvider := func(id uuid.UUID) (bool, error) {
		if key == nil {
			k, err := s.gatewaySecretHandleKey(ctx, ouID)
			if err != nil {
				return false, err
			}
			key = k
		}
		// Provider artifacts use the core provider ID. Filter by the main endpoint
		// before loading YAML or querying the core, then verify the live reference below.
		ref := coreSecret(modkit.CredentialRef{OrgID: ouID, Kind: modkit.ResourceLLMProvider, ID: id.String(), Endpoint: "main"})
		return strings.HasPrefix(handle, gatewaySecretHandlePrefix(key, ref.path)), nil
	}
	refs, err := s.gatewaySecretRefs(ctx, ouID, gatewayID, matchProvider)
	if err != nil {
		return "", err
	}
	if len(refs) == 0 {
		return "", gwerr.ErrGatewaySecretNotFound
	}
	if key == nil {
		key, err = s.gatewaySecretHandleKey(ctx, ouID)
		if err != nil {
			return "", err
		}
	}
	for _, ref := range refs {
		if !strings.HasPrefix(handle, gatewaySecretHandlePrefix(key, ref.path)) {
			continue
		}
		version, err := s.deploymentSecretVersion(ctx, ouID, ref)
		if errors.Is(err, modkit.ErrNotFound) {
			return "", gwerr.ErrGatewaySecretNotFound
		}
		if err != nil {
			return "", err
		}
		// A handle of an earlier version of this secret is not found: the gateway fetches the current one when the
		// artifact naming it is redeployed.
		if current, _ := gatewaySecretHandle(key, ref.path, version); current != handle {
			return "", gwerr.ErrGatewaySecretNotFound
		}
		value, err := s.readDeploymentSecret(ctx, ouID, ref)
		if errors.Is(err, modkit.ErrNotFound) {
			return "", gwerr.ErrGatewaySecretNotFound
		}
		return value, err
	}
	return "", gwerr.ErrGatewaySecretNotFound
}

type gatewaySecret struct {
	handle, hash, value string
}

// gatewaySecrets lists the secrets the gateway's deployed artifacts refer to, in handle order, reading their values
// only when includeValues is set: without them the list comes from SQL alone. A reference whose
// secret is gone, such as a credential cleared after the artifact was deployed, is left out, so it does not stop
// the gateway restoring the others; any other failure to read one fails the list.
func (s *GatewayInternalAPIService) gatewaySecrets(ctx context.Context, ouID, gatewayID string, includeValues bool) ([]gatewaySecret, error) {
	refs, err := s.gatewaySecretRefs(ctx, ouID, gatewayID, nil)
	if err != nil || len(refs) == 0 {
		return nil, err
	}
	key, err := s.gatewaySecretHandleKey(ctx, ouID)
	if err != nil {
		return nil, err
	}
	out := make([]gatewaySecret, 0, len(refs))
	for _, ref := range refs {
		version, err := s.deploymentSecretVersion(ctx, ouID, ref)
		var value string
		if err == nil && includeValues {
			value, err = s.readDeploymentSecret(ctx, ouID, ref)
		}
		if errors.Is(err, modkit.ErrNotFound) {
			slog.WarnContext(ctx, "GatewayInternalAPIService: a deployed artifact refers to a secret that no longer exists",
				"gatewayID", gatewayID, "secretRef", ref.path)
			continue
		}
		if err != nil {
			return nil, err
		}
		handle, hash := gatewaySecretHandle(key, ref.path, version)
		out = append(out, gatewaySecret{handle: handle, hash: hash, value: value})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].handle < out[j].handle })
	return out, nil
}

// gatewaySecretRefs lists the secretRefs the gateway's deployed artifacts name, without reading any secret. They are
// found the way the deployments are rendered for the gateway, so the gateway is offered exactly the handles it is
// sent. A gateway that takes secrets inline has none.
func (s *GatewayInternalAPIService) gatewaySecretRefs(ctx context.Context, ouID, gatewayID string, matchProvider func(uuid.UUID) (bool, error)) ([]deploymentSecret, error) {
	delivery, err := s.gatewaySecretDelivery(ctx, ouID, gatewayID)
	if err != nil {
		return nil, err
	}
	if delivery != gwmodels.SecretDeliveryReference {
		return []deploymentSecret{}, nil
	}
	rows, err := s.deploymentRepo.ListForGatewaySync(ctx, ouID, gatewayID)
	if err != nil {
		return nil, err
	}
	var deploymentIDs []uuid.UUID
	for _, row := range rows {
		if row.State != gwmodels.GatewaySyncStateDeployed {
			continue
		}
		if id, err := uuid.Parse(row.DeploymentID); err == nil {
			if matchProvider != nil && row.Kind == gwmodels.KindLLMProvider {
				match, err := matchProvider(row.ArtifactUUID)
				if err != nil {
					return nil, err
				}
				if !match {
					continue
				}
			}
			deploymentIDs = append(deploymentIDs, id)
		}
	}
	if len(deploymentIDs) == 0 {
		return []deploymentSecret{}, nil
	}
	contents, err := s.deploymentRepo.ListContentForGateway(ctx, ouID, gatewayID, deploymentIDs)
	if err != nil {
		return nil, err
	}

	refs := map[deploymentSecret]struct{}{}
	collect := func(ref deploymentSecret) (string, error) {
		refs[ref] = struct{}{}
		return "", nil
	}
	for _, c := range contents {
		kind, _, ok := s.artifacts.GatewayArtifact(c.ArtifactRef)
		if !ok {
			continue
		}
		if _, err := s.resolveSecretsFor(ctx, ouID, kind, c.ArtifactUUID, string(c.Content), collect); err != nil {
			// A core resource may disappear between listing and rendering.
			if errors.Is(err, modkit.ErrNotFound) {
				continue
			}
			return nil, fmt.Errorf("failed to read the secret references of deployment %s: %w", c.DeploymentID, err)
		}
	}

	out := make([]deploymentSecret, 0, len(refs))
	for ref := range refs {
		out = append(out, ref)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, nil
}
