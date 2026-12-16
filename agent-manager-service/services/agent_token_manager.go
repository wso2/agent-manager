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

package services

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"sync"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// AgentTokenManagerService serves the public keys of amp-api's signing key.
type AgentTokenManagerService interface {
	// GetJWKS returns the JSON Web Key Set for token verification
	GetJWKS(ctx context.Context) (*apiv1.JWKS, error)
}

// KeyPair holds a private/public RSA key pair with its metadata
type KeyPair struct {
	KeyID      string
	Algorithm  string
	PrivateKey *rsa.PrivateKey
	PublicKey  *rsa.PublicKey
}

type agentTokenManagerService struct {
	config config.JWTSigningConfig
	logger *slog.Logger

	// Key management
	keyPairs     map[string]*KeyPair
	activeKeyID  string
	keyPairMutex sync.RWMutex
}

// NewAgentTokenManagerService creates a new AgentTokenManagerService instance
func NewAgentTokenManagerService(
	cfg config.JWTSigningConfig,
	logger *slog.Logger,
) (AgentTokenManagerService, error) {
	service := &agentTokenManagerService{
		config:      cfg,
		logger:      logger,
		keyPairs:    make(map[string]*KeyPair),
		activeKeyID: cfg.ActiveKeyID,
	}

	// Load keys on initialization
	if err := service.loadKeys(); err != nil {
		return nil, fmt.Errorf("failed to load signing keys: %w", err)
	}

	return service, nil
}

// loadKeys loads RSA key pairs from configured paths
func (s *agentTokenManagerService) loadKeys() error {
	s.keyPairMutex.Lock()
	defer s.keyPairMutex.Unlock()

	// Load private key for signing
	privateKeyPEM, err := os.ReadFile(s.config.PrivateKeyPath)
	if err != nil {
		return fmt.Errorf("failed to read private key file: %w", err)
	}

	privateKeyBlock, _ := pem.Decode(privateKeyPEM)
	if privateKeyBlock == nil {
		return fmt.Errorf("failed to decode private key PEM")
	}

	var privateKey *rsa.PrivateKey
	// Try PKCS#1 format first
	privateKey, err = x509.ParsePKCS1PrivateKey(privateKeyBlock.Bytes)
	if err != nil {
		// Try PKCS#8 format
		key, err := x509.ParsePKCS8PrivateKey(privateKeyBlock.Bytes)
		if err != nil {
			return fmt.Errorf("failed to parse private key: %w", err)
		}
		var ok bool
		privateKey, ok = key.(*rsa.PrivateKey)
		if !ok {
			return fmt.Errorf("private key is not RSA")
		}
	}

	// Load public keys from JSON configuration
	if err := s.loadPublicKeysFromJSON(); err != nil {
		return fmt.Errorf("failed to load public keys from JSON: %w", err)
	}

	// Set the active key's private key
	if keyPair, ok := s.keyPairs[s.activeKeyID]; ok {
		keyPair.PrivateKey = privateKey
	} else {
		return fmt.Errorf("active key ID %s not found in loaded public keys", s.activeKeyID)
	}

	s.logger.Info("Successfully loaded JWT signing keys", "activeKeyID", s.activeKeyID, "totalKeys", len(s.keyPairs))
	return nil
}

// loadPublicKeysFromJSON loads multiple public keys from a JSON configuration file
func (s *agentTokenManagerService) loadPublicKeysFromJSON() error {
	configData, err := os.ReadFile(s.config.PublicKeysConfigPath)
	if err != nil {
		return fmt.Errorf("failed to read public keys config file: %w", err)
	}

	var keysConfig config.PublicKeysConfig
	if err := json.Unmarshal(configData, &keysConfig); err != nil {
		return fmt.Errorf("failed to parse public keys config JSON: %w", err)
	}

	if len(keysConfig.Keys) == 0 {
		return fmt.Errorf("no keys found in public keys configuration")
	}

	// Get the directory of the config file to resolve relative paths
	configDir := filepath.Dir(s.config.PublicKeysConfigPath)

	// Load each public key
	for _, keyConfig := range keysConfig.Keys {
		// Resolve relative paths based on config file directory
		keyPath := keyConfig.PublicKeyPath
		if !filepath.IsAbs(keyPath) {
			keyPath = filepath.Join(configDir, keyPath)
		}
		publicKey, err := s.loadPublicKey(keyPath)
		if err != nil {
			s.logger.Warn("Failed to load public key, skipping",
				"kid", keyConfig.Kid,
				"path", keyPath,
				"error", err)
			continue
		}

		keyPair := &KeyPair{
			KeyID:      keyConfig.Kid,
			Algorithm:  keyConfig.Algorithm,
			PublicKey:  publicKey,
			PrivateKey: nil, // Will be set for active key in loadKeys()
		}
		s.keyPairs[keyConfig.Kid] = keyPair
		s.logger.Info("Loaded public key", "kid", keyConfig.Kid, "description", keyConfig.Description)
	}

	if len(s.keyPairs) == 0 {
		return fmt.Errorf("failed to load any public keys from configuration")
	}

	return nil
}

// loadPublicKey loads a single RSA public key from a PEM file
func (s *agentTokenManagerService) loadPublicKey(path string) (*rsa.PublicKey, error) {
	publicKeyPEM, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read public key file: %w", err)
	}

	publicKeyBlock, _ := pem.Decode(publicKeyPEM)
	if publicKeyBlock == nil {
		return nil, fmt.Errorf("failed to decode public key PEM")
	}

	var publicKey *rsa.PublicKey
	// Try parsing as PKIX/SubjectPublicKeyInfo format first
	pubKey, err := x509.ParsePKIXPublicKey(publicKeyBlock.Bytes)
	if err != nil {
		// Try PKCS#1 format
		publicKey, err = x509.ParsePKCS1PublicKey(publicKeyBlock.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed to parse public key: %w", err)
		}
	} else {
		var ok bool
		publicKey, ok = pubKey.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("public key is not RSA")
		}
	}

	return publicKey, nil
}

// GetJWKS returns the JSON Web Key Set containing all public keys
func (s *agentTokenManagerService) GetJWKS(ctx context.Context) (*apiv1.JWKS, error) {
	s.keyPairMutex.RLock()
	defer s.keyPairMutex.RUnlock()

	keys := make([]apiv1.JWK, 0, len(s.keyPairs))

	for keyID, keyPair := range s.keyPairs {
		jwk := apiv1.JWK{
			Kty: "RSA",
			Alg: keyPair.Algorithm,
			Use: "sig",
			Kid: keyID,
			N:   base64.RawURLEncoding.EncodeToString(keyPair.PublicKey.N.Bytes()),
			E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(keyPair.PublicKey.E)).Bytes()),
		}
		keys = append(keys, jwk)
	}

	return &apiv1.JWKS{
		Keys: keys,
	}, nil
}
