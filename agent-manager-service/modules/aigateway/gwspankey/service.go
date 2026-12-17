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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

var (
	// ErrKeyNotFound is a gateway key that the gateway does not have.
	ErrKeyNotFound = errors.New("gateway key not found")
	// ErrObservabilityOff means the observability module, which signs and
	// cancels gateway keys, is off.
	ErrObservabilityOff = errors.New("the observability module is off")
)

// HeaderPrefix starts the bundled gateway's key file: the gateway key as an
// OTEL_EXPORTER_OTLP_TRACES_HEADERS value.
const HeaderPrefix = "Authorization=Bearer "

// roundInterval is how often the registered gateway's key is checked and
// deleted gateways' keys are cancelled.
const roundInterval = 30 * time.Second

// retryInterval is how soon the next round runs while the data plane doesn't
// answer the registered gateway's key request.
const retryInterval = 3 * time.Second

// cleanupTimeout bounds cancelling a key after its caller has gone.
const cleanupTimeout = 10 * time.Second

// keyFileMode keeps the bundled gateway's key to its owner, amp-api, and its group, which gateway-runtime joins.
const keyFileMode = 0o640

// errNoFolder is a key file whose folder does not exist.
var errNoFolder = errors.New("folder does not exist")

// DefaultOrg answers the core's default organization, the registered gateway's.
type DefaultOrg interface {
	DefaultOrgID(ctx context.Context) string
}

// Service makes, lists and cancels gateway keys through the observability
// module, and writes the registered gateway's key file.
type Service struct {
	db      *gorm.DB
	bundled gwconfig.DefaultGateway
	core    DefaultOrg
	log     *slog.Logger
	every   time.Duration
	retry   time.Duration
	issuer  atomic.Pointer[func() (spankeyv1.GatewayIssuer, bool)]
	changed atomic.Pointer[func(ctx context.Context, tx *gorm.DB, gatewayID string) error]
	done    chan struct{}

	warnMu sync.Mutex
	warned map[string]bool
	// noAnswer is set while the data plane isn't answering, so that is
	// logged once.
	noAnswer atomic.Bool
}

// NewService returns the gateway key service of the module's settings.
func NewService(db *gorm.DB, settings gwconfig.Settings, core DefaultOrg, log *slog.Logger) *Service {
	return &Service{
		db: db, bundled: settings.DefaultGateway, core: core, log: log,
		every: roundInterval, retry: retryInterval, warned: map[string]bool{},
	}
}

// Use sets how the observability module's gateway keys are looked up.
func (s *Service) Use(lookup func() (spankeyv1.GatewayIssuer, bool)) { s.issuer.Store(&lookup) }

// UseChanged sets how the cancel of a gateway's sent key is told to the
// amp-api holding the gateway's connection, in tx when it isn't nil.
func (s *Service) UseChanged(fn func(ctx context.Context, tx *gorm.DB, gatewayID string) error) {
	s.changed.Store(&fn)
}

// tellChanged tells the amp-api holding the gateway's connection that its sent key was cancelled.
func (s *Service) tellChanged(ctx context.Context, tx *gorm.DB, gatewayID string) error {
	if fn := s.changed.Load(); fn != nil {
		return (*fn)(ctx, tx, gatewayID)
	}
	return nil
}

// issuerOf is the observability module's gateway keys, while it is on.
func (s *Service) issuerOf() (spankeyv1.GatewayIssuer, bool) {
	if lookup := s.issuer.Load(); lookup != nil {
		return (*lookup)()
	}
	return nil, false
}

// Made is a new gateway key, shown only once.
type Made struct {
	ID        string
	Key       string
	CreatedAt time.Time
}

// Make asks the observability module for a key for the organization's
// gateway and lists it.
func (s *Service) Make(ctx context.Context, orgID, gatewayRef string) (Made, error) {
	gw, err := s.gatewayOf(ctx, orgID, gatewayRef)
	if err != nil {
		return Made{}, err
	}
	issuer, ok := s.issuerOf()
	if !ok {
		return Made{}, ErrObservabilityOff
	}
	return s.make(ctx, issuer, gw, false)
}

// make asks issuer for a key for gw and lists it, marked sent when it is for
// the gateway's connection; a key that can't be listed is cancelled.
func (s *Service) make(ctx context.Context, issuer spankeyv1.GatewayIssuer, gw gwmodels.Gateway, sent bool) (Made, error) {
	key, err := issuer.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: gw.OUID, GatewayID: gw.UUID.String()})
	if err != nil {
		return Made{}, err
	}
	row := Key{ID: key.ID, OrgID: gw.OUID, GatewayID: gw.UUID.String(), CreatedAt: key.IssuedAt.UTC(), Sent: sent}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		s.cancelUnlisted(ctx, issuer, row)
		return Made{}, fmt.Errorf("list gateway key: %w", err)
	}
	return Made{ID: row.ID, Key: key.Token, CreatedAt: row.CreatedAt}, nil
}

// cancelUnlisted cancels a key nobody will be given.
func (s *Service) cancelUnlisted(ctx context.Context, issuer spankeyv1.GatewayIssuer, k Key) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	c := spankeyv1.GatewayKeyCancel{OrgID: k.OrgID, GatewayID: k.GatewayID, KeyID: k.ID}
	if err := issuer.CancelGatewayKeys(ctx, nil, c); err != nil {
		s.log.Error("Failed to cancel a gateway key that was not handed out", "keyID", k.ID, "error", err)
	}
}

// List returns the gateway's keys, oldest first.
func (s *Service) List(ctx context.Context, orgID, gatewayRef string) ([]Key, error) {
	gw, err := s.gatewayOf(ctx, orgID, gatewayRef)
	if err != nil {
		return nil, err
	}
	var keys []Key
	err = s.db.WithContext(ctx).Where("org_id = ? AND gateway_id = ?", orgID, gw.UUID.String()).
		Order("created_at, id").Find(&keys).Error
	if err != nil {
		return nil, fmt.Errorf("list gateway keys: %w", err)
	}
	return keys, nil
}

// Cancel removes the gateway's key from the list and queues its cancel in
// the observability module, in one transaction. Cancelling a sent key also
// has the gateway's connection sent a new one.
func (s *Service) Cancel(ctx context.Context, orgID, gatewayRef, keyID string) error {
	gw, err := s.gatewayOf(ctx, orgID, gatewayRef)
	if err != nil {
		return err
	}
	if !isKeyID(keyID) {
		return ErrKeyNotFound
	}
	issuer, ok := s.issuerOf()
	if !ok {
		return ErrObservabilityOff
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var key Key
		err := tx.Where("id = ? AND org_id = ? AND gateway_id = ?", keyID, orgID, gw.UUID.String()).Take(&key).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrKeyNotFound
		}
		if err != nil {
			return fmt.Errorf("cancel gateway key: %w", err)
		}
		res := tx.Where("id = ? AND org_id = ? AND gateway_id = ?", keyID, orgID, gw.UUID.String()).Delete(&Key{})
		if res.Error != nil {
			return fmt.Errorf("cancel gateway key: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrKeyNotFound
		}
		if err := issuer.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: orgID, GatewayID: gw.UUID.String(), KeyID: keyID}); err != nil {
			return err
		}
		if key.Sent {
			return s.tellChanged(ctx, tx, gw.UUID.String())
		}
		return nil
	})
}

// Target is what a gateway's connection is sent: the collector's address for
// gateways and a key to send spans there with. No Endpoint means Agent
// Manager names no collector, and the gateway uses its own tracing settings.
// Replaces are the sent keys listed before Key was made.
type Target struct {
	Endpoint string
	Key      string
	KeyID    string
	Replaces []string
}

// ConnectionTarget makes what the organization's gateway's connection is
// sent: the collector's address and a new key, listed as sent. With the
// observability module off, no plane serving the organization or no address
// for gateways it is the empty target, and no key is asked for.
func (s *Service) ConnectionTarget(ctx context.Context, orgID, gatewayID string) (Target, error) {
	issuer, ok := s.issuerOf()
	if !ok {
		return Target{}, nil
	}
	endpoint, err := issuer.GatewayEndpoint(ctx, orgID)
	if errors.Is(err, spankeyv1.ErrNoPlane) {
		return Target{}, nil
	}
	if err != nil {
		return Target{}, fmt.Errorf("look up the gateways' collector address: %w", err)
	}
	if endpoint == "" {
		return Target{}, nil
	}
	gw, err := s.gatewayOf(ctx, orgID, gatewayID)
	if err != nil {
		return Target{}, err
	}
	var replaces []string
	err = s.db.WithContext(ctx).Model(&Key{}).Where("org_id = ? AND gateway_id = ? AND sent = ?", orgID, gw.UUID.String(), true).
		Pluck("id", &replaces).Error
	if err != nil {
		return Target{}, fmt.Errorf("find the gateway's sent keys: %w", err)
	}
	made, err := s.make(ctx, issuer, gw, true)
	if err != nil {
		return Target{}, err
	}
	return Target{Endpoint: endpoint, Key: made.Key, KeyID: made.ID, Replaces: replaces}, nil
}

// Delivered cancels replaces, the gateway's sent keys listed before the key
// that reached it; a key made later is never among them.
func (s *Service) Delivered(ctx context.Context, orgID, gatewayID string, replaces []string) error {
	issuer, ok := s.issuerOf()
	if !ok {
		return nil
	}
	var errs []error
	for _, id := range replaces {
		if isKeyID(id) {
			errs = append(errs, s.cancelListed(ctx, issuer, Key{ID: id, OrgID: orgID, GatewayID: gatewayID}))
		}
	}
	return errors.Join(errs...)
}

// Undelivered cancels keyID, a sent key that didn't reach its gateway.
func (s *Service) Undelivered(ctx context.Context, orgID, gatewayID, keyID string) error {
	issuer, ok := s.issuerOf()
	if !ok || !isKeyID(keyID) {
		return nil
	}
	return s.cancelListed(ctx, issuer, Key{ID: keyID, OrgID: orgID, GatewayID: gatewayID})
}

// cancelListed removes k from the list and queues its cancel, in one
// transaction; a key no longer listed is left alone.
func (s *Service) cancelListed(ctx context.Context, issuer spankeyv1.GatewayIssuer, k Key) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND org_id = ? AND gateway_id = ?", k.ID, k.OrgID, k.GatewayID).Delete(&Key{})
		if res.Error != nil {
			return fmt.Errorf("cancel gateway key: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
		return issuer.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: k.OrgID, GatewayID: k.GatewayID, KeyID: k.ID})
	})
}

// PlaneChanged drops the organization's gateway keys from the list after it
// moved to another observability plane, each gateway's in one transaction with
// a cancel of all its keys on the plane that serves it now, which signed any
// made since the move; the plane it left was asked to cancel them all when it
// left. While the observability module is off it does nothing.
func (s *Service) PlaneChanged(ctx context.Context, orgID string) error {
	issuer, ok := s.issuerOf()
	if !ok {
		return nil
	}
	db := s.db.WithContext(ctx)
	var gateways []string
	if err := db.Model(&Key{}).Where("org_id = ?", orgID).Distinct().Pluck("gateway_id", &gateways).Error; err != nil {
		return fmt.Errorf("find the organization's gateway keys: %w", err)
	}
	var errs []error
	for _, gatewayID := range gateways {
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("org_id = ? AND gateway_id = ?", orgID, gatewayID).Delete(&Key{}).Error; err != nil {
				return err
			}
			return issuer.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: orgID, GatewayID: gatewayID})
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("drop gateway %s's keys: %w", gatewayID, err))
		}
	}
	return errors.Join(errs...)
}

// CancelDeleted cancels all the keys of each gateway that is gone, deleted
// on its own or with its organization, and drops them from the list. While
// the observability module is off it does nothing.
func (s *Service) CancelDeleted(ctx context.Context) error {
	issuer, ok := s.issuerOf()
	if !ok {
		return nil
	}
	db := s.db.WithContext(ctx)
	var gone []Key
	err := db.Model(&Key{}).Distinct("org_id", "gateway_id").
		Where("NOT EXISTS (?)", db.Model(&gwmodels.Gateway{}).Select("1").
			Where("mod_ai_gateway_gateways.org_id = mod_ai_gateway_gateway_span_keys.org_id AND mod_ai_gateway_gateways.id = mod_ai_gateway_gateway_span_keys.gateway_id")).
		Find(&gone).Error
	if err != nil {
		return fmt.Errorf("find deleted gateways' keys: %w", err)
	}
	var errs []error
	for _, g := range gone {
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("org_id = ? AND gateway_id = ?", g.OrgID, g.GatewayID).Delete(&Key{}).Error; err != nil {
				return err
			}
			return issuer.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: g.OrgID, GatewayID: g.GatewayID})
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("cancel gateway %s's keys: %w", g.GatewayID, err))
			continue
		}
		s.log.Info("Cancelled a deleted gateway's gateway keys", "gatewayID", g.GatewayID)
	}
	return errors.Join(errs...)
}

// gatewayOf returns the organization's gateway named by ID or name.
func (s *Service) gatewayOf(ctx context.Context, orgID, ref string) (gwmodels.Gateway, error) {
	q := s.db.WithContext(ctx).Where("name = ? AND org_id = ?", ref, orgID)
	if _, err := uuid.Parse(ref); err == nil {
		q = s.db.WithContext(ctx).Where("id = ? AND org_id = ?", ref, orgID)
	}
	var gw gwmodels.Gateway
	if err := q.First(&gw).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwmodels.Gateway{}, gwerr.ErrGatewayNotFound
		}
		return gwmodels.Gateway{}, fmt.Errorf("look up gateway: %w", err)
	}
	return gw, nil
}

// EnsureBundled gives the registered gateway a gateway key in its key file,
// unless the file already holds one of its listed keys, the gateway is not
// stored, the observability module is off or no plane serves its organization.
func (s *Service) EnsureBundled(ctx context.Context) error {
	file := s.bundled.SpanKeyFile
	if s.bundled.Name == "" || file == "" {
		return nil
	}
	issuer, ok := s.issuerOf()
	if !ok {
		return nil
	}
	var gw gwmodels.Gateway
	err := s.db.WithContext(ctx).Where("name = ? AND org_id = ?", s.bundled.Name, s.core.DefaultOrgID(ctx)).First(&gw).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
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
	made, err := s.make(ctx, issuer, gw, false)
	if errors.Is(err, spankeyv1.ErrNoPlane) {
		// No plane serves the organization, so there is nowhere to send spans and no key to write.
		return nil
	}
	if err != nil {
		return err
	}
	if err := writeFile(file, []byte(HeaderPrefix+made.Key+"\n"), keyFileMode); err != nil {
		unwritten := Key{ID: made.ID, OrgID: gw.OUID, GatewayID: gw.UUID.String()}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if cerr := s.cancelListed(cleanup, issuer, unwritten); cerr != nil {
			s.log.Error("Failed to cancel a gateway key that could not be written", "keyID", made.ID, "error", cerr)
		}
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

// Start runs a round now and then every roundInterval until ctx ends, in the
// background, or every retryInterval while the data plane doesn't answer: a
// data plane that doesn't answer never holds up amp-api.
func (s *Service) Start(ctx context.Context) error {
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		t := time.NewTimer(0)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			wait := s.every
			if s.round(ctx) {
				wait = s.retry
			}
			t.Reset(wait)
		}
	}()
	return nil
}

// round cancels deleted gateways' keys and gives the registered gateway its
// key, logging what fails; a data plane that doesn't answer is logged once
// until it answers again. It reports whether the data plane didn't answer.
func (s *Service) round(ctx context.Context) bool {
	if err := s.CancelDeleted(ctx); err != nil && ctx.Err() == nil {
		s.log.Error("Failed to cancel deleted gateways' gateway keys, trying again on the next round", "error", err)
	}
	err := s.EnsureBundled(ctx)
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, spankeyv1.ErrNoAnswer):
		if !s.noAnswer.Swap(true) {
			s.log.Warn("The observability data plane didn't answer, so the registered gateway has no gateway key yet; trying again every few seconds", "error", err)
		}
		return true
	case err != nil:
		s.log.Error("Failed to give the registered gateway a gateway key, trying again on the next round", "error", err)
	default:
		s.noAnswer.Store(false)
	}
	return false
}

// Stop waits for the rounds, which end with Start's context.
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

// isKeyID says whether id is a canonical UUID; another spelling names no key.
func isKeyID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}
