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

package repositories

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// credentialSlot identifies a credential independently of the row id allocated during a create.
type credentialSlot struct {
	org, kind, handle, field string
}

type credentialPosition struct {
	slot credentialSlot
	call int
}

type preparedCredential struct {
	current uuid.UUID
	id      uuid.UUID
	staged  stagedSecret
}

type credentialAttempt struct {
	mu       sync.Mutex
	calls    map[credentialSlot]int
	prepared map[credentialPosition]preparedCredential
}

type credentialAttemptKey struct{}

type credentialStageRequest struct {
	position credentialPosition
	current  uuid.UUID
	stage    func(context.Context, *gorm.DB) (preparedCredential, error)
}

func (*credentialStageRequest) Error() string {
	return "external credential needs staging before the transaction"
}

// NeedsCredentialStaging reports that a transaction must be rolled back before it can try the write again.
func NeedsCredentialStaging(err error) bool {
	var request *credentialStageRequest
	return errors.As(err, &request)
}

// WithCredentialStaging runs a retry-safe SQL transaction. A credential discovered inside it is staged only
// after rolling back, and the next attempt publishes its reference. Other writes and events roll back with it.
// Once staging begins, it and all replays share one deadline no longer than the staged reference's lifetime.
// Credential slots must stay stable across replays.
func WithCredentialStaging(ctx context.Context, db *gorm.DB, run func(context.Context, *gorm.DB) error) error {
	prepared := make(map[credentialPosition]preparedCredential)
	stagingStarted := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := dbx.RetryTx(ctx, db, func(tx *gorm.DB) error {
			attempt := &credentialAttempt{prepared: prepared, calls: make(map[credentialSlot]int)}
			return run(context.WithValue(ctx, credentialAttemptKey{}, attempt), tx)
		})
		var request *credentialStageRequest
		if !errors.As(err, &request) {
			return err
		}
		if !stagingStarted {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, stagedSecretTTL)
			defer cancel()
			stagingStarted = true
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if previous, ok := prepared[request.position]; ok && previous.current == request.current {
			return errors.New("credential changed while retrying the transaction")
		}
		entry, err := request.stage(ctx, db)
		if err != nil {
			return fmt.Errorf("prepare external credential: %w", err)
		}
		// A timed-out module callback may still hold its attempt's read-only map.
		prepared = maps.Clone(prepared)
		prepared[request.position] = entry
	}
}

// putCredential stores a core resource credential, keeping the id of an existing secret. Repeated writes to a
// slot in one transaction are staged separately, even when their values match.
func (s *SecretStore) putCredential(tx *gorm.DB, slot credentialSlot, ownerID uuid.UUID, current *uuid.UUID, value string) (*uuid.UUID, error) {
	if value == "" || !s.StagesWrites() {
		return s.Put(tx, slot.org, slot.kind, ownerID, current, value)
	}
	var currentID uuid.UUID
	if current != nil {
		currentID = *current
	}
	ctx, id, err := s.credentialContext(txContext(tx), slot, currentID, value)
	if err != nil {
		return nil, err
	}
	if err := s.Write(ctx, tx, slot.org, slot.kind, ownerID, id, []byte(value)); err != nil {
		return nil, err
	}
	return &id, nil
}

func (s *SecretStore) credentialContext(ctx context.Context, slot credentialSlot, currentID uuid.UUID, value string) (context.Context, uuid.UUID, error) {
	attempt, ok := ctx.Value(credentialAttemptKey{}).(*credentialAttempt)
	if !ok {
		return ctx, uuid.Nil, errors.New("external credential write has no staging transaction")
	}
	slot.org = canonicalOrgID(slot.org)
	attempt.mu.Lock()
	position := credentialPosition{slot: slot, call: attempt.calls[slot]}
	attempt.calls[slot]++
	entry, found := attempt.prepared[position]
	attempt.mu.Unlock()
	if !found || entry.current != currentID || entry.staged.digest != sha256.Sum256([]byte(value)) {
		id := currentID
		if id == uuid.Nil {
			id = NewID()
		}
		return ctx, uuid.Nil, &credentialStageRequest{
			position: position, current: currentID,
			stage: func(ctx context.Context, db *gorm.DB) (preparedCredential, error) {
				ctx, err := s.PrepareWrite(ctx, db, slot.org, slot.kind, id, []byte(value))
				if err != nil {
					return preparedCredential{}, err
				}
				key := stagedSecretKey{org: slot.org, kind: slot.kind, id: id}
				staged, ok := ctx.Value(key).(stagedSecret)
				if !ok {
					return preparedCredential{}, errors.New("external credential staging returned no reference")
				}
				return preparedCredential{current: currentID, id: id, staged: staged}, nil
			},
		}
	}
	key := stagedSecretKey{org: slot.org, kind: slot.kind, id: entry.id}
	return context.WithValue(ctx, key, entry.staged), entry.id, nil
}
