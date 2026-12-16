# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs LLC licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.

"""
The sandbox that runs custom code, behind one small interface: Sandbox.run takes the code and its
items and gives one result for each item, or one error. A stronger sandbox can replace this class.

Each call starts sandbox_child.py as the sandbox user, in the sandbox folder, with none of the
runner's environment. After each call the harness, as root, kills every process of that user; only then does
a cleaner, run as that user, empty the folder.
"""

import contextlib
import dataclasses
import json
import os
import pickle
import pwd
import selectors
import signal
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, List, Optional, Tuple

from settings import Limits

SANDBOX_UID = 47110
SANDBOX_FOLDER = "/sandbox"
CHILD_CODE = Path(__file__).with_name("sandbox_child.py").read_text(encoding="utf-8")
LOCKDOWN_FAILED = 97
SETUP_FAILED = 3
TEXT_LIMIT = 10_000
LINE_LIMIT = 256 * 1024
PRINT_LIMIT = 1 << 20
ANSWER_LIMIT = 64 << 20
CHECK_SECONDS = 60
CLEAN_SECONDS = 60
STOP_SECONDS = 10
# The capabilities the harness may hold: KILL, SETGID and SETUID.
ALLOWED_CAPS = (1 << 5) | (1 << 6) | (1 << 7)

# Runs as the sandbox user once none of its processes is left: empties the folder without following links.
CLEAN_CODE = r"""
import os, sys
root = sys.argv[1]
os.chmod(root, 0o755)
fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
below = []
while True:
    sub = None
    for entry in os.scandir(fd):
        if entry.is_dir(follow_symlinks=False):
            sub = entry.name
            break
        os.unlink(entry.name, dir_fd=fd)
    if sub is not None:
        os.chmod(sub, 0o700, dir_fd=fd)
        child = os.open(sub, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=fd)
        os.close(fd)
        fd = child
        below.append(sub)
    elif below:
        parent = os.open("..", os.O_RDONLY | os.O_DIRECTORY, dir_fd=fd)
        os.close(fd)
        fd = parent
        os.rmdir(below.pop(), dir_fd=fd)
    else:
        break
"""


@dataclasses.dataclass
class Outcome:
    """One sandbox call: a result for each item, or the error that stopped them all."""

    results: Optional[List[dict]] = None
    error: str = ""


def _text(value: Any) -> str:
    return value[:TEXT_LIMIT] if isinstance(value, str) else ""


# All the child gets for an environment. numpy starts a thread for each CPU of the host unless told not to.
CHILD_ENV = {"OPENBLAS_NUM_THREADS": "1"}


def read_result(line: bytes) -> dict:
    """One result line from the child, as a score with explanation, a skip reason or an error; raises if it is none."""
    data = json.loads(line)
    if not isinstance(data, dict):
        raise ValueError("not an object")
    keys = set(data)
    if keys == {"score", "explanation"}:
        score = data["score"]
        if isinstance(score, bool) or not isinstance(score, (int, float)):
            raise ValueError("score is not a number")
        if not isinstance(data["explanation"], str):
            raise ValueError("explanation is not text")
        if not 0 <= score <= 1:
            return {"error": "the score is not a number from 0 to 1"}
        return {"score": float(score), "explanation": _text(data["explanation"])}
    if keys == {"skipReason"} and isinstance(data["skipReason"], str):
        return {"skipReason": _text(data["skipReason"])}
    if keys == {"error"} and isinstance(data["error"], str):
        return {"error": _text(data["error"])}
    raise ValueError("unknown result")


def read_results(out: bytes, count: int) -> Outcome:
    """The child's results: exactly one valid line for each item, or an error for the whole call."""
    lines = out.split(b"\n")
    if lines and lines[-1] == b"":
        lines.pop()
    else:
        return Outcome(error="the code's answer was cut off")
    if len(lines) != count:
        return Outcome(error=f"the code gave {len(lines)} results for {count} items")
    results = []
    for line in lines:
        if len(line) > LINE_LIMIT:
            return Outcome(error="a result from the code was too long")
        try:
            results.append(read_result(line))
        except (ValueError, RecursionError):
            return Outcome(error="a result from the code could not be read")
    return Outcome(results=results)


def _setup_error(out: bytes) -> str:
    try:
        data = json.loads(out.split(b"\n", 1)[0])
        return _text(data["setupError"]) if isinstance(data, dict) else ""
    except (ValueError, KeyError, RecursionError):
        return ""


def _stopped(returncode: int) -> str:
    if returncode == -signal.SIGXCPU:
        return "the code used all its CPU time"
    if returncode == -signal.SIGKILL:
        return "the code was killed: it ran out of memory or CPU time"
    if returncode < 0:
        try:
            name = signal.Signals(-returncode).name
        except ValueError:
            name = str(-returncode)
        return f"the code was stopped by signal {name}"
    return f"the code exited with status {returncode}"


def container_problem(memory_max: str, pids_max: str, root_read_only: bool, caps: int) -> str:
    """Why the container's settings don't hold the sandbox in, or ''."""
    if memory_max in ("", "max"):
        return "the container has no memory limit (cgroup v2 memory.max)"
    if pids_max in ("", "max"):
        return "the container has no process limit (cgroup v2 pids.max)"
    if not root_read_only:
        return "the container's root file system is not read-only"
    if caps & ~ALLOWED_CAPS:
        return "the container has capabilities beyond SETUID, SETGID and KILL"
    return ""


def _read(path: str) -> str:
    try:
        return Path(path).read_text(encoding="utf-8").strip()
    except OSError:
        return ""


def _capabilities() -> int:
    """This process's effective and permitted capabilities."""
    fields = dict(line.split(":", 1) for line in _read("/proc/self/status").splitlines() if ":" in line)
    return int(fields.get("CapEff", "0"), 16) | int(fields.get("CapPrm", "0"), 16)


class Sandbox:
    """Runs custom code as the sandbox user, locked down, one call at a time."""

    def __init__(self, limits: Limits, uid: int = SANDBOX_UID, folder: str = SANDBOX_FOLDER):
        self.limits = limits
        self.uid = uid
        self.folder = folder
        self._limits_arg = json.dumps(dataclasses.asdict(limits))
        # Why a cleanup failed; no more code runs once it is set.
        self.broken = ""

    def _start(self, args: List[str], code: str = CHILD_CODE, cwd: str = "") -> subprocess.Popen:
        return subprocess.Popen(
            [sys.executable, "-I", "-c", code, *args],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=CHILD_ENV,
            cwd=cwd or self.folder,
            user=self.uid,
            group=self.uid,
            extra_groups=[],
            umask=0o077,
            start_new_session=True,
            close_fds=True,
        )

    def run(self, identifier: str, source: str, config: dict, level: str, items: List[Any]) -> Outcome:
        """Runs the code on each item; the results come back in the items' order."""
        job = pickle.dumps(
            {"identifier": identifier, "source": source, "config": config, "level": level, "items": items},
            protocol=pickle.HIGHEST_PROTOCOL,
        )
        if self.broken:
            return Outcome(error=f"custom code is off: {self.broken}")
        try:
            child = self._start([self._limits_arg, "run"])
        except (OSError, subprocess.SubprocessError) as e:
            self.broken = self.clean()
            return Outcome(error=f"the sandbox could not start: {type(e).__name__}")
        try:
            out, _, why = exchange(
                child, job, min(len(items) * LINE_LIMIT + 1, ANSWER_LIMIT), PRINT_LIMIT, self.limits.wall_seconds
            )
        finally:
            with contextlib.suppress(PermissionError):
                child.kill()
            self.broken = self.clean()
            with contextlib.suppress(subprocess.TimeoutExpired):
                child.wait(5)
        if child.returncode is None:
            return Outcome(error=self.broken or "the sandbox child could not be stopped")
        if why:
            return Outcome(error=why)
        if child.returncode == LOCKDOWN_FAILED:
            return Outcome(error="the sandbox lock-down could not be applied, so the code did not run")
        if child.returncode == SETUP_FAILED:
            return Outcome(error=f"the code could not be loaded: {_setup_error(out)}")
        if child.returncode != 0:
            return Outcome(error=_stopped(child.returncode))
        if self.broken:
            return Outcome(error=self.broken)
        return read_results(out, len(items))

    def processes(self) -> List[int]:
        """Live processes of the sandbox user."""
        return [int(name) for name in os.listdir("/proc") if name.isdigit() and self._owns(int(name))]

    def _owns(self, pid: int) -> bool:
        try:
            with open(f"/proc/{pid}/status", encoding="utf-8", errors="replace") as f:
                fields = dict(line.split(":", 1) for line in f if ":" in line)
        except OSError:
            return False
        # A zombie is gone, unless only its main thread ended and other threads still run.
        if fields.get("State", "").split()[:1] == ["Z"] and fields.get("Threads", "").strip() == "1":
            return False
        return str(self.uid) in fields.get("Uid", "").split()

    def stop_processes(self) -> str:
        """As root, stops and then kills every process of the sandbox user until none is left; says why not, or ''."""
        deadline = time.monotonic() + STOP_SECONDS
        while time.monotonic() < deadline:
            found = self.processes()
            if not found:
                return ""
            try:
                for sig in (signal.SIGSTOP, signal.SIGKILL):
                    for pid in found:
                        self._signal(pid, sig)
            except PermissionError:
                return "the harness can't kill sandbox processes: the container needs the KILL capability"
            except OSError as e:
                return f"the harness can't kill sandbox processes: {type(e).__name__}"
            time.sleep(0.01)
        left = len(self.processes())
        return f"{left} sandbox processes are still running" if left else ""

    def _signal(self, pid: int, sig: int) -> None:
        """Sends sig through a pidfd, so a PID that another process has taken since is never signalled."""
        try:
            fd = os.pidfd_open(pid)
        except ProcessLookupError:
            return
        try:
            if self._owns(pid):
                signal.pidfd_send_signal(fd, sig)
        except ProcessLookupError:
            pass
        finally:
            os.close(fd)

    def clean(self) -> str:
        """Kills every process of the sandbox user, then empties the folder; says why it couldn't, or ''."""
        why = ""
        for _ in range(3):
            why = self.stop_processes() or self._wipe()
            if not why:
                return ""
        return why

    def _wipe(self) -> str:
        """Empties the folder with the cleaner, which runs as the sandbox user when no other process of it is left."""
        try:
            cleaner = self._start([self.folder], CLEAN_CODE, "/")
        except (OSError, subprocess.SubprocessError) as e:
            return f"the sandbox cleaner could not start: {type(e).__name__}"
        _, err, why = exchange(cleaner, b"", 1, 64 * 1024, CLEAN_SECONDS)
        why = why or self.stop_processes()
        with contextlib.suppress(subprocess.TimeoutExpired):
            cleaner.wait(5)
        if why:
            return why
        if cleaner.returncode != 0:
            return "the sandbox cleaner failed: " + (err.decode("utf-8", "replace").strip().splitlines() or [""])[-1]
        return self._left_files()

    def _left_files(self) -> str:
        try:
            return "the sandbox folder is not empty" if os.listdir(self.folder) else ""
        except OSError as e:
            return f"the sandbox folder can't be read: {type(e).__name__}"

    def _can_kill(self) -> str:
        """Starts a process as the sandbox user and kills it as after a call; says why that failed, or ''."""
        try:
            waiter = self._start([], "import sys; sys.stdin.read()", "/")
        except (OSError, subprocess.SubprocessError) as e:
            return f"the harness can't start code as the sandbox user: {type(e).__name__}: {e}"
        why = self.stop_processes()
        try:
            waiter.communicate(timeout=CHECK_SECONDS)
        except subprocess.TimeoutExpired:
            return why or "a sandbox process outlived the kill check"
        if not why and waiter.returncode != -signal.SIGKILL:
            why = "the harness could not kill a sandbox process"
        return why

    def check(self) -> str:
        """Why custom code can't run here, or '' when the container settings and the lock-down hold."""
        why = container_problem(
            _read("/sys/fs/cgroup/memory.max"),
            _read("/sys/fs/cgroup/pids.max"),
            bool(os.statvfs("/").f_flag & os.ST_RDONLY),
            _capabilities(),
        )
        if why:
            return why
        try:
            entry = pwd.getpwuid(self.uid)
            others = [p.pw_name for p in pwd.getpwall() if p.pw_uid == self.uid and p.pw_name != entry.pw_name]
            folder = os.stat(self.folder)
        except (KeyError, OSError) as e:
            return f"the sandbox user or folder is missing: {type(e).__name__}"
        if others or os.getuid() == self.uid:
            return "the sandbox user ID is used by another account or by the harness"
        if folder.st_uid != self.uid or not os.path.ismount(self.folder):
            return f"{self.folder} must be its own mount, owned by the sandbox user"
        if self.processes():
            return "processes of the sandbox user are already running"
        why = self._can_kill()
        if why:
            return why
        try:
            child = self._start([self._limits_arg, "check"])
        except (OSError, subprocess.SubprocessError) as e:
            return f"the harness can't start code as the sandbox user: {type(e).__name__}: {e}"
        try:
            out, err, why = exchange(child, b"", 64 * 1024, 64 * 1024, CHECK_SECONDS)
        finally:
            left = self.clean()
            with contextlib.suppress(subprocess.TimeoutExpired):
                child.wait(5)
        if child.returncode is None:
            return left or "the sandbox check could not be stopped"
        if why:
            return f"the sandbox check failed: {why}"
        if child.returncode == LOCKDOWN_FAILED:
            return err.decode("utf-8", "replace").strip()[-300:] or "the sandbox lock-down could not be applied"
        try:
            writable = json.loads(out)["writable"] if child.returncode == 0 else None
        except (ValueError, KeyError, TypeError):
            writable = None
        if writable is None:
            return f"the sandbox check failed: {_stopped(child.returncode)}"
        if writable:
            return f"the sandbox user can write outside its folder: {', '.join(map(str, writable))[:300]}"
        return left


def exchange(
    child: subprocess.Popen, data: bytes, out_limit: int, err_limit: int, seconds: float
) -> Tuple[bytes, bytes, str]:
    """Writes data to the child and reads what it prints, within limits; gives stdout, stderr's tail and why it stopped."""
    assert child.stdin and child.stdout and child.stderr
    deadline = time.monotonic() + seconds
    out = bytearray()
    err = bytearray()
    err_total = 0
    pending = memoryview(data)
    selector = selectors.DefaultSelector()
    for pipe in (child.stdin, child.stdout, child.stderr):
        os.set_blocking(pipe.fileno(), False)
    if pending:
        selector.register(child.stdin, selectors.EVENT_WRITE)
    else:
        child.stdin.close()
    selector.register(child.stdout, selectors.EVENT_READ)
    selector.register(child.stderr, selectors.EVENT_READ)
    exited_at: Optional[float] = None
    try:
        while selector.get_map():
            now = time.monotonic()
            if now >= deadline:
                return bytes(out), bytes(err), f"the code ran longer than {seconds:g} s"
            if exited_at is None and child.poll() is not None:
                exited_at = now
            if exited_at is not None and now - exited_at > 1:
                break
            for key, _ in selector.select(min(deadline - now, 0.2)):
                stream: Any = key.fileobj
                if stream is child.stdin:
                    try:
                        sent = os.write(child.stdin.fileno(), pending[:65536])
                    except BlockingIOError:
                        continue
                    except OSError:
                        sent = len(pending)
                    pending = pending[sent:]
                    if not pending:
                        selector.unregister(child.stdin)
                        child.stdin.close()
                    continue
                try:
                    chunk = os.read(stream.fileno(), 65536)
                except BlockingIOError:
                    continue
                if not chunk:
                    selector.unregister(stream)
                elif stream is child.stdout:
                    out += chunk
                    if len(out) > out_limit:
                        return bytes(out), bytes(err), "the code's answer was too long"
                else:
                    err_total += len(chunk)
                    err = (err + chunk)[-4096:]
                    if err_total > err_limit:
                        return bytes(out), bytes(err), f"the code printed more than {err_limit >> 10} KiB"
        if exited_at is None:
            child.wait(max(deadline - time.monotonic(), 0))
    except subprocess.TimeoutExpired:
        return bytes(out), bytes(err), f"the code ran longer than {seconds:g} s"
    finally:
        selector.close()
        if not child.stdin.closed:
            child.stdin.close()
    return bytes(out), bytes(err), ""
