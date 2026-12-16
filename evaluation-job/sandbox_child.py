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
The sandbox child. The harness runs this file's text with `python3 -I -c` as the sandbox user,
with none of the runner's environment and its temp folder as the working directory.

It locks itself down before it reads anything: rlimits, oom_score_adj 1000, PR_SET_DUMPABLE 0 (so
its /proc files are root's and it can't lower oom_score_adj), PR_SET_NO_NEW_PRIVS and a seccomp
filter, then checks they hold. argv[1] is the limits as JSON; argv[2] is "run" or "check".

run: stdin is a pickle the harness wrote (pickle only ever goes harness to child): the custom
code, its settings, its level and the items. stdout gets one JSON line for each item, in order.
What the custom code prints goes to stderr.

check: reports whether the lock-down holds and whether anything but the temp folder is writable.
"""

import ctypes
import json
import os
import resource
import sys
from typing import Any

LOCKDOWN_FAILED = 97
SETUP_FAILED = 3
TEXT_LIMIT = 10_000

# System calls the custom code may not make.
DENIED_CALLS = (
    "socket",
    "socketpair",
    "ptrace",
    "process_vm_readv",
    "process_vm_writev",
    "mount",
    "umount2",
    "bpf",
    "unshare",
    "setns",
    "userfaultfd",
    "perf_event_open",
    "kcmp",
    "pidfd_getfd",
    "process_madvise",
    "io_uring_setup",
    "io_uring_enter",
    "io_uring_register",
    "shmget",
    "shmat",
    "shmdt",
    "shmctl",
    "msgget",
    "msgsnd",
    "msgrcv",
    "msgctl",
    "semget",
    "semop",
    "semtimedop",
    "semctl",
    "mq_open",
    "mq_unlink",
    "mq_timedsend",
    "mq_timedreceive",
    "mq_notify",
    "mq_getsetattr",
    "add_key",
    "keyctl",
    "request_key",
    # memfd memory is outside the address-space limit.
    "memfd_create",
    "memfd_secret",
    # A new program would be dumpable again, and could lower its oom_score_adj.
    "execve",
    "execveat",
)

PR_SET_DUMPABLE = 4

# clone() flags that make a new namespace: NEWNS, NEWCGROUP, NEWUTS, NEWIPC, NEWUSER, NEWPID, NEWNET.
NAMESPACE_FLAGS = (0x00020000, 0x02000000, 0x04000000, 0x08000000, 0x10000000, 0x20000000, 0x40000000)

_ALLOW = 0x7FFF0000
_EPERM = 0x00050000 | 1
_ENOSYS = 0x00050000 | 38
_MASKED_EQ = 7


class _ArgCmp(ctypes.Structure):
    _fields_ = [("arg", ctypes.c_uint), ("op", ctypes.c_int), ("a", ctypes.c_uint64), ("b", ctypes.c_uint64)]


def _seccomp() -> None:
    """Loads a filter that refuses DENIED_CALLS, namespace clones, clone3 and PR_SET_DUMPABLE."""
    lib = ctypes.CDLL("libseccomp.so.2", use_errno=True)
    lib.seccomp_init.restype = ctypes.c_void_p
    lib.seccomp_syscall_resolve_name.argtypes = [ctypes.c_char_p]
    lib.seccomp_rule_add_array.argtypes = [
        ctypes.c_void_p,
        ctypes.c_uint32,
        ctypes.c_int,
        ctypes.c_uint,
        ctypes.c_void_p,
    ]
    lib.seccomp_load.argtypes = [ctypes.c_void_p]
    ctx = lib.seccomp_init(_ALLOW)
    if not ctx:
        raise OSError("seccomp_init failed")

    def deny(name: str, action: int, cmp=None) -> None:
        nr = lib.seccomp_syscall_resolve_name(name.encode())
        if nr == -1:  # not a system call on this architecture
            return
        count = 0 if cmp is None else 1
        args = None if cmp is None else ctypes.byref(cmp)
        if lib.seccomp_rule_add_array(ctx, action, nr, count, args) != 0:
            raise OSError(f"seccomp rule for {name} failed")

    for name in DENIED_CALLS:
        deny(name, _EPERM)
    for flag in NAMESPACE_FLAGS:
        deny("clone", _EPERM, _ArgCmp(0, _MASKED_EQ, flag, flag))
    deny("clone3", _ENOSYS)
    # The kernel reads prctl's option as 32 bits, so the rule matches only those.
    deny("prctl", _EPERM, _ArgCmp(0, _MASKED_EQ, 0xFFFFFFFF, PR_SET_DUMPABLE))
    if lib.seccomp_load(ctx) != 0:
        raise OSError("seccomp_load failed")


def _status() -> dict:
    fields = {}
    with open("/proc/self/status") as f:
        for line in f:
            key, _, value = line.partition(":")
            fields[key] = value.split()
    return fields


def lock_down(limits: dict) -> None:
    """Applies every limit and filter, then checks they hold; raises if any doesn't."""
    cpu = limits["cpu_seconds"]
    for res, value in (
        (resource.RLIMIT_AS, (limits["memory_mb"] << 20,) * 2),
        (resource.RLIMIT_NPROC, (limits["processes"],) * 2),
        (resource.RLIMIT_CPU, (cpu, cpu + 1)),  # SIGXCPU first, SIGKILL a second later
        (resource.RLIMIT_FSIZE, (limits["file_mb"] << 20,) * 2),
        (resource.RLIMIT_NOFILE, (limits["open_files"],) * 2),
        (resource.RLIMIT_CORE, (0, 0)),
    ):
        resource.setrlimit(res, value)
        if resource.getrlimit(res) != value:
            raise OSError(f"rlimit {res} did not hold")
    with open("/proc/self/oom_score_adj", "w") as f:
        f.write("1000")
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.prctl(PR_SET_DUMPABLE, 0, 0, 0, 0) != 0:
        raise OSError("PR_SET_DUMPABLE failed")
    if libc.prctl(38, 1, 0, 0, 0) != 0:  # PR_SET_NO_NEW_PRIVS
        raise OSError("PR_SET_NO_NEW_PRIVS failed")
    _seccomp()
    status = _status()
    if "0" in status["Uid"] or "0" in status["Gid"]:
        raise OSError("still root")
    caps = int(status["CapEff"][0], 16) | int(status["CapPrm"][0], 16)
    if status["NoNewPrivs"] != ["1"] or status["Seccomp"] != ["2"] or caps != 0:
        raise OSError("lock-down not in force")
    try:
        open("/proc/self/oom_score_adj", "w").close()
    except PermissionError:
        pass
    else:
        raise OSError("oom_score_adj can still be changed")
    import socket

    try:
        socket.socket(socket.AF_UNIX, socket.SOCK_STREAM).close()
    except PermissionError:
        return
    raise OSError("socket() was allowed")


def _text(e: BaseException) -> str:
    try:
        message = str(e)
    except BaseException:
        message = ""
    name = type(e).__name__
    return (f"{name}: {message}" if message else name)[:TEXT_LIMIT]


def _writable_mounts() -> list:
    """Mount points, other than the working directory, where this user can create or change a file."""
    here = os.getcwd()
    points = {"/", "/tmp", "/var/tmp", "/dev/shm", "/dev/mqueue", "/run"}
    with open("/proc/self/mounts") as f:
        points.update(line.split()[1].replace("\\040", " ") for line in f)
    found = []
    for point in sorted(points):
        if point != here and os.path.isfile(point) and os.access(point, os.W_OK):
            found.append(point)
        if point == here or not os.path.isdir(point):
            continue
        path = os.path.join(point, f".sandbox-check-{os.getpid()}")
        try:
            os.close(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600))
        except OSError:
            continue
        os.unlink(path)
        found.append(point)
    return found


def _takes_a_trace(func: Any) -> bool:
    from amp_evaluation.evaluators.base import _detect_level_from_callable

    try:
        _detect_level_from_callable(func)
    except (TypeError, ValueError):
        return False
    return True


def load_evaluator(identifier: str, source: str, config: dict):
    """Builds the evaluator from custom code: a function or a BaseEvaluator class."""
    from amp_evaluation import BaseEvaluator
    from amp_evaluation.evaluators.base import FunctionEvaluator

    if not source or not source.strip():
        raise ValueError(f"Custom evaluator '{identifier}' has empty source")
    namespace: dict = {"__name__": f"custom_evaluator_{identifier}"}
    exec(compile(source, "<custom evaluator>", "exec"), namespace)  # noqa: S102 - this is the sandbox

    found_func: Any = None
    found_cls: Any = None
    helper: Any = None
    for obj in namespace.values():
        if isinstance(obj, FunctionEvaluator):
            found_func = obj
            break
        # What the code imports is not its evaluator.
        if getattr(obj, "__module__", None) != namespace["__name__"]:
            continue
        if isinstance(obj, type):
            if issubclass(obj, BaseEvaluator):
                found_cls = obj
        elif callable(obj) and not isinstance(obj, BaseEvaluator):
            # The evaluator is the function that takes a trace; any other function is a helper.
            if _takes_a_trace(obj):
                found_func = obj
            else:
                helper = obj
    if found_func is None and found_cls is None:
        found_func = helper

    if found_func is not None:
        instance = (
            found_func if isinstance(found_func, FunctionEvaluator) else FunctionEvaluator(found_func, name=identifier)
        )
        return instance.with_config(**config) if config else instance
    if found_cls is not None:
        return found_cls(**config)
    raise ValueError(
        f"Custom evaluator '{identifier}' source must define a plain function "
        f"(with optional Param() defaults) or a BaseEvaluator subclass"
    )


def _check_fit(evaluator, level: str) -> None:
    from amp_evaluation.evaluators.params import EvalMode

    if evaluator.level.value != level:
        raise ValueError(
            f"the code evaluates at the {evaluator.level.value} level, but the evaluator's level is {level}"
        )
    if EvalMode.MONITOR not in evaluator._supported_eval_modes:
        raise ValueError("the code needs a task, so it can't run in a monitor")


def score(evaluator, item) -> dict:
    """One item's result: a score with its explanation, a skip reason, or the error the code raised."""
    from amp_evaluation.evaluators.base import _normalize_result

    try:
        if evaluator._method_param_counts.get("evaluate", 2) <= 1:
            result = evaluator.evaluate(item)
        else:
            result = evaluator.evaluate(item, None)
        result = _normalize_result(result)
        if result.is_skipped:
            return {"skipReason": str(result.skip_reason)[:TEXT_LIMIT]}
        explanation = "" if result.explanation is None else str(result.explanation)[:TEXT_LIMIT]
        return {"score": float(result.score), "explanation": explanation}
    except BaseException as e:
        return {"error": _text(e)}


def _run() -> None:
    import pickle

    results = os.fdopen(os.dup(1), "w", encoding="utf-8", errors="replace")
    os.dup2(2, 1)
    job = pickle.loads(sys.stdin.buffer.read())
    os.close(0)
    try:
        evaluator = load_evaluator(job["identifier"], job["source"], job["config"])
        _check_fit(evaluator, job["level"])
    except BaseException as e:
        results.write(json.dumps({"setupError": _text(e)}) + "\n")
        results.flush()
        os._exit(SETUP_FAILED)
    for item in job["items"]:
        results.write(json.dumps(score(evaluator, item)) + "\n")
        results.flush()
    results.close()
    os._exit(0)


def main() -> None:
    try:
        lock_down(json.loads(sys.argv[1]))
    except BaseException as e:
        sys.stderr.write(f"lock-down failed: {_text(e)}\n")
        os._exit(LOCKDOWN_FAILED)
    if sys.argv[2] == "check":
        writable = _writable_mounts()
        print(json.dumps({"writable": writable}), flush=True)
        os._exit(0)
    _run()


if __name__ == "__main__":
    main()
