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
import { TextInput } from "@agent-management-platform/views";
import type {
  ShadowProviderSpec,
  ShadowRunnerScanResponse,
} from "@agent-management-platform/types";
import { buildScanCommand, type ScanCommandInput, type ScanCommandOptions } from "../scanCommand";

/** The AI-enhanced detection switch. */
export function ScanOptions({
  aiReview,
  onChange,
  disabled,
}: ScanCommandOptions & {
  onChange: (next: ScanCommandOptions) => void;
  disabled?: boolean;
}) {
  return (
    <FormControlLabel
      disabled={disabled}
      control={
        <Switch checked={aiReview} onChange={(e) => onChange({ aiReview: e.target.checked })} />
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
  );
}

/**
 * The scan command, one option per line. It has a copy button only once the
 * scan is issued: before that its scan ID and image are placeholders.
 */
export function ScanCommandText({ command, issued }: { command: string; issued: boolean }) {
  return (
    <TextInput
      value={command}
      multiline
      fullWidth
      copyable={issued}
      copyTooltipText="Copy command"
      slotProps={{
        input: { readOnly: true, sx: { fontFamily: "monospace", fontSize: "0.8125rem" } },
        htmlInput: { "aria-label": "Scan command" },
      }}
    />
  );
}

/** What to tell the user once the command is issued. */
export function IssuedNotice() {
  return (
    <Alert severity="info">
      Run it in a terminal. The scan shows as Waiting for results until you upload the results
      file it saves, from the scan&apos;s row on the Scans tab or the scan&apos;s page.
    </Alert>
  );
}

/**
 * The scan command of a GitHub platform, next to its form. It follows the
 * form until the platform is saved; then it shows the issued command.
 */
export function ScanCommandPanel({
  spec,
  draft,
  aiReview,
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
  const options = { aiReview };
  return (
    <Card variant="outlined">
      <CardContent>
        <Stack spacing={2}>
          <Typography variant="subtitle1">Scan command</Typography>
          <Typography variant="body2" color="text.secondary">
            The rules report an agent only when they prove it. Choose what happens to the matches
            they cannot prove.
          </Typography>
          <ScanOptions {...options} onChange={onChange} disabled={disabled || !!issued} />
          <ScanCommandText
            command={buildScanCommand(spec, draft, options, issued ?? undefined)}
            issued={!!issued}
          />
          {issued ? (
            <IssuedNotice />
          ) : (
            <Typography variant="caption" color="text.secondary">
              Updates as you fill the form. The scan ID and scanner image are filled in when you
              save.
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
