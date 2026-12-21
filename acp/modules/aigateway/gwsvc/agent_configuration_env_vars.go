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
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
)

// buildEnvironmentVariables generates environment variable templates from config name.
// If overrides are provided, user-supplied names take precedence over auto-generated ones.
// Validates all names using ValidateEnvironmentVariableName.
func (s *agentConfigurationService) buildEnvironmentVariables(configName string, overrides []gwmodels.EnvironmentVariableConfig) ([]EnvConfigTemplate, error) {
	// Sanitize: Replace any character not in A-Za-z0-9_ with '_'
	prefix := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, configName)

	// Convert to uppercase
	prefix = strings.ToUpper(prefix)

	// If prefix starts with a digit, prepend underscore
	if len(prefix) > 0 && prefix[0] >= '0' && prefix[0] <= '9' {
		prefix = "_" + prefix
	}

	// Known keys with their secrets flag and auto-generated name
	type keyMeta struct {
		isSecret bool
		autoName string
	}
	knownKeys := map[string]keyMeta{
		"url":    {isSecret: false, autoName: fmt.Sprintf("%s_URL", prefix)},
		"apikey": {isSecret: true, autoName: fmt.Sprintf("%s_API_KEY", prefix)},
	}

	// Build override map from user input; reject unknown keys
	overrideMap := make(map[string]string)
	seen := make(map[string]bool)
	for _, ov := range overrides {
		if _, known := knownKeys[ov.Key]; !known {
			return nil, fmt.Errorf("unknown environment variable key %q: must be one of url, apikey", ov.Key)
		}
		if seen[ov.Key] {
			return nil, fmt.Errorf("duplicate environment variable key %q", ov.Key)
		}
		seen[ov.Key] = true
		overrideMap[ov.Key] = ov.Name
	}

	// Determine final name for each key (override wins, then auto-generate).
	// Iterate in a fixed order so the returned slice is deterministic.
	keyOrder := []string{"url", "apikey"}
	envConfigTemplates := make([]EnvConfigTemplate, 0, len(knownKeys))
	usedNames := make(map[string]string) // name -> key, for duplicate detection
	for _, key := range keyOrder {
		meta := knownKeys[key]
		name := meta.autoName
		if customName, ok := overrideMap[key]; ok {
			name = customName
		}
		if err := gwutil.ValidateEnvironmentVariableName(name); err != nil {
			return nil, fmt.Errorf("invalid environment variable name %q for key %q: %w", name, key, err)
		}
		if conflictKey, exists := usedNames[name]; exists {
			return nil, fmt.Errorf("duplicate environment variable name %q for keys %q and %q", name, conflictKey, key)
		}
		usedNames[name] = key
		envConfigTemplates = append(envConfigTemplates, EnvConfigTemplate{
			Key:      key,
			Name:     name,
			IsSecret: meta.isSecret,
			Value:    "",
		})
	}

	return envConfigTemplates, nil
}

// varNamesToOverrides converts a key→name map to a slice of EnvironmentVariableConfig.
// Used when passing existing DB names as overrides to buildEnvironmentVariables.
func varNamesToOverrides(names map[string]string) []gwmodels.EnvironmentVariableConfig {
	if len(names) == 0 {
		return nil
	}
	overrides := make([]gwmodels.EnvironmentVariableConfig, 0, len(names))
	for key, name := range names {
		overrides = append(overrides, gwmodels.EnvironmentVariableConfig{Key: key, Name: name})
	}
	return overrides
}

// loadExistingVarNames loads the variable key→name mapping from DB for a config.
// Names are config-level (identical across all environments). The first occurrence per key
// is used; a warning is logged if divergence is detected (indicates a data integrity problem).
func (s *agentConfigurationService) loadExistingVarNames(ctx context.Context, configUUID uuid.UUID) (map[string]string, error) {
	vars, err := s.envVariableRepo.ListByConfig(ctx, configUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to load existing variable names: %w", err)
	}
	return s.variableNameMap(configUUID, vars), nil
}

func (s *agentConfigurationService) variableNameMap(configUUID uuid.UUID, vars []gwmodels.AgentEnvConfigVariable) map[string]string {
	result := make(map[string]string)
	for _, v := range vars {
		if existing, already := result[v.VariableKey]; already {
			if existing != v.VariableName {
				s.logger.Warn(
					"environment variable name diverged across environments — using first-occurrence value",
					"configUUID", configUUID,
					"key", v.VariableKey,
					"firstValue", existing,
					"divergedValue", v.VariableName,
				)
			}
		} else {
			result[v.VariableKey] = v.VariableName
		}
	}
	return result
}

// dedupeEnvVariablesByKey collapses per-environment DB rows into config-level entries.
// Rows are stored per-environment but the variable name is config-level — agent source code
// reads url/apikey by the same env var name regardless of which provider is bound to a given
// environment. First occurrence per key wins.
func (s *agentConfigurationService) dedupeEnvVariablesByKey(configUUID uuid.UUID, vars []gwmodels.AgentEnvConfigVariable) []gwmodels.EnvironmentVariableConfig {
	seen := make(map[string]string)
	result := make([]gwmodels.EnvironmentVariableConfig, 0, len(vars))
	for _, v := range vars {
		if existing, already := seen[v.VariableKey]; already {
			if existing != v.VariableName {
				s.logger.Warn(
					"environment variable name differs across environments — using first-occurrence value",
					"configUUID", configUUID,
					"key", v.VariableKey,
					"firstValue", existing,
					"otherValue", v.VariableName,
				)
			}
			continue
		}
		seen[v.VariableKey] = v.VariableName
		result = append(result, gwmodels.EnvironmentVariableConfig{Name: v.VariableName, Key: v.VariableKey})
	}
	return result
}
