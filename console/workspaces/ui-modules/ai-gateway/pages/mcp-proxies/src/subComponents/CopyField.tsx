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

import { useId } from "react";
import { monospaceInputSx } from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";

/** An address or path shown read-only, with a copy button. */
export function CopyField({ label, value }: { label: string; value: string }) {
  // TextInput derives its id from the label, which fields on one page can share.
  const id = useId();
  return (
    <TextInput
      id={id}
      label={label}
      size="small"
      fullWidth
      value={value}
      copyable
      copyTooltipText={`Copy ${label}`}
      slotProps={{ input: { readOnly: true } }}
      sx={monospaceInputSx}
    />
  );
}
