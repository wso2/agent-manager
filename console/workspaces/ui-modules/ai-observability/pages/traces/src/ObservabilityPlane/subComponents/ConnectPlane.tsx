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

import { useEffect, useState, type ChangeEvent, type FormEvent, type ReactNode } from "react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CircularProgress,
  Grid,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, ChevronRight } from "@wso2/oxygen-ui-icons-react";
import {
  extractServerErrorMessage,
  useConnectObservabilityPlane,
  useObservabilityPlane,
  useObservabilityPlaneMoved,
} from "@agent-management-platform/api-client";
import {
  CommandBlock,
  StepNumberBadge,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  type ConnectObservabilityPlaneRequest,
} from "@agent-management-platform/types";
import {
  PageLayout,
  TextInput,
  useFormValidation,
  useReturnTo,
} from "@agent-management-platform/views";
import {
  cleanPlane,
  CREDENTIAL_ENV,
  CREDENTIAL_PLACEHOLDER,
  EMPTY_PLANE,
  gatewayFromOtlp,
  MOVE_NOTE,
  PLANE_ADDRESS_MAX_LENGTH,
  PLANE_FIELD_ORDER,
  PLANE_FIELDS,
  PLANE_NAME_MAX_LENGTH,
  planeCommands,
  planeSchema,
} from "../planeForm";

/** How often step 4 asks whether the plane has connected. */
const WAIT_POLL_MS = 3_000;
/** After this long with no connection, step 4 says what to check. */
export const SLOW_AFTER_MS = 60_000;

const Step = ({ n, title, children }: { n: number; title: string; children: ReactNode }) => (
  <Card variant="outlined">
    <CardContent>
      <Stack spacing={2}>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
          <StepNumberBadge stepNumber={n} />
          <Typography variant="h6" component="h2">
            {title}
          </Typography>
        </Box>
        {children}
      </Stack>
    </CardContent>
  </Card>
);

const Text = ({ children }: { children: ReactNode }) => (
  <Typography variant="body2" color="text.secondary">
    {children}
  </Typography>
);

/** True once `ms` have passed while `active` holds. */
function useAfter(ms: number, active: boolean): boolean {
  const [passed, setPassed] = useState(false);
  useEffect(() => {
    if (!active) return undefined;
    const timer = setTimeout(() => setPassed(true), ms);
    return () => clearTimeout(timer);
  }, [active, ms]);
  return active && passed;
}

/** Connects the organization's own plane, in four steps on one page. */
export function ConnectPlane() {
  const { orgId = "" } = useParams();
  const navigate = useNavigate();
  const planeMoved = useObservabilityPlaneMoved();
  const planeHref = generatePath(absoluteRouteMap.children.org.children.observabilityPlane.path, {
    orgId,
  });
  const backHref = useReturnTo(planeHref);
  const connect = useConnectObservabilityPlane();
  const { errors, validateForm, validateField, setFieldError } = useFormValidation(planeSchema);

  const [values, setValues] = useState<ConnectObservabilityPlaneRequest>(EMPTY_PLANE);
  // The gateways' address follows the agents' one until the admin types their own.
  const [gatewayTyped, setGatewayTyped] = useState(false);
  // Fills the observability.yaml lines only: ACP doesn't take it.
  const [clickhouseUrl, setClickhouseUrl] = useState("");
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [submitError, setSubmitError] = useState<string>();
  // Shown once: kept only in this page's state, gone when the admin leaves it.
  const [credential, setCredential] = useState<string>();

  const plane = useObservabilityPlane(!!credential, WAIT_POLL_MS);
  const connected = !!credential && plane.data?.connected === true && plane.data.serving;
  const slow = useAfter(SLOW_AFTER_MS, !!credential && !connected);
  const isDirty =
    !credential && [...Object.values(values), clickhouseUrl].some((v) => v.trim() !== "");
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);
  const locked = connect.isPending || !!credential;
  const shown = planeCommands(clickhouseUrl);

  // Once the plane serves the organization, the setup's addresses and span keys are the plane's.
  useEffect(() => {
    if (connected) void planeMoved();
  }, [connected, planeMoved]);

  const onChange =
    (field: keyof ConnectObservabilityPlaneRequest) => (e: ChangeEvent<HTMLInputElement>) => {
      const value = e.target.value;
      const next = { ...values, [field]: value };
      if (field === "gatewayOtlpEndpoint") setGatewayTyped(value.trim() !== "");
      const follows = field === "otlpEndpoint" && !gatewayTyped;
      if (follows) next.gatewayOtlpEndpoint = gatewayFromOtlp(value);
      setValues(next);
      if (submitted) {
        setFieldError(field, validateField(field, value));
        if (follows) {
          setFieldError(
            "gatewayOtlpEndpoint",
            validateField("gatewayOtlpEndpoint", next.gatewayOtlpEndpoint),
          );
        }
      }
    };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setSubmitted(true);
    if (!validateForm(values)) return;
    setSubmitError(undefined);
    connect.mutate(cleanPlane(values), {
      onSuccess: (answer) => setCredential(answer.credential),
      onError: (err) =>
        setSubmitError(
          extractServerErrorMessage(err) ??
            "Couldn't connect the plane. Check the addresses and try again.",
        ),
    });
  };

  const input = (
    field: keyof ConnectObservabilityPlaneRequest,
    label: string,
    hint: string,
    max: number,
    placeholder?: string,
  ) => (
    <Grid key={field} size={{ xs: 12, xl: 8 }}>
      <TextInput
        id={`plane-${field}`}
        label={label}
        placeholder={placeholder}
        value={values[field]}
        onChange={onChange(field)}
        error={!!errors[field]}
        helperText={errors[field] ?? hint}
        maxLength={max}
        hideCharacterCount={values[field].length < max - 20}
        disabled={locked}
      />
    </Grid>
  );

  return (
    <PageLayout
      title="Connect your own observability plane"
      backHref={backHref}
      backLabel="Back to observability plane"
      disableIcon
    >
      <Stack spacing={3}>
        <Alert severity="info">{MOVE_NOTE}</Alert>

        <Step n={1} title="Download">
          <Text>
            The release&apos;s Docker Compose bundle carries the plane in its observability folder.
            It pulls the observability-controller and OpenTelemetry collector images. The trace
            store is your organization&apos;s own ClickHouse.
          </Text>
          {shown.download && (
            <CommandBlock display={shown.download} copyLabel="download command" />
          )}
        </Step>

        <Step n={2} title="Configure">
          <Box component="form" noValidate onSubmit={onSubmit}>
            <Grid container spacing={2}>
              {input(
                "name",
                "Name",
                "A name your admins know the plane by.",
                PLANE_NAME_MAX_LENGTH,
                "e.g. Acme EU plane",
              )}
              {PLANE_FIELD_ORDER.map((field) =>
                input(
                  field,
                  PLANE_FIELDS[field].label,
                  PLANE_FIELDS[field].hint,
                  PLANE_ADDRESS_MAX_LENGTH,
                  PLANE_FIELDS[field].placeholder,
                ),
              )}
              <Grid size={{ xs: 12, xl: 8 }}>
                <TextInput
                  id="plane-clickhouseUrl"
                  label="Your ClickHouse's URL (optional)"
                  placeholder="e.g. https://clickhouse.example.com:8443"
                  value={clickhouseUrl}
                  onChange={(e: ChangeEvent<HTMLInputElement>) => setClickhouseUrl(e.target.value)}
                  helperText="The trace store's HTTP(S) URL, as the plane reaches it. It only fills in the observability.yaml lines below; ACP doesn't keep it."
                  maxLength={PLANE_ADDRESS_MAX_LENGTH}
                  hideCharacterCount
                />
              </Grid>
              {submitError && (
                <Grid size={{ xs: 12, xl: 8 }}>
                  <Alert severity="error">{submitError}</Alert>
                </Grid>
              )}
              {!credential && (
                <Grid size={{ xs: 12 }}>
                  <Stack direction="row" spacing={1}>
                    <Button
                      variant="outlined"
                      onClick={() => allowNavigation(() => navigate(backHref))}
                      disabled={connect.isPending}
                    >
                      Cancel
                    </Button>
                    <Button type="submit" variant="contained" disabled={connect.isPending}>
                      {connect.isPending ? "Creating..." : "Create credential"}
                    </Button>
                  </Stack>
                </Grid>
              )}
            </Grid>
          </Box>
          {credential && (
            <Stack spacing={1.5}>
              <Alert severity="warning">
                Copy the credential now. It is shown only once, and it is gone when you leave this
                page.
              </Alert>
              <CommandBlock display={credential} copyLabel="credential" language="text" />
              <Text>In the observability folder, make .env:</Text>
              <CommandBlock display={shown.env} copyLabel=".env command" />
              <Text>
                Then add this line to .env in an editor, so the credential stays out of your shell
                history:
              </Text>
              <CommandBlock
                display={`${CREDENTIAL_ENV}=${CREDENTIAL_PLACEHOLDER}`}
                copyValue={`${CREDENTIAL_ENV}=${credential}`}
                copyLabel=".env line"
                language="text"
              />
              <Text>
                In observability.yaml, one folder up, set your ClickHouse and how the plane reaches
                this ACP, under the sections the file already has:
              </Text>
              <CommandBlock
                display={shown.yaml}
                copyLabel="observability.yaml lines"
                language="yaml"
              />
              <Text>
                Make the trace store&apos;s logins on your ClickHouse, once, as its admin:
              </Text>
              <CommandBlock display={shown.setupSql} copyLabel="setup SQL commands" />
              <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1 }}>
                <Button
                  variant="text"
                  onClick={() => setAdvancedOpen(!advancedOpen)}
                  startIcon={
                    advancedOpen ? <ChevronDown size={16} /> : <ChevronRight size={16} />
                  }
                  aria-expanded={advancedOpen}
                  sx={{ m: 0.5 }}
                >
                  Advanced setup
                </Button>
                {advancedOpen && (
                  <Stack spacing={1.5} sx={{ px: 2, pb: 2 }}>
                    <Text>
                      If users sign in to ACP through an identity provider, add its issuer and
                      audiences under controller too, the same as ACP uses:
                    </Text>
                    <CommandBlock
                      display={shown.idp}
                      copyLabel="identity provider lines"
                      language="yaml"
                    />
                    <Text>
                      If ACP&apos;s certificate is from a private CA, put the CA&apos;s PEM file in
                      a folder named ca in the observability folder and add:
                    </Text>
                    <CommandBlock display={shown.ca} copyLabel="CA folder line" />
                  </Stack>
                )}
              </Box>
            </Stack>
          )}
          {credential === undefined && (
            <Text>
              {`The credential goes in .env as ${CREDENTIAL_ENV}; the line to copy shows here once it is created.`}
            </Text>
          )}
        </Step>

        <Step n={3} title="Start">
          <CommandBlock display={shown.start} copyLabel="start command" />
        </Step>

        <Step n={4} title="Wait for your plane to connect">
          {!credential && <Text>Create the credential in step 2 first.</Text>}
          {connected && (
            <Stack spacing={2} alignItems="flex-start">
              <Alert severity="success">Connected. Your organization now uses its own plane.</Alert>
              <Button variant="contained" onClick={() => navigate(planeHref)}>
                Done
              </Button>
            </Stack>
          )}
          {credential && !connected && (
            <Stack spacing={2}>
              <Stack direction="row" spacing={1.5} alignItems="center" role="status">
                <CircularProgress size={20} aria-label="Waiting for your plane" />
                <Text>
                  Waiting for your plane to connect to ACP. This updates by itself.
                </Text>
              </Stack>
              {plane.isError && (
                <Alert
                  severity="warning"
                  action={
                    <Button color="inherit" size="small" onClick={() => void plane.refetch()}>
                      Try again
                    </Button>
                  }
                >
                  {extractServerErrorMessage(plane.error) ??
                    "Couldn't check whether your plane connected."}
                </Alert>
              )}
              {slow && (
                <Alert severity="info">
                  Your plane hasn&apos;t connected for a minute. On its machine, check that docker
                  compose ps shows observability-controller running, that .env has the credential
                  above, and that it reaches ACP. docker compose logs
                  observability-controller says why it can&apos;t connect.
                </Alert>
              )}
            </Stack>
          )}
        </Step>
      </Stack>
    </PageLayout>
  );
}
