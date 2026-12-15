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
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CircularProgress,
  Collapse,
  Grid,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import {
  extractServerErrorMessage,
  useAgentSetup,
  useConnectObservabilityPlane,
  useObservabilityPlane,
} from "@agent-management-platform/api-client";
import {
  StepNumberBadge,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap, type ObservabilityPlaneAddresses } from "@agent-management-platform/types";
import {
  PageLayout,
  TextInput,
  useFormValidation,
  useReturnTo,
} from "@agent-management-platform/views";
import { prefersReducedMotion } from "../../subComponents/spanTree/motion";
import {
  cleanAddresses,
  EMPTY_PLANE_ADDRESSES,
  PLANE_ADDRESS_MAX_LENGTH,
  PLANE_FIELD_ORDER,
  PLANE_FIELDS,
  planeAddressesSchema,
  SWITCH_NOTE,
} from "../planeForm";
import { PlaneCredential } from "./PlaneCredential";

/** How often step 3 asks whether the plane has called. */
const WAIT_POLL_MS = 3_000;
/** After this long with no call, step 3 says what to check. */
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

/** Connects the organization's own plane, in three steps on one page. */
export function ConnectPlane() {
  const { orgId = "" } = useParams();
  const navigate = useNavigate();
  const planeHref = generatePath(absoluteRouteMap.children.org.children.observabilityPlane.path, {
    orgId,
  });
  const backHref = useReturnTo(planeHref);
  const setup = useAgentSetup();
  const connect = useConnectObservabilityPlane();
  const { errors, validateForm, validateField, setFieldError } =
    useFormValidation(planeAddressesSchema);

  const [values, setValues] = useState<ObservabilityPlaneAddresses>(EMPTY_PLANE_ADDRESSES);
  const [submitted, setSubmitted] = useState(false);
  const [submitError, setSubmitError] = useState<string>();
  // Shown once: kept only in this page's state, gone when the admin leaves it.
  const [credential, setCredential] = useState<string>();

  const plane = useObservabilityPlane(!!credential, WAIT_POLL_MS);
  const connected = !!credential && plane.data?.connected === true;
  const slow = useAfter(SLOW_AFTER_MS, !!credential && !connected);
  const isDirty = !credential && PLANE_FIELD_ORDER.some((f) => values[f].trim() !== "");
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);
  const locked = connect.isPending || !!credential;
  const motion = prefersReducedMotion() ? 0 : "auto";

  // An organization that has its own plane already has nothing to connect.
  if (!submitted && setup.data?.plane === "own") return <Navigate to={planeHref} replace />;

  const onChange =
    (field: keyof ObservabilityPlaneAddresses) => (e: ChangeEvent<HTMLInputElement>) => {
      setValues({ ...values, [field]: e.target.value });
      if (submitted) setFieldError(field, validateField(field, e.target.value));
    };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setSubmitted(true);
    if (!validateForm(values)) return;
    setSubmitError(undefined);
    connect.mutate(cleanAddresses(values), {
      onSuccess: (answer) => setCredential(answer.credential),
      onError: (err) =>
        setSubmitError(
          extractServerErrorMessage(err) ??
            "Couldn't connect the plane. Check the addresses and try again.",
        ),
    });
  };

  return (
    <PageLayout
      title="Connect your own observability plane"
      backHref={backHref}
      backLabel="Back to observability plane"
      disableIcon
    >
      <Stack spacing={3}>
        <Alert severity="info">{SWITCH_NOTE}</Alert>

        <Step n={1} title="Your plane's addresses">
          <Box component="form" noValidate onSubmit={onSubmit}>
            <Grid container spacing={2}>
              {PLANE_FIELD_ORDER.map((field) => (
                <Grid key={field} size={{ xs: 12, xl: 8 }}>
                  <TextInput
                    id={`plane-${field}`}
                    label={PLANE_FIELDS[field].label}
                    placeholder={PLANE_FIELDS[field].placeholder}
                    value={values[field]}
                    onChange={onChange(field)}
                    error={!!errors[field]}
                    helperText={errors[field] ?? PLANE_FIELDS[field].hint}
                    maxLength={PLANE_ADDRESS_MAX_LENGTH}
                    hideCharacterCount={values[field].length < PLANE_ADDRESS_MAX_LENGTH - 100}
                    disabled={locked}
                  />
                </Grid>
              ))}
              {submitError && (
                <Grid size={{ xs: 12, xl: 8 }}>
                  <Alert severity="error">{submitError}</Alert>
                </Grid>
              )}
              {!credential && (
                <Grid size={{ xs: 12 }}>
                  <Stack direction="row" spacing={1} justifyContent="flex-start">
                    <Button
                      variant="outlined"
                      onClick={() => allowNavigation(() => navigate(backHref))}
                      disabled={connect.isPending}
                    >
                      Cancel
                    </Button>
                    <Button type="submit" variant="contained" disabled={connect.isPending}>
                      {connect.isPending ? "Connecting..." : "Connect plane"}
                    </Button>
                  </Stack>
                </Grid>
              )}
            </Grid>
          </Box>
        </Step>
      </Stack>

      {/* The gap sits inside the Collapse, so it opens with the steps. */}
      <Collapse in={!!credential} timeout={motion} unmountOnExit>
        <Stack spacing={3} sx={{ pt: 3 }}>
          <Step n={2} title="Start your plane with its credential">
            {credential && <PlaneCredential credential={credential} />}
          </Step>

          <Step n={3} title="Wait for your plane to call">
            {connected ? (
              <Stack spacing={2} alignItems="flex-start">
                <Alert severity="success">Connected. Your plane called Agent Manager.</Alert>
                <Button variant="contained" onClick={() => navigate(planeHref)}>
                  Done
                </Button>
              </Stack>
            ) : (
              <Stack spacing={2}>
                <Stack direction="row" spacing={1.5} alignItems="center">
                  <CircularProgress size={20} aria-label="Waiting for your plane" />
                  <Typography variant="body2" color="text.secondary">
                    Waiting for your plane to call Agent Manager. This page updates by itself.
                  </Typography>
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
                      "Couldn't check whether your plane called."}
                  </Alert>
                )}
                {slow && (
                  <Alert severity="info">
                    Your plane hasn&apos;t called for a minute. On its machine, check that
                    docker compose ps shows observability-query running, that its .env has the
                    credential above, and that it can reach Agent Manager. docker compose logs
                    observability-query says why it can&apos;t sign in.
                  </Alert>
                )}
              </Stack>
            )}
          </Step>
        </Stack>
      </Collapse>
    </PageLayout>
  );
}
