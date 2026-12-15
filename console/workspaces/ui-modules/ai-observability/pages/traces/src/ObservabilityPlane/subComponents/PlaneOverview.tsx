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

import { useEffect, useState, type ReactNode } from "react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  Chip,
  CircularProgress,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { AlertTriangle, KeyRound, Unplug } from "@wso2/oxygen-ui-icons-react";
import {
  extractServerErrorMessage,
  useAgentSetup,
  useDisconnectObservabilityPlane,
  useObservabilityPlane,
  useRotateObservabilityPlaneCredential,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap, type ObservabilityPlane } from "@agent-management-platform/types";
import { PageLayout, returnToState, StateNotice } from "@agent-management-platform/views";
import { SWITCH_NOTE } from "../planeForm";
import { PlaneCredential } from "./PlaneCredential";
import { addressRows, PlaneDetails, type PlaneDetailRow } from "./PlaneDetails";

const TITLE = "Observability plane";
const DESCRIPTION = "Where your organization's traces are kept, and where the console reads them.";
/** How often the page asks whether the plane still calls. */
const POLL_MS = 15_000;
const ADMIN_ONLY = "Only an admin of your organization can change it.";

const Section = ({ title, children }: { title: string; children: ReactNode }) => (
  <Card variant="outlined">
    <CardContent>
      <Stack spacing={2}>
        <Typography variant="h6">{title}</Typography>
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

/** A first read that failed: says what failed and what to do. */
const LoadFailure = ({ onRetry }: { onRetry: () => void }) => (
  <StateNotice
    icon={AlertTriangle}
    tone="error"
    title="Couldn't load the observability plane"
    description="Agent Manager didn't answer. Try again in a moment."
    actions={
      <Button variant="contained" onClick={onRetry}>
        Try again
      </Button>
    }
  />
);

/** Whether the plane calls, and when it last did. */
function callStatus(plane: ObservabilityPlane): string {
  if (plane.connected) return `Your plane called Agent Manager ${formatRelativeTime(plane.lastSeenAt)}.`;
  if (plane.lastSeenAt) {
    return (
      `Your plane last called ${formatRelativeTime(plane.lastSeenAt)}. Check that ` +
      "observability-query runs, and that its .env has the current credential."
    );
  }
  return "Your plane hasn't called yet. Start it with the credential shown when you connected it.";
}

function ownPlaneRows(plane: ObservabilityPlane): PlaneDetailRow[] {
  const rows = [
    ...addressRows(plane),
    { label: "Last call", value: formatRelativeTime(plane.lastSeenAt, { fallback: "Never" }) },
    {
      label: "Connected by",
      value: `${plane.connectedBy || "Unknown"}, ${formatRelativeTime(plane.connectedAt)}`,
    },
  ];
  if (plane.report?.store) {
    const reach =
      plane.report.storeReachable === false
        ? `, can't be reached${plane.report.error ? `: ${plane.report.error}` : ""}`
        : plane.report.storeReachable
          ? ", reachable"
          : "";
    rows.push({ label: "Trace store", value: `${plane.report.store}${reach}` });
  }
  return rows;
}

/** The organization's own plane, with its credential and disconnect, for an admin. */
function OwnPlane({ plane }: { plane: ObservabilityPlane }) {
  const { addConfirmation } = useConfirmationDialog();
  const rotate = useRotateObservabilityPlaneCredential();
  const disconnect = useDisconnectObservabilityPlane();
  // Shown once: kept only in this page's state, gone when the admin leaves it.
  const [credential, setCredential] = useState<string>();
  const [rotateError, setRotateError] = useState<string>();
  const [disconnectError, setDisconnectError] = useState<string>();
  const busy = rotate.isPending || disconnect.isPending;

  const askRotate = () =>
    addConfirmation({
      title: "Make a new credential?",
      description:
        "The current credential stops working at once. Until you put the new one in your " +
        "plane's .env and restart observability-query, your plane refuses spans and its " +
        "traces can't be read here. Agents keep their address and span key.",
      confirmButtonText: "Make a new credential",
      onConfirm: () => {
        setRotateError(undefined);
        rotate.mutate(undefined, {
          onSuccess: (answer) => setCredential(answer.credential),
          onError: (err) =>
            setRotateError(
              extractServerErrorMessage(err) ?? "Couldn't make a new credential. Try again.",
            ),
        });
      },
    });

  const askDisconnect = () =>
    addConfirmation({
      title: "Disconnect your own observability plane?",
      description:
        "Your organization goes back to the shared plane, and your plane's credential stops " +
        "working at once. Each agent needs the shared plane's address and a new span key. " +
        "Traces on your own plane stay there, but can't be read here any more.",
      confirmButtonText: "Disconnect",
      confirmButtonColor: "error",
      onConfirm: () => {
        setDisconnectError(undefined);
        disconnect.mutate(undefined, {
          onError: (err) =>
            setDisconnectError(
              extractServerErrorMessage(err) ?? "Couldn't disconnect the plane. Try again.",
            ),
        });
      },
    });

  return (
    <Stack spacing={3}>
      <Section title="Your organization uses its own plane">
        <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
          <Chip
            size="small"
            label={plane.connected ? "Connected" : "Not connected"}
            color={plane.connected ? "success" : "warning"}
          />
          <Text>{callStatus(plane)}</Text>
        </Stack>
        <PlaneDetails rows={ownPlaneRows(plane)} />
        <Alert severity="info">{SWITCH_NOTE}</Alert>
      </Section>

      <Section title="Credential">
        <Text>
          Your plane signs in to Agent Manager with a credential. Make a new one if the old one
          may have leaked; the old one stops working at once.
        </Text>
        <Box>
          <Button
            variant="outlined"
            startIcon={<KeyRound size={16} />}
            onClick={askRotate}
            disabled={busy}
          >
            {rotate.isPending ? "Making a new credential..." : "Make a new credential"}
          </Button>
        </Box>
        {rotateError && <Alert severity="error">{rotateError}</Alert>}
        {credential && <PlaneCredential credential={credential} replaces />}
      </Section>

      <Card variant="outlined" sx={{ borderColor: "error.main" }}>
        <CardContent
          sx={{
            display: "flex",
            flexDirection: { xs: "column", sm: "row" },
            alignItems: { xs: "flex-start", sm: "center" },
            justifyContent: "space-between",
            gap: 2,
            "&:last-child": { pb: 2 },
          }}
        >
          <Box>
            <Typography variant="body2" fontWeight={500}>
              Disconnect your own plane
            </Typography>
            <Typography variant="body2" color="text.secondary">
              Your organization goes back to the shared plane.
            </Typography>
          </Box>
          <Button
            variant="outlined"
            color="error"
            startIcon={<Unplug size={16} />}
            onClick={askDisconnect}
            disabled={busy}
            sx={{ flexShrink: 0 }}
          >
            {disconnect.isPending ? "Disconnecting..." : "Disconnect"}
          </Button>
        </CardContent>
      </Card>
      {disconnectError && <Alert severity="error">{disconnectError}</Alert>}
    </Stack>
  );
}

/** Which plane the organization uses; an admin connects, checks and disconnects its own. */
export function PlaneOverview() {
  const { orgId = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const canManage = useFeatureAccess("observability_plane_manage");
  const setup = useAgentSetup();
  const own = setup.data?.plane === "own";
  const plane = useObservabilityPlane(canManage && own, POLL_MS);
  const planeGone = canManage && own && plane.data === null;

  // Disconnected elsewhere: the setup says which plane the organization uses now.
  const { refetch } = setup;
  useEffect(() => {
    if (planeGone) void refetch();
  }, [planeGone, refetch]);

  const connectHref = generatePath(
    absoluteRouteMap.children.org.children.observabilityPlane.children.connect.path,
    { orgId },
  );
  const showConnect = canManage && !!setup.data && !own;
  const readsPlane = canManage && own;
  // A failed refresh keeps what was read last on screen, and a new credential with it.
  const setupStale = setup.isError && !!setup.data;
  const planeStale = readsPlane && plane.isError && !!plane.data;
  const retryStale = () => {
    if (setupStale) void setup.refetch();
    if (planeStale) void plane.refetch();
  };

  let body: ReactNode;
  if (setup.isLoading || (readsPlane && plane.isLoading) || (planeGone && setup.isFetching)) {
    body = (
      <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 240 }}>
        <CircularProgress aria-label="Loading observability plane" />
      </Box>
    );
  } else if (!setup.data) {
    body = <LoadFailure onRetry={() => void setup.refetch()} />;
  } else if (readsPlane && !plane.data) {
    // A plane that is gone while the setup still names it: the setup is read again too.
    body = <LoadFailure onRetry={() => void (planeGone ? refetch() : plane.refetch())} />;
  } else if (readsPlane && plane.data) {
    body = <OwnPlane plane={plane.data} />;
  } else if (own) {
    body = (
      <Section title="Your organization uses its own plane">
        <Text>Your organization keeps its traces on its own observability plane. {ADMIN_ONLY}</Text>
        <PlaneDetails rows={addressRows(setup.data)} />
      </Section>
    );
  } else {
    body = (
      <Section title="Your organization uses the shared plane">
        <Text>
          Agent Manager&apos;s shared observability plane keeps your organization&apos;s traces.
          {canManage
            ? " To keep them on your own machines, connect your own plane."
            : ` ${ADMIN_ONLY}`}
        </Text>
        <PlaneDetails rows={addressRows(setup.data)} />
        {canManage && <Alert severity="info">{SWITCH_NOTE}</Alert>}
      </Section>
    );
  }

  return (
    <PageLayout
      title={TITLE}
      description={DESCRIPTION}
      actions={
        showConnect ? (
          <Button
            variant="contained"
            onClick={() => navigate(connectHref, { state: returnToState(location) })}
          >
            Connect your own plane
          </Button>
        ) : undefined
      }
    >
      {(setupStale || planeStale) && (
        <Alert
          severity="warning"
          sx={{ mb: 2 }}
          action={
            <Button color="inherit" size="small" onClick={retryStale}>
              Try again
            </Button>
          }
        >
          Couldn&apos;t refresh this page just now. It shows what it read last.
        </Alert>
      )}
      {body}
    </PageLayout>
  );
}
