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

import type { ReactNode } from "react";
import { Alert, Stack, Typography } from "@wso2/oxygen-ui";
import { CommandBlock } from "@agent-management-platform/shared-component";
import { CREDENTIAL_ENV, CREDENTIAL_PLACEHOLDER, planeCommands } from "../planeForm";

const Text = ({ children }: { children: ReactNode }) => (
  <Typography variant="body2" color="text.secondary">
    {children}
  </Typography>
);

/**
 * A plane's new credential, shown once, and how its folder takes it in place of an old one. It
 * lives only in the page's memory: leaving the page drops it.
 */
export function NewPlaneCredential({ credential }: { credential: string }) {
  const shown = planeCommands(CREDENTIAL_PLACEHOLDER);
  return (
    <Stack spacing={1.5}>
      <Alert severity="warning">
        Copy the credential now. It is shown only once, and it is gone when you leave this page.
      </Alert>
      <CommandBlock display={credential} copyLabel="credential" language="text" />
      <Text>
        On your plane&apos;s machine, in the observability folder&apos;s .env, replace the line
        with:
      </Text>
      <CommandBlock
        display={`${CREDENTIAL_ENV}=${CREDENTIAL_PLACEHOLDER}`}
        copyValue={`${CREDENTIAL_ENV}=${credential}`}
        copyLabel=".env line"
        language="text"
      />
      <Text>Then restart observability-query there:</Text>
      <CommandBlock display={shown.restart} copyLabel="restart command" />
    </Stack>
  );
}
