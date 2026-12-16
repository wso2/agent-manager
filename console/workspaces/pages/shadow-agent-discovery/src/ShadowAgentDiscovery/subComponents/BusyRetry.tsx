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

import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Button, CircularProgress } from "@wso2/oxygen-ui";

/** Seconds between tries while Agent Manager is busy. */
export const BUSY_RETRY_SECONDS = 10;

/** How long an upload keeps trying while Agent Manager is busy. */
export const BUSY_RETRY_LIMIT_MS = 5 * 60 * 1000;

/** Why Agent Manager is busy: another upload of the organization, or every upload slot. */
export type BusyKind = "org" | "slots";

/** Thrown by run when the user stops waiting: the upload was not sent again. */
export class BusyWaitStopped extends Error {
  constructor() {
    super("Stopped waiting for Agent Manager");
    this.name = "BusyWaitStopped";
  }
}

/** Why an upload was answered busy, or null when it was not. */
export function busyKind(e: unknown): BusyKind | null {
  const err = e as { status?: number; message?: string; body?: { code?: unknown } } | null;
  if (err?.status !== 503) return null;
  const code = err.body?.code;
  if (code === "SHADOW_UPLOAD_ORG_BUSY") return "org";
  if (code === "SHADOW_UPLOAD_BUSY") return "slots";
  // An older server sends no code.
  return /busy/i.test(err.message ?? "") ? "slots" : null;
}

/** The status shown while waiting. */
export function busyWaitText(kind: BusyKind, seconds: number): string {
  const wait =
    kind === "org"
      ? "Waiting for another upload in this organization to finish."
      : "Agent Manager is busy saving other uploads.";
  return `${wait} Trying again in ${seconds} s.`;
}

export interface BusyWait {
  kind: BusyKind;
  seconds: number;
}

/**
 * Sends an upload again while Agent Manager answers it busy: run waits
 * BUSY_RETRY_SECONDS between tries, for at most BUSY_RETRY_LIMIT_MS, then
 * throws the last busy error. waiting holds the countdown to show; stop ends
 * the wait, and run throws BusyWaitStopped. Unmounting stops it too.
 */
export function useBusyRetry() {
  const [waiting, setWaiting] = useState<BusyWait | null>(null);
  const stopRef = useRef<(() => void) | null>(null);

  const stop = useCallback(() => stopRef.current?.(), []);
  useEffect(() => stop, [stop]);

  // Counts down from BUSY_RETRY_SECONDS; true when it is time to try again.
  // The seconds come from the clock, so a hidden tab's slower timers only
  // update the countdown less often.
  const pause = useCallback(
    (kind: BusyKind) =>
      new Promise<boolean>((resolve) => {
        const until = Date.now() + BUSY_RETRY_SECONDS * 1000;
        setWaiting({ kind, seconds: BUSY_RETRY_SECONDS });
        const timer = setInterval(() => {
          const left = Math.ceil((until - Date.now()) / 1000);
          if (left > 0) setWaiting({ kind, seconds: left });
          else end(true);
        }, 1000);
        function end(again: boolean) {
          clearInterval(timer);
          stopRef.current = null;
          setWaiting(null);
          resolve(again);
        }
        stopRef.current = () => end(false);
      }),
    [],
  );

  // since is when the wait started, for an upload of several parts that
  // shares one limit; by default, the first busy answer.
  const run = useCallback(async <T,>(attempt: () => Promise<T>, since?: number): Promise<T> => {
    let firstBusy = since ?? 0;
    for (;;) {
      try {
        return await attempt();
      } catch (e) {
        const kind = busyKind(e);
        if (!kind) throw e;
        const now = Date.now();
        if (!firstBusy) firstBusy = now;
        if (now - firstBusy + BUSY_RETRY_SECONDS * 1000 > BUSY_RETRY_LIMIT_MS) throw e;
        if (!(await pause(kind))) throw new BusyWaitStopped();
      }
    }
  }, [pause]);

  return { waiting, run, stop };
}

/**
 * The waiting status, with a spinner and a button that stops waiting. It is
 * a polite status, and a screen reader reads it once: the countdown is not
 * announced every second.
 */
export function BusyWaitStatus({ waiting, onStop }: { waiting: BusyWait; onStop: () => void }) {
  const text = busyWaitText(waiting.kind, waiting.seconds);
  const reason = text.slice(0, text.indexOf(" Trying again"));
  return (
    <Alert
      severity="info"
      role="status"
      icon={<CircularProgress size={18} color="inherit" aria-hidden />}
      action={
        <Button color="inherit" size="small" onClick={onStop}>
          Stop waiting
        </Button>
      }
    >
      {reason} <span aria-hidden>{text.slice(reason.length + 1)}</span>
    </Alert>
  );
}
