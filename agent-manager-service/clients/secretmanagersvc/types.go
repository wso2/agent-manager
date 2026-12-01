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

package secretmanagersvc

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ErrSecretNotFound is returned when a secret does not exist.
var ErrSecretNotFound = errors.New("secret not found")

// ErrNotManaged is returned when attempting to delete a secret not managed by this client.
var ErrNotManaged = errors.New("secret not managed by this client")

// ErrMetadataNotFound is returned when secret metadata does not exist.
var ErrMetadataNotFound = errors.New("secret metadata not found")

// ErrNotSupported is returned when an operation is not supported by the provider.
var ErrNotSupported = errors.New("operation not supported by this provider")

// ErrReferenceNameTaken is returned when a secret cannot be created because its
// SecretReference name is already taken by a reference the secret API cannot see
// or update — one created outside this client, directly as a SecretReference.
// The caller can delete that reference and create the secret again.
var ErrReferenceNameTaken = errors.New("secret reference name is taken by a reference this client cannot manage")

// SecretMetadata contains metadata for a secret.
type SecretMetadata struct {
	// ManagedBy identifies who manages this secret.
	// Used to prevent accidental deletion of secrets created outside this client.
	ManagedBy string `json:"managedBy,omitempty"`

	// Labels are optional key-value pairs for additional metadata.
	Labels map[string]string `json:"labels,omitempty"`
}

// SecretInfo contains information about a secret without the actual values.
type SecretInfo struct {
	// ID is the unique identifier for the secret (e.g., secretReferenceName).
	ID string `json:"id"`

	// Name is the logical name of the secret.
	Name string `json:"name,omitempty"`

	// Keys is the list of keys available in the secret (without values).
	Keys []string `json:"keys,omitempty"`

	// Labels are optional key-value pairs for additional metadata.
	Labels map[string]string `json:"labels,omitempty"`

	// CreatedAt is the timestamp when the secret was created.
	CreatedAt string `json:"createdAt,omitempty"`
}

// StoreConfig holds configuration for secret store backends.
type StoreConfig struct {
	// Provider is the name of the provider to use (e.g., "inhouse").
	Provider string `json:"provider"`

	// DB and Secrets back a provider that keeps secrets in the agent manager
	// database (the in-house provider). Other providers ignore them.
	DB      *gorm.DB   `json:"-"`
	Secrets SecretRows `json:"-"`
}

// SecretRows is the database secret store: rows of the secrets table, whose
// values go through the deployment's vault. repositories.SecretStore
// implements it.
type SecretRows interface {
	// Write stores value as the secret id, creating the row when absent.
	Write(ctx context.Context, tx *gorm.DB, orgID, ownerKind string, ownerID, id uuid.UUID, value []byte) error
	// Read returns the secret's value; found is false when there is no such row.
	Read(ctx context.Context, tx *gorm.DB, id uuid.UUID) (value []byte, found bool, err error)
	// Delete removes the secret. A missing row is a no-op.
	Delete(ctx context.Context, tx *gorm.DB, id uuid.UUID) error
}
