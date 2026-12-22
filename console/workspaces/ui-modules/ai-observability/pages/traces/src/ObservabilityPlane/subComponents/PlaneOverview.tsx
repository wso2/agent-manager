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

import { useState, type FormEvent, type ReactNode } from "react";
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
import {
  AlertTriangle,
  Clock,
  KeyRound,
  LogOut,
  ServerCog,
  Unplug,
  UserPlus,
} from "@wso2/oxygen-ui-icons-react";
import {
  extractServerErrorMessage,
  useAgentSetup,
  useCreateObservabilityPlaneJoinCode,
  useDisconnectObservabilityPlane,
  useJoinObservabilityPlane,
  useNewObservabilityPlaneCredential,
  useObservabilityPlane,
  useRemoveObservabilityPlaneOrganization,
} from "@agent-management-platform/api-client";
import { useFeatureFlag } from "@agent-management-platform/feature-management";
import {
  CommandBlock,
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  type ObservabilityPlane,
  type ObservabilityPlaneJoinCode,
} from "@agent-management-platform/types";
import {
  PageLayout,
  PageMetaItem,
  returnToState,
  StateNotice,
  TextInput,
} from "@agent-management-platform/views";
import { JOIN_NOTE, MOVE_NOTE, useCanManagePlane } from "../planeForm";
import { NewPlaneCredential } from "./NewPlaneCredential";
import { addressItems, PlaneDetails, type PlaneDetailItem } from "./PlaneDetails";
import { SHARED_PLANE_OFFLINE } from "../../subComponents/SharedPlaneOfflineAlert";

const TITLE = "Observability plane";
const DESCRIPTION = "Where your organization's traces are kept, and where the console reads them.";
/** How often the page asks whether the plane is connected. */
const POLL_MS = 15_000;
const ADMIN_ONLY = "Only an admin of your organization can change it.";

const Section = ({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
}) => (
  <Card variant="outlined">
    <CardContent>
      <Stack spacing={2}>
        <Stack
          direction="row"
          justifyContent="space-between"
          alignItems="center"
          gap={2}
          flexWrap="wrap"
        >
          <Typography variant="h6">{title}</Typography>
          {action}
        </Stack>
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

/** The plane's last contact and what its last report said of its trace store. */
function healthItems(plane: ObservabilityPlane): PlaneDetailItem[] {
  const seen = {
    label: "Last seen",
    value: formatRelativeTime(plane.lastSeenAt, { fallback: "Never" }),
  };
  const r = plane.report;
  if (!r) return [seen, { label: "Last report", value: "None yet" }];
  let reach: PlaneDetailItem["chip"] = { label: "Unknown", color: "default" };
  if (r.storeReachable === true) reach = { label: "Reachable", color: "success" };
  if (r.storeReachable === false)
    reach = { label: r.error === "timeout" ? "Timed out" : "Can't be reached", color: "error" };
  return [
    seen,
    { label: "Trace store", value: r.store, chip: reach },
    { label: "Newest span", value: formatRelativeTime(r.newestSpan, { fallback: "None yet" }) },
    { label: "Last report", value: formatRelativeTime(r.reportedAt) },
  ];
}

/** The plane's name, its state as chips, who connected it and what its channel is doing. */
function PlaneSummary({ plane }: { plane: ObservabilityPlane }) {
  let line = "Its channel to ACP is open.";
  if (!plane.serving)
    line = "It hasn't connected yet. Start it with the credential shown when it was connected.";
  else if (!plane.connected)
    line =
      "Its channel to ACP is closed. Check that observability-controller runs with the current credential.";
  const since = formatRelativeTime(plane.connectedAt);
  return (
    <Stack spacing={1}>
      <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
        <Typography variant="h5" component="h2" sx={{ mr: 0.5 }}>
          {plane.name}
        </Typography>
        <Chip
          size="small"
          variant="outlined"
          label={plane.connected ? "Connected" : "Not connected"}
          color={plane.connected ? "success" : "warning"}
        />
        <Chip size="small" variant="outlined" label={plane.owner ? "Owner" : "Joined"} />
      </Stack>
      <PageMetaItem icon={<Clock size={12} />} label="Connected">
        {plane.connectedBy ? `Connected by ${plane.connectedBy}, ${since}` : `Connected ${since}`}
      </PageMetaItem>
      <Text>
        {plane.owner
          ? "Your organization connected this plane."
          : "Your organization joined this plane, which another organization runs."}{" "}
        {line}
      </Text>
    </Stack>
  );
}

/** A titled group of a plane's details. */
const DetailGroup = ({ title, children }: { title: string; children: ReactNode }) => (
  <Stack spacing={1.5}>
    <Typography variant="h6" component="h3">
      {title}
    </Typography>
    {children}
  </Stack>
);

/** The organizations on the owner's plane, and a join code to add one. */
function PlaneOrganizations({ plane }: { plane: ObservabilityPlane }) {
  const { addConfirmation } = useConfirmationDialog();
  const makeCode = useCreateObservabilityPlaneJoinCode();
  const remove = useRemoveObservabilityPlaneOrganization();
  // Shown once: kept only in this page's state.
  const [code, setCode] = useState<ObservabilityPlaneJoinCode>();
  const [codeError, setCodeError] = useState<string>();

  const askCode = () =>
    addConfirmation({
      title: "Add an organization?",
      description:
        "This makes a join code, shown once and good for one hour. An admin of the other organization enters it on " +
        "this page, and that organization moves onto your plane at once: the people who run your plane can then read " +
        "its traces. A new code ends the last one.",
      confirmButtonText: "Make a join code",
      onConfirm: () => {
        setCodeError(undefined);
        makeCode.mutate(undefined, {
          onSuccess: setCode,
          onError: (err) =>
            setCodeError(extractServerErrorMessage(err) ?? "Couldn't make a join code. Try again."),
        });
      },
    });

  const askRemove = (orgId: string, name: string) =>
    addConfirmation({
      title: `Remove ${name} from the plane?`,
      description: `${name} goes back to the shared plane, or to none, at once. ${MOVE_NOTE}`,
      confirmButtonText: "Remove",
      confirmButtonColor: "error",
      onConfirm: () => remove.mutate(orgId),
    });

  const orgs = plane.organizations ?? [];
  return (
    <Section
      title="Organizations on this plane"
      action={
        <Button
          variant="outlined"
          startIcon={<UserPlus size={16} />}
          onClick={askCode}
          disabled={makeCode.isPending || !plane.serving}
        >
          Add an organization
        </Button>
      }
    >
      {!plane.serving && <Text>Others can join once your plane has connected.</Text>}
      {codeError && <Alert severity="error">{codeError}</Alert>}
      {code && (
        <Stack spacing={1}>
          <Alert severity="warning">
            {`Copy the join code now: it is shown only once, and works once until ${new Date(code.expiresAt).toLocaleTimeString()}.`}
          </Alert>
          <CommandBlock display={code.code} copyLabel="join code" language="text" />
        </Stack>
      )}
      <Stack spacing={1}>
        {orgs.map((org) => {
          const name = org.handle || org.id;
          return (
            <Stack
              key={org.id}
              direction="row"
              spacing={2}
              alignItems="center"
              justifyContent="space-between"
              flexWrap="wrap"
            >
              <Stack direction="row" spacing={1} alignItems="center">
                <Typography variant="body2">{name}</Typography>
                {org.owner && <Chip size="small" label="Owner" />}
                <Text>{`joined ${formatRelativeTime(org.joinedAt)}`}</Text>
              </Stack>
              {!org.owner && (
                <Button
                  size="small"
                  variant="outlined"
                  color="error"
                  onClick={() => askRemove(org.id, name)}
                  disabled={remove.isPending}
                >
                  Remove
                </Button>
              )}
            </Stack>
          );
        })}
      </Stack>
    </Section>
  );
}

/** The plane the organization connected or joined, with the owner's or a member's actions. */
function ConnectedPlane({ plane }: { plane: ObservabilityPlane }) {
  const sharing = useFeatureFlag("enableObservabilityPlaneSharing");
  const { addConfirmation } = useConfirmationDialog();
  const rotate = useNewObservabilityPlaneCredential();
  const disconnect = useDisconnectObservabilityPlane();
  // Shown once: kept only in this page's state, gone when the admin leaves it.
  const [credential, setCredential] = useState<string>();
  const [error, setError] = useState<string>();
  const busy = rotate.isPending || disconnect.isPending;

  const askRotate = () =>
    addConfirmation({
      title: "Make a new credential?",
      description:
        "The current credential stops working at once, and the plane's channel closes. Until you put the new one in " +
        "the plane's .env and restart observability-controller, it gets no new work; spans and reads go on.",
      confirmButtonText: "Make a new credential",
      onConfirm: () => {
        setError(undefined);
        rotate.mutate(undefined, {
          onSuccess: (answer) => setCredential(answer.credential),
          onError: (err) =>
            setError(
              extractServerErrorMessage(err) ?? "Couldn't make a new credential. Try again.",
            ),
        });
      },
    });

  const askLeave = () =>
    addConfirmation({
      title: plane.owner
        ? "Disconnect your observability plane?"
        : "Leave this observability plane?",
      description: plane.owner
        ? `Your organization goes back to the shared plane, or to none, and the plane's credential stops working at once. ${MOVE_NOTE}`
        : `Your organization goes back to the shared plane, or to none, at once. ${MOVE_NOTE}`,
      confirmButtonText: plane.owner ? "Disconnect" : "Leave",
      confirmButtonColor: "error",
      onConfirm: () => {
        setError(undefined);
        disconnect.mutate(undefined, {
          onError: (err) =>
            setError(extractServerErrorMessage(err) ?? "Couldn't do that. Try again."),
        });
      },
    });

  return (
    <Stack spacing={3}>
      <PlaneSummary plane={plane} />
      <DetailGroup title="Addresses">
        <PlaneDetails items={addressItems(plane)} />
      </DetailGroup>
      <DetailGroup title="Health">
        <PlaneDetails items={healthItems(plane)} columns={4} />
      </DetailGroup>
      {plane.owner && sharing && <PlaneOrganizations plane={plane} />}
      {plane.owner && (
        <Section
          title="Credential"
          action={
            <Button
              variant="outlined"
              startIcon={<KeyRound size={16} />}
              onClick={askRotate}
              disabled={busy}
            >
              New credential
            </Button>
          }
        >
          <Text>
            The plane connects to ACP with a credential. Make a new one if the old one may
            have leaked.
          </Text>
          {credential && <NewPlaneCredential credential={credential} />}
        </Section>
      )}
      {error && <Alert severity="error">{error}</Alert>}
      <Card variant="outlined" sx={{ p: 2, borderColor: "error.main" }}>
        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={2}
          alignItems={{ sm: "center" }}
          justifyContent="space-between"
        >
          <Stack spacing={0.5}>
            <Typography variant="subtitle2">
              {plane.owner ? "Disconnect this plane" : "Leave this plane"}
            </Typography>
            <Text>{MOVE_NOTE}</Text>
          </Stack>
          <Button
            variant="outlined"
            color="error"
            size="small"
            startIcon={plane.owner ? <Unplug size={14} /> : <LogOut size={14} />}
            onClick={askLeave}
            disabled={busy}
            sx={{ alignSelf: { xs: "flex-start", sm: "center" }, flexShrink: 0 }}
          >
            {plane.owner ? "Disconnect" : "Leave"}
          </Button>
        </Stack>
      </Card>
    </Stack>
  );
}

/** Joining a plane another organization runs, with its join code. */
function JoinPlane() {
  const { addConfirmation } = useConfirmationDialog();
  const join = useJoinObservabilityPlane();
  const [code, setCode] = useState("");
  const [error, setError] = useState<string>();

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = code.trim();
    if (!trimmed) {
      setError("Enter the join code.");
      return;
    }
    addConfirmation({
      title: "Join this observability plane?",
      description: `${JOIN_NOTE} ${MOVE_NOTE}`,
      confirmButtonText: "Join",
      onConfirm: () => {
        setError(undefined);
        join.mutate(trimmed, {
          onSuccess: () => setCode(""),
          onError: (err) =>
            setError(extractServerErrorMessage(err) ?? "Couldn't join the plane. Try again."),
        });
      },
    });
  };

  return (
    <Section title="Join a plane another organization runs">
      <Text>
        An admin of the organization that runs it makes a join code on its Observability plane page.
      </Text>
      <Box component="form" noValidate onSubmit={onSubmit}>
        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={1}
          alignItems={{ sm: "flex-start" }}
        >
          <Box sx={{ flex: 1, maxWidth: 480 }}>
            <TextInput
              id="plane-join-code"
              label="Join code"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              error={!!error}
              helperText={error}
              disabled={join.isPending}
            />
          </Box>
          <Button type="submit" variant="outlined" disabled={join.isPending} sx={{ mt: { sm: 3 } }}>
            Join
          </Button>
        </Stack>
      </Box>
    </Section>
  );
}

/** Which plane the organization uses; an admin connects, joins, shares or leaves one. */
export function PlaneOverview() {
  const { orgId = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const canManage = useCanManagePlane();
  const sharing = useFeatureFlag("enableObservabilityPlaneSharing");
  const setup = useAgentSetup(true);
  const plane = useObservabilityPlane(canManage, POLL_MS);
  const connectHref = generatePath(
    absoluteRouteMap.children.org.children.observabilityPlane.children.connect.path,
    { orgId },
  );

  let body: ReactNode;
  if (setup.isLoading || (canManage && plane.isLoading)) {
    body = (
      <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 240 }}>
        <CircularProgress aria-label="Loading observability plane" />
      </Box>
    );
  } else if (!setup.data || (canManage && plane.isError && plane.data === undefined)) {
    body = (
      <StateNotice
        icon={AlertTriangle}
        tone="error"
        title="Couldn't load the observability plane"
        description="ACP didn't answer. Try again in a moment."
        actions={
          <Button
            variant="contained"
            onClick={() => void Promise.all([setup.refetch(), plane.refetch()])}
          >
            Try again
          </Button>
        }
      />
    );
  } else if (canManage && plane.data) {
    body = <ConnectedPlane plane={plane.data} />;
  } else if (setup.data.plane === "own") {
    body = (
      <Stack spacing={2}>
        <Stack spacing={0.5}>
          <Typography variant="h5" component="h2">
            Your organization uses its own plane
          </Typography>
          <Text>{`Your organization keeps its traces on a plane of its own. ${ADMIN_ONLY}`}</Text>
        </Stack>
        <PlaneDetails items={addressItems(setup.data)} />
      </Stack>
    );
  } else {
    const shared = setup.data.plane === "shared";
    const offline = shared && setup.data.connected === false;
    let title = "No observability plane serves your organization";
    let text = `Traces are off until your organization connects a plane of its own${sharing ? ", or joins one" : ""}.`;
    if (offline) {
      title = "The shared plane isn't connected";
      text = SHARED_PLANE_OFFLINE;
    } else if (shared) {
      title = "Your organization uses the shared plane";
      text = "ACP's shared observability plane keeps your organization's traces.";
    }
    body = (
      <Stack spacing={3}>
        <StateNotice
          icon={offline ? AlertTriangle : ServerCog}
          tone={offline ? "warning" : "info"}
          title={title}
          description={
            text +
            (canManage
              ? " Connect your own to keep them on your machines and your ClickHouse."
              : ` ${ADMIN_ONLY}`)
          }
          actions={
            canManage ? (
              <Button
                variant="contained"
                onClick={() => navigate(connectHref, { state: returnToState(location) })}
              >
                Connect your own
              </Button>
            ) : undefined
          }
        />
        {canManage && sharing && <JoinPlane />}
      </Stack>
    );
  }

  return (
    <PageLayout title={TITLE} description={DESCRIPTION}>
      {body}
    </PageLayout>
  );
}
