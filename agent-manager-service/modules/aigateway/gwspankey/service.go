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

package gwspankey

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// ErrKeyNotFound is a gateway key that the gateway does not have.
var ErrKeyNotFound = errors.New("gateway key not found")

// HeaderPrefix starts the bundled gateway's key file: the gateway key as an
// OTEL_EXPORTER_OTLP_TRACES_HEADERS value.
const HeaderPrefix = "Authorization=Bearer "

// resyncInterval is how often the keys file is rewritten from the database,
// which picks up keys removed with their gateway or organization.
const resyncInterval = 30 * time.Second

// keysFileMode lets the collector, another user, read the public keys.
const keysFileMode = 0o644

// keyFileMode keeps the bundled gateway's key to its owner, amp-api, and its group, which gateway-runtime joins.
const keyFileMode = 0o640

// errNoFolder is a key file whose folder does not exist.
var errNoFolder = errors.New("folder does not exist")

// DefaultOrg answers the core's default organization, the registered gateway's.
type DefaultOrg interface {
	DefaultOrgID(ctx context.Context) string
}

// Service makes, lists and cancels gateway keys, and writes the key files.
type Service struct {
	db       *gorm.DB
	keysFile string
	bundled  gwconfig.DefaultGateway
	core     DefaultOrg
	log      *slog.Logger
	now      func() time.Time
	every    time.Duration

	mu          sync.Mutex
	placeholder *JWK
	done        chan struct{}

	warnMu sync.Mutex
	warned map[string]bool
}

// NewService returns the gateway key service of the module's settings.
func NewService(db *gorm.DB, settings gwconfig.Settings, core DefaultOrg, log *slog.Logger) *Service {
	return &Service{
		db: db, keysFile: settings.SpanKeysFile, bundled: settings.DefaultGateway, core: core, log: log,
		now: time.Now, every: resyncInterval, warned: map[string]bool{},
	}
}

// Made is a new gateway key, shown only once.
type Made struct {
	ID        string
	Key       string
	CreatedAt time.Time
}

// Make makes a gateway key for the organization's gateway and writes the keys file.
func (s *Service) Make(ctx context.Context, orgID, gatewayRef string) (Made, error) {
	gatewayID, err := s.gatewayOf(ctx, orgID, gatewayRef)
	if err != nil {
		return Made{}, err
	}
	token, key, err := Mint(orgID, gatewayID, s.now())
	if err != nil {
		return Made{}, err
	}
	if err := s.db.WithContext(ctx).Create(&key).Error; err != nil {
		return Made{}, fmt.Errorf("store gateway key: %w", err)
	}
	if err := s.Sync(ctx); err != nil {
		s.drop(ctx, key.ID)
		return Made{}, err
	}
	return Made{ID: key.ID, Key: token, CreatedAt: key.CreatedAt}, nil
}

// List returns the gateway's keys, oldest first.
func (s *Service) List(ctx context.Context, orgID, gatewayRef string) ([]Key, error) {
	gatewayID, err := s.gatewayOf(ctx, orgID, gatewayRef)
	if err != nil {
		return nil, err
	}
	var keys []Key
	err = s.db.WithContext(ctx).Where("org_id = ? AND gateway_id = ?", orgID, gatewayID).
		Order("created_at, id").Find(&keys).Error
	if err != nil {
		return nil, fmt.Errorf("list gateway keys: %w", err)
	}
	return keys, nil
}

// Cancel removes the gateway's key and writes the keys file without it.
func (s *Service) Cancel(ctx context.Context, orgID, gatewayRef, keyID string) error {
	gatewayID, err := s.gatewayOf(ctx, orgID, gatewayRef)
	if err != nil {
		return err
	}
	if _, err := uuid.Parse(keyID); err != nil {
		return ErrKeyNotFound
	}
	res := s.db.WithContext(ctx).Where("id = ? AND org_id = ? AND gateway_id = ?", keyID, orgID, gatewayID).Delete(&Key{})
	if res.Error != nil {
		return fmt.Errorf("cancel gateway key: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrKeyNotFound
	}
	return s.Sync(ctx)
}

// drop removes a key nobody was given; the next rewrite leaves it out of the keys file.
func (s *Service) drop(ctx context.Context, id string) {
	if err := s.db.WithContext(ctx).Delete(&Key{}, "id = ?", id).Error; err != nil {
		s.log.Error("Failed to remove a gateway key that was not handed out", "keyID", id, "error", err)
	}
}

// gatewayOf returns the ID of the organization's gateway named by ID or name.
func (s *Service) gatewayOf(ctx context.Context, orgID, ref string) (string, error) {
	q := s.db.WithContext(ctx).Where("name = ? AND org_id = ?", ref, orgID)
	if _, err := uuid.Parse(ref); err == nil {
		q = s.db.WithContext(ctx).Where("id = ? AND org_id = ?", ref, orgID)
	}
	var gw gwmodels.Gateway
	if err := q.First(&gw).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", gwerr.ErrGatewayNotFound
		}
		return "", fmt.Errorf("look up gateway: %w", err)
	}
	return gw.UUID.String(), nil
}

// Sync writes every stored public key to the keys file, when one is set and it changed.
func (s *Service) Sync(ctx context.Context) error {
	if s.keysFile == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []Key
	if err := s.db.WithContext(ctx).Order("id").Find(&keys).Error; err != nil {
		return fmt.Errorf("read gateway keys: %w", err)
	}
	set := struct {
		Keys []json.RawMessage `json:"keys"`
	}{Keys: make([]json.RawMessage, 0, len(keys))}
	for _, k := range keys {
		set.Keys = append(set.Keys, json.RawMessage(k.PublicKey))
	}
	if len(set.Keys) == 0 {
		if s.placeholder == nil {
			p, err := placeholderJWK()
			if err != nil {
				return err
			}
			s.placeholder = &p
		}
		raw, err := json.Marshal(s.placeholder)
		if err != nil {
			return err
		}
		set.Keys = append(set.Keys, raw)
	}
	data, err := json.Marshal(set)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if old, err := os.ReadFile(s.keysFile); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return s.writeOrWarn(s.keysFile, data, keysFileMode)
}

// EnsureBundled gives the registered gateway a gateway key in its key file,
// unless the file already holds one of its stored keys.
func (s *Service) EnsureBundled(ctx context.Context) error {
	file := s.bundled.SpanKeyFile
	if s.bundled.Name == "" || file == "" {
		return nil
	}
	var gw gwmodels.Gateway
	err := s.db.WithContext(ctx).Where("name = ? AND org_id = ?", s.bundled.Name, s.core.DefaultOrgID(ctx)).First(&gw).Error
	if err != nil {
		return fmt.Errorf("look up the registered gateway: %w", err)
	}
	if ok, err := s.folderExists(file); err != nil || !ok {
		return err
	}
	kid, ok, err := fileKeyID(file)
	if err != nil {
		return err
	}
	if ok {
		var n int64
		err := s.db.WithContext(ctx).Model(&Key{}).Where("id = ? AND gateway_id = ?", kid, gw.UUID.String()).Count(&n).Error
		if err != nil {
			return fmt.Errorf("look up the registered gateway's key: %w", err)
		}
		if n > 0 {
			return nil
		}
	}
	made, err := s.Make(ctx, gw.OUID, gw.UUID.String())
	if err != nil {
		return err
	}
	if err := writeFile(file, []byte(HeaderPrefix+made.Key+"\n"), keyFileMode); err != nil {
		s.drop(ctx, made.ID)
		return err
	}
	s.log.Info("Made the registered gateway's gateway key", "gatewayID", gw.UUID.String(), "keyID", made.ID)
	return nil
}

// fileKeyID is the key ID of the gateway key in file, if it holds one; a missing file holds none.
func fileKeyID(file string) (string, bool, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read the registered gateway's key: %w", err)
	}
	token, ok := strings.CutPrefix(strings.TrimSpace(string(data)), HeaderPrefix)
	if !ok {
		return "", false, nil
	}
	kid, err := keyID(token)
	return kid, err == nil, nil
}

// Start makes the registered gateway's key, writes the keys file, and then
// rewrites it every resyncInterval until ctx ends, trying the key again on
// each tick until it is made.
func (s *Service) Start(ctx context.Context) error {
	bundled := s.ensureBundled(ctx)
	if err := s.Sync(ctx); err != nil {
		s.log.Error("Failed to write the gateway keys file", "error", err)
	}
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		t := time.NewTicker(s.every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !bundled {
					bundled = s.ensureBundled(ctx)
				}
				if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
					s.log.Error("Failed to write the gateway keys file", "error", err)
				}
			}
		}
	}()
	return nil
}

// ensureBundled runs EnsureBundled and reports whether it succeeded.
func (s *Service) ensureBundled(ctx context.Context) bool {
	err := s.EnsureBundled(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Error("Failed to give the registered gateway a gateway key, trying again on the next rewrite", "error", err)
	}
	return err == nil
}

// Stop waits for the rewrite loop, which ends with Start's context.
func (s *Service) Stop() error {
	if s.done != nil {
		<-s.done
	}
	return nil
}

// folderExists reports whether file's folder exists, warning once when it does not.
func (s *Service) folderExists(file string) (bool, error) {
	_, err := os.Stat(filepath.Dir(file))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		s.warnOnce(file)
		return false, nil
	default:
		return false, fmt.Errorf("check the folder of %s: %w", file, err)
	}
}

// writeOrWarn writes data to file, or warns once and skips when its folder is missing.
func (s *Service) writeOrWarn(file string, data []byte, mode os.FileMode) error {
	err := writeFile(file, data, mode)
	if errors.Is(err, errNoFolder) {
		s.warnOnce(file)
		return nil
	}
	return err
}

// warnOnce logs that file's folder is missing, once per file.
func (s *Service) warnOnce(file string) {
	s.warnMu.Lock()
	defer s.warnMu.Unlock()
	if s.warned[file] {
		return
	}
	s.warned[file] = true
	s.log.Warn("Not writing a gateway key file: its folder does not exist", "file", file)
}

// writeFile replaces file with data, with mode, through a rename.
func writeFile(file string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(file)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write %s: %w", file, errNoFolder)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(file)+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", file, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", file, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	if err := os.Rename(name, file); err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	return nil
}
