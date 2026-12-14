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

"""The runner's settings, read from EVALUATION_RUNNER_* variables, and its logging."""

import ctypes
import json
import logging
import os
import sys
from dataclasses import dataclass, field
from typing import Dict, Mapping, Optional, TextIO

LOGGER_NAME = "evaluation_runner"
PREFIX = "EVALUATION_RUNNER_"


@dataclass(frozen=True)
class Limits:
    """What one sandbox call may use."""

    memory_mb: int = 512
    processes: int = 32
    cpu_seconds: int = 20
    file_mb: int = 16
    wall_seconds: int = 30
    open_files: int = 64


@dataclass(frozen=True)
class Settings:
    """Everything the runner reads from its environment."""

    port: int = 8080
    custom_code: bool = True
    max_traces: int = 20
    max_body_mb: int = 8
    batch_seconds: int = 600
    judge_timeout_seconds: int = 60
    limits: Limits = field(default_factory=Limits)


_LIMIT_NAMES: Dict[str, str] = {
    "memory_mb": "SANDBOX_MEMORY_MB",
    "processes": "SANDBOX_PROCESSES",
    "cpu_seconds": "SANDBOX_CPU_SECONDS",
    "file_mb": "SANDBOX_FILE_MB",
    "wall_seconds": "SANDBOX_WALL_SECONDS",
    "open_files": "SANDBOX_OPEN_FILES",
}

_RUNNER_NAMES: Dict[str, str] = {
    "port": "PORT",
    "max_traces": "MAX_TRACES",
    "max_body_mb": "MAX_BODY_MB",
    "batch_seconds": "BATCH_SECONDS",
    "judge_timeout_seconds": "JUDGE_TIMEOUT_SECONDS",
}


def _positive(env: Mapping[str, str], name: str, default: int) -> int:
    raw = env.get(PREFIX + name, "").strip()
    if not raw:
        return default
    if not raw.isdigit() or int(raw) <= 0:
        raise ValueError(f"{PREFIX}{name} must be a whole number above 0, not {raw[:40]!r}")
    return int(raw)


def load(env: Optional[Mapping[str, str]] = None) -> Settings:
    """Reads the settings; raises ValueError for any bad one, which stops the runner."""
    env = os.environ if env is None else env
    defaults = Settings()
    runner = {key: _positive(env, name, getattr(defaults, key)) for key, name in _RUNNER_NAMES.items()}
    limits = {key: _positive(env, name, getattr(defaults.limits, key)) for key, name in _LIMIT_NAMES.items()}
    switch = env.get(PREFIX + "CUSTOM_CODE", "on").strip().lower()
    if switch not in ("on", "off"):
        raise ValueError(f"{PREFIX}CUSTOM_CODE must be on or off, not {switch[:40]!r}")
    return Settings(custom_code=switch == "on", limits=Limits(**limits), **runner)


def hide_memory() -> bool:
    """Makes this process undumpable, so no other user can read its /proc files or memory."""
    try:
        libc = ctypes.CDLL(None, use_errno=True)
        return libc.prctl(4, 0, 0, 0, 0) == 0  # PR_SET_DUMPABLE
    except (OSError, AttributeError):
        return False


class JsonFormatter(logging.Formatter):
    """One JSON line per record, in Go slog's shape."""

    def format(self, record: logging.LogRecord) -> str:
        entry = {
            "time": self.formatTime(record, "%Y-%m-%dT%H:%M:%S"),
            "level": {"WARNING": "WARN"}.get(record.levelname, record.levelname),
            "msg": record.getMessage(),
        }
        entry.update(getattr(record, "fields", {}))
        return json.dumps(entry)


def configure_logging(stream: Optional[TextIO] = None) -> logging.Logger:
    """Logs only the runner's own records: libraries could log a key, a prompt or trace content."""
    handler = logging.StreamHandler(stream or sys.stderr)
    handler.setFormatter(JsonFormatter())
    handler.addFilter(lambda record: record.name == LOGGER_NAME)
    root = logging.getLogger()
    root.handlers = [handler]
    root.setLevel(logging.WARNING)
    logging.captureWarnings(True)
    logger = logging.getLogger(LOGGER_NAME)
    logger.setLevel(getattr(logging, os.environ.get("LOG_LEVEL", "INFO").upper(), logging.INFO))
    return logger
