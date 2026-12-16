/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { IconButton, InputAdornment } from "@wso2/oxygen-ui";
import { Edit } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import { INPUT_LIMITS } from "@agent-management-platform/types";

interface ConfigNameSectionProps {
  value: string;
  /** Receives the new name. The caller is responsible for marking it edited. */
  onChange: (value: string) => void;
  /** False while the name is the generated one; the user unlocks it with the edit icon. */
  editable: boolean;
  onEdit: () => void;
  placeholder?: string;
}

/**
 * The configuration's name, shared by the LLM and MCP agent-config create
 * drawers. It is generated from the provider or server name and read-only until
 * the user chooses to change it, like the agent handle on agent creation.
 */
export function ConfigNameSection({
  value,
  onChange,
  editable,
  onEdit,
  placeholder,
}: ConfigNameSectionProps) {
  return (
    <TextInput
      label="Configuration name"
      maxLength={INPUT_LIMITS.NAME}
      hideCharacterCount={!editable || value.length < INPUT_LIMITS.NAME}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      placeholder={placeholder}
      helperText={editable ? "Unique within this agent" : undefined}
      slotProps={{
        htmlInput: { readOnly: !editable },
        input: {
          endAdornment: !editable && (
            <InputAdornment position="end">
              <IconButton
                size="small"
                aria-label="Edit configuration name"
                onClick={onEdit}
              >
                <Edit size={16} />
              </IconButton>
            </InputAdornment>
          ),
        },
      }}
    />
  );
}
