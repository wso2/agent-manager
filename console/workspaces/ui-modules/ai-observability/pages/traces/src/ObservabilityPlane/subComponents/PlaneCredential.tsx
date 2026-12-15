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
import { agentManagerHost } from "../planeForm";
import { CopyBox } from "./CopyBox";

const ENV_NAME = "OBSERVABILITY_QUERY_CREDENTIAL";
const START = "docker compose up -d --wait";
const RESTART = "docker compose up -d --wait --force-recreate observability-query";
const IDP_LINES = [
  "query.key-manager-issuer: <your identity provider's issuer>",
  "query.key-manager-audience: <the audiences Agent Manager accepts from it>",
].join("\n");

interface PlaneCredentialProps {
  credential: string;
  /** The plane runs already, with the credential this one replaces. */
  replaces?: boolean;
}

const Text = ({ children }: { children: ReactNode }) => (
  <Typography variant="body2" color="text.secondary">
    {children}
  </Typography>
);

/**
 * A plane's credential, shown once, and how the plane's Compose folder takes it. It lives only
 * in the page's memory: leaving the page drops it.
 */
export function PlaneCredential({ credential, replaces = false }: PlaneCredentialProps) {
  return (
    <Stack spacing={1.5}>
      <Alert severity="warning">
        Copy the credential now. It is shown only once, and it is gone when you leave this page.
      </Alert>
      <CopyBox display={credential} label="credential" />
      <Text>
        On your plane&apos;s machine, put this line in the .env file of the observability folder
        {replaces ? ", in place of the old one" : ""}:
      </Text>
      <CopyBox
        display={`${ENV_NAME}=<the credential above>`}
        copyValue={`${ENV_NAME}=${credential}`}
        label=".env line"
      />
      {!replaces && (
        <>
          <Text>
            In observability.yaml, beside the folder, set Agent Manager&apos;s host and your
            ClickHouse:
          </Text>
          <CopyBox
            display={`query.core-host: ${agentManagerHost()}\nclickhouse.url: <your ClickHouse's URL>`}
            label="observability.yaml lines"
          />
          <Text>
            If users sign in to Agent Manager through an identity provider (auth.mode: idp in its
            amp.yaml), add these too, with the same issuer and audiences as Agent Manager uses:
          </Text>
          <CopyBox display={IDP_LINES} label="identity provider lines" />
        </>
      )}
      <Text>{replaces ? "Then restart observability-query there:" : "Then start the plane there:"}</Text>
      <CopyBox display={replaces ? RESTART : START} label={replaces ? "restart command" : "start command"} />
      {!replaces && <Text>If it runs already, use {RESTART} instead.</Text>}
    </Stack>
  );
}
