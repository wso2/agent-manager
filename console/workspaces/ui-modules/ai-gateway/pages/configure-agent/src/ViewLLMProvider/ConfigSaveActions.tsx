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

import React from "react";
import { Button, Stack } from "@wso2/oxygen-ui";

export interface ConfigSaveActionsProps {
  /** Drops the edits and leaves for the config listing. */
  onCancel: () => void;
  onSave: () => void;
  saving: boolean;
  /** Something the save would send is invalid, such as an empty name. */
  invalid: boolean;
}

/** Cancel and Save, shown while the config has unsaved edits. */
export const ConfigSaveActions: React.FC<ConfigSaveActionsProps> = ({
  onCancel,
  onSave,
  saving,
  invalid,
}) => (
  <Stack direction="row" spacing={1}>
    <Button variant="outlined" size="small" onClick={onCancel}>
      Cancel
    </Button>
    <Button variant="contained" size="small" onClick={onSave} disabled={saving || invalid}>
      {saving ? "Saving…" : "Save"}
    </Button>
  </Stack>
);
