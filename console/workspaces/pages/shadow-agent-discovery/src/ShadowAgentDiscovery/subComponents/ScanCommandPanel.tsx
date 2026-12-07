/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import {
  Alert,
  Button,
  Card,
  CardContent,
  FormControlLabel,
  Stack,
  Switch,
  Typography,
} from "@wso2/oxygen-ui";
import { CodeBlock } from "@agent-management-platform/shared-component";
import type {
  ShadowProviderSpec,
  ShadowRunnerScanResponse,
} from "@agent-management-platform/types";
import {
  buildScanCommand,
  MASKED_TOKEN,
  type ScanCommandInput,
  type ScanCommandOptions,
} from "../scanCommand";

/** The local time a scan token expires at, or "" for an unreadable date. */
export function expiryTime(expiresAt: string | undefined): string {
  const d = expiresAt ? new Date(expiresAt) : null;
  return d && !Number.isNaN(d.getTime()) ? d.toLocaleTimeString() : "";
}

/** The AI-enhanced detection switch, then the Upload results directly switch. */
export function ScanOptions({
  aiReview,
  directUpload,
  onChange,
  disabled,
}: ScanCommandOptions & {
  onChange: (next: ScanCommandOptions) => void;
  disabled?: boolean;
}) {
  return (
    <Stack spacing={1.5}>
      <FormControlLabel
        disabled={disabled}
        control={
          <Switch
            checked={aiReview}
            onChange={(e) => onChange({ aiReview: e.target.checked, directUpload })}
          />
        }
        label={
          <Stack>
            <Typography variant="body2">AI-enhanced detection</Typography>
            <Typography variant="caption" color="text.secondary">
              Your LLM checks the matches the rules cannot prove. The command asks for your LLM API
              key.
            </Typography>
          </Stack>
        }
      />
      <FormControlLabel
        disabled={disabled}
        control={
          <Switch
            checked={directUpload}
            onChange={(e) => onChange({ aiReview, directUpload: e.target.checked })}
          />
        }
        label={
          <Stack>
            <Typography variant="body2">Upload results directly</Typography>
            <Typography variant="caption" color="text.secondary">
              When the scan ends, the command asks to upload the results with a one-hour token.
            </Typography>
          </Stack>
        }
      />
    </Stack>
  );
}

/**
 * The issued scan token, in a field of its own: shown as dots, and copied with
 * its copy button, to paste when the scan asks for it. The command never holds
 * the token, so it stays out of the shell history, the process list and
 * `docker inspect`.
 */
export function ScanTokenField({ token }: { token: string }) {
  return (
    <Stack spacing={0.5}>
      <Typography variant="body2">Scan token</Typography>
      <CodeBlock
        code={MASKED_TOKEN}
        // The page shows the token as dots; the copy button copies it.
        copyCode={token}
        language="text"
        fieldId="shadow-scan-token"
        analyticsId="shadow-scan-token"
      />
    </Stack>
  );
}

/** What to tell the user once the command is issued. */
export function IssuedNotice({
  issued,
  directUpload,
  later,
}: {
  issued: ShadowRunnerScanResponse;
  directUpload: boolean;
  /** Where a new command comes from. */
  later: string;
}) {
  if (!directUpload || !issued.token) {
    return (
      <Alert severity="info">
        Run it in a terminal. The scan shows as Waiting for results until you upload the results
        file it saves, from the scan&apos;s row on the Scans tab or the scan&apos;s page.
      </Alert>
    );
  }
  const expires = expiryTime(issued.expiresAt);
  return (
    <Alert severity="info">
      Shown once. Run the command in a terminal. When it asks for the scan token, copy the token
      with its copy button and paste it there. It is valid for{" "}
      {expires ? `1 hour, until ${expires}` : "1 hour"}, and only for this scan; after that,{" "}
      {later}, or upload the results file from the scan&apos;s row on the Scans tab or the
      scan&apos;s page.
    </Alert>
  );
}

/**
 * The scan command of a GitHub platform, next to its form.
 * It follows the form until the platform is saved; then it shows the issued
 * command once and, with direct upload, the scan token in its own field, as
 * dots: only that field's copy button holds the real token (which lives only
 * in the caller's state).
 */
export function ScanCommandPanel({
  spec,
  draft,
  aiReview,
  directUpload,
  onChange,
  issued,
  disabled,
  error,
  onRetry,
}: ScanCommandOptions & {
  spec: ShadowProviderSpec;
  /** The settings and endpoints the form would save. */
  draft: ScanCommandInput;
  onChange: (next: ScanCommandOptions) => void;
  issued: ShadowRunnerScanResponse | null;
  disabled?: boolean;
  /** The platform is saved but the command could not be issued. */
  error?: string | null;
  onRetry?: () => void;
}) {
  const options = { aiReview, directUpload };
  return (
    <Card variant="outlined">
      <CardContent>
        <Stack spacing={2}>
          <Typography variant="subtitle1">Scan command</Typography>
          <Typography variant="body2" color="text.secondary">
            The rules publish an agent only when they prove it. Choose what happens to the matches
            they cannot prove.
          </Typography>
          <ScanOptions {...options} onChange={onChange} disabled={disabled || !!issued} />
          <CodeBlock
            code={buildScanCommand(spec, draft, options, issued ?? undefined)}
            language="bash"
            // Placeholders do not run: copy only the issued command.
            showCopyButton={!!issued}
            fieldId="shadow-scan-command"
            analyticsId="shadow-scan-command"
          />
          {issued && directUpload && issued.token && <ScanTokenField token={issued.token} />}
          {issued ? (
            <IssuedNotice
              issued={issued}
              directUpload={directUpload}
              later="get a new one from the connector's Generate command"
            />
          ) : (
            <Typography variant="caption" color="text.secondary">
              Updates as you fill the form.{" "}
              {directUpload
                ? "The scan ID, Agent Manager address and scanner image are filled in when you " +
                  "save, and the scan token is shown under the command."
                : "The scan ID and scanner image are filled in when you save."}
            </Typography>
          )}
          {error && (
            <Alert
              severity="error"
              action={
                onRetry && (
                  <Button color="inherit" size="small" onClick={onRetry} disabled={disabled}>
                    Try again
                  </Button>
                )
              }
            >
              {error}
            </Alert>
          )}
        </Stack>
      </CardContent>
    </Card>
  );
}

export default ScanCommandPanel;
