# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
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

"""A time limit for matching one file, so that one file cannot stall a scan.

Real source files match in well under a second, but a file written to be slow (an attribute chain or
nesting thousands of levels deep, or thousands of import lines) could take minutes. ``scan`` matches each
file inside ``file_limit``, and the engine's loops over a file's nodes and their ancestors call ``check``,
which raises ``FileTooSlow`` once the limit has passed. The scan then counts that file as skipped, as it does
one nested too deeply to match (``RecursionError``), and goes on. Outside ``file_limit`` there is no limit.
"""

import contextlib
import contextvars
import math
import time
from collections.abc import Iterator

FILE_SECONDS = 10.0
"""How long matching one file may take."""


class FileTooSlow(Exception):
    """Matching one file took longer than its time limit."""


WALK_CHECK_EVERY = 64
"""The loops over every node of a file call ``check`` on one node in this many: a call for every node would
cost more than the node's own work."""

_deadline: contextvars.ContextVar[float] = contextvars.ContextVar("file_deadline", default=math.inf)


@contextlib.contextmanager
def file_limit(seconds: float) -> Iterator[None]:
    """Limit the work inside the block to ``seconds``: ``check`` raises ``FileTooSlow`` after that."""
    token = _deadline.set(time.monotonic() + seconds)
    try:
        yield
    finally:
        _deadline.reset(token)


def check() -> None:
    """Raise ``FileTooSlow`` when the current file's time limit has passed."""
    if time.monotonic() >= _deadline.get():
        raise FileTooSlow
