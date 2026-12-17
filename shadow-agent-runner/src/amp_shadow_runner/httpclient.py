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

"""A small HTTP client on the standard library, for the Git hosts, Agent Manager and the LLM.

It sends JSON requests and downloads archives with a timeout on every socket
operation and a deadline on every attempt as a whole, retries what is safe to
retry, and caps how much it reads. Redirects are followed here rather than by
urllib, so credentials never reach another origin and an https request is never
redirected to http.

Error messages never contain request or response headers, credentials, or a
URL's user info, query or fragment (signed download URLs carry a token in the
query). Nothing here logs.
"""

import functools
import http.client
import json
import random
import socket
import ssl
import threading
import time
import urllib.error
import urllib.request
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from datetime import UTC
from email.utils import parsedate_to_datetime
from http import HTTPStatus
from pathlib import Path
from typing import Any, ClassVar
from urllib.parse import urljoin, urlsplit

from amp_shadow_runner._version import __version__
from amp_shadow_runner.exitcodes import ExitCode

USER_AGENT = f"amp-shadow-runner/{__version__}"
DEFAULT_TIMEOUT = 30.0
"""Seconds to wait to connect, and for each read."""
DEFAULT_DEADLINE = 300.0
"""Seconds one attempt of a JSON request may take in all, from connecting to the answer's last byte, redirects
included. ``timeout`` bounds each socket operation only, so without it a server that sends a byte now and then
could hold a request open forever. It leaves room to upload an 8 MiB result body on a slow link."""
DOWNLOAD_MIN_RATE = 512 * 1024
"""Bytes a second a download is given time for: one attempt may take ``deadline`` plus the time to receive
``max_bytes`` at this rate (4 Mbit/s), about 40 minutes for a 1 GiB archive cap."""
DEFAULT_MAX_ATTEMPTS = 4
"""Attempts in all for a retried request (the first try and three retries)."""
DEFAULT_MAX_JSON_BYTES = 16 * 1024 * 1024
DEFAULT_MAX_RETRY_AFTER = 60.0
"""The longest wait, in seconds, that a ``Retry-After`` header can ask for."""
MAX_REDIRECTS = 5

_BACKOFF_BASE = 1.0
_BACKOFF_CAP = 30.0
_CHUNK = 64 * 1024
_MAX_ERROR_BODY = 64 * 1024
_MAX_SERVER_MESSAGE = 200
# 408: the server stopped waiting for the request. 529: Anthropic is overloaded.
_RETRY_STATUSES = frozenset({408, 429, 500, 502, 503, 504, 529})
_REDIRECT_STATUSES = frozenset({301, 302, 303, 307, 308})
ProgressCallback = Callable[[int, int | None], None]
"""``on_progress(received, length)`` for a download: bytes so far, and the Content-Length or None."""
# Dropped on a cross-origin redirect. Send credentials in Authorization: only GETs follow
# redirects, so another credential header (such as x-api-key) is safe only on a POST.
_CREDENTIAL_HEADERS = frozenset({"authorization", "proxy-authorization", "cookie"})


class HttpError(Exception):
    """A request failed. The message is safe to show.

    ``status`` is the HTTP status, or None when there was no usable response
    (network error, timeout, refused redirect, invalid URL). ``server_message``
    is the response's JSON ``message`` (or ``error.message``) field, cleaned and
    truncated, when it has one. ``headers`` are the failed response's headers, for callers that need
    rate-limit headers; never print them. ``retryable`` says whether the same
    request may succeed later.
    """

    exit_code: ClassVar[ExitCode] = ExitCode.RUNTIME_ERROR

    def __init__(
        self,
        message: str,
        *,
        status: int | None = None,
        headers: http.client.HTTPMessage | None = None,
        server_message: str | None = None,
        retryable: bool = False,
    ) -> None:
        super().__init__(message)
        self.status = status
        self.headers = headers
        self.server_message = server_message
        self.retryable = retryable


@dataclass(frozen=True)
class JsonResponse:
    """A successful JSON response. ``data`` is None when the body was empty."""

    status: int
    headers: http.client.HTTPMessage
    """Case-insensitive, such as ``headers.get("Link")``."""
    data: Any


@dataclass(frozen=True)
class DownloadResponse:
    """A successful download, saved to the requested path."""

    status: int
    headers: http.client.HTTPMessage
    size: int
    """Bytes written."""


class HttpClient:
    """Sends requests with the runner's ``User-Agent``, verified TLS and the standard proxy variables.

    GET requests and downloads are retried on network errors (unless
    ``retry_network_errors`` is False) and on HTTP 408, 429, 500, 502, 503, 504
    and 529, waiting with capped exponential backoff and jitter, or longer when
    ``Retry-After`` asks. A request whose ``Retry-After`` is longer
    than ``max_retry_after`` fails at once instead of waiting. A POST is
    retried only when the caller passes ``retry=True``. Only GET requests and
    downloads follow redirects.

    ``timeout`` bounds each socket operation; ``deadline`` bounds each attempt
    of a JSON request as a whole (a download gets more, see
    ``DOWNLOAD_MIN_RATE``). An attempt past its deadline fails as timed out,
    like a socket timeout, and is retried as one is.

    ``sleep``, ``now`` and ``jitter`` (a number in [0, 1)) default to
    ``time.sleep``, ``time.time`` and ``random.random``; tests replace them.
    """

    def __init__(
        self,
        *,
        timeout: float = DEFAULT_TIMEOUT,
        deadline: float = DEFAULT_DEADLINE,
        max_attempts: int = DEFAULT_MAX_ATTEMPTS,
        max_json_bytes: int = DEFAULT_MAX_JSON_BYTES,
        max_retry_after: float = DEFAULT_MAX_RETRY_AFTER,
        retry_network_errors: bool = True,
        sleep: Callable[[float], None] = time.sleep,
        now: Callable[[], float] = time.time,
        jitter: Callable[[], float] = random.random,
    ) -> None:
        self._timeout = timeout
        self._deadline = deadline
        self._max_attempts = max(1, max_attempts)
        self._max_json_bytes = max_json_bytes
        self._max_retry_after = max_retry_after
        self._retry_network_errors = retry_network_errors
        self._sleep = sleep
        self._now = now
        self._jitter = jitter
        # Only these handlers: no urllib redirect or error processing (redirects are
        # handled in _attempt), and no file:, ftp: or data: URLs. ProxyHandler reads
        # HTTP(S)_PROXY and NO_PROXY; the default TLS context honours SSL_CERT_FILE and SSL_CERT_DIR.
        # The HTTP(S) handlers hand each connection's socket to the attempt's _Deadline.
        self._opener = urllib.request.OpenerDirector()
        self._opener.addheaders = []
        for handler in (
            urllib.request.ProxyHandler(),
            _HTTPHandler(),
            _HTTPSHandler(ssl.create_default_context()),
        ):
            self._opener.add_handler(handler)

    def get_json(self, url: str, *, headers: Mapping[str, str] | None = None) -> JsonResponse:
        """GET ``url`` and parse its JSON body. ``Accept`` defaults to ``application/json``."""
        sent = _headers("application/json", headers)
        return self._send("GET", url, None, sent, True, self._read_json, self._deadline)

    def post_json(
        self, url: str, body: Any, *, headers: Mapping[str, str] | None = None, retry: bool = False
    ) -> JsonResponse:
        """POST ``body`` as UTF-8 JSON and parse the JSON response.

        Not retried unless ``retry`` is True: only opt in when the server treats
        a repeated request as the same one.
        """
        data = json.dumps(body, ensure_ascii=False, allow_nan=False).encode("utf-8")
        sent = _headers("application/json", headers, content_type="application/json")
        return self._send("POST", url, data, sent, retry, self._read_json, self._deadline)

    def download(
        self,
        url: str,
        dest: Path,
        *,
        max_bytes: int,
        headers: Mapping[str, str] | None = None,
        on_progress: ProgressCallback | None = None,
    ) -> DownloadResponse:
        """GET ``url`` and stream the body to ``dest``, replacing it.

        Fails when the body is larger than ``max_bytes``. A partial file is
        removed on any failure. An error opening or writing ``dest`` is raised
        as the OSError itself. ``on_progress(received, length)`` is called with
        0 when the body starts and after each chunk; ``length`` is the
        Content-Length, or None when the body is chunked. A retry starts again
        from 0. Each attempt may take ``deadline`` plus the time to receive
        ``max_bytes`` at ``DOWNLOAD_MIN_RATE``.
        """

        def save(
            response: http.client.HTTPResponse, method: str, current: str, deadline: _Deadline
        ) -> DownloadResponse:
            return _save(response, method, current, deadline, dest, max_bytes, on_progress)

        seconds = self._deadline + max_bytes / DOWNLOAD_MIN_RATE
        return self._send("GET", url, None, _headers("*/*", headers), True, save, seconds)

    def _send[T](
        self,
        method: str,
        url: str,
        data: bytes | None,
        headers: dict[str, str],
        retry: bool,
        read: "_Reader[T]",
        seconds: float,
    ) -> T:
        _check_url(url)
        _check_headers(headers, method, url)
        attempts = self._max_attempts if retry else 1
        attempt = 1
        while True:
            try:
                return self._attempt(method, url, data, headers, read, seconds)
            except HttpError as exc:
                error = exc
            retryable = error.retryable and (error.status is not None or self._retry_network_errors)
            delay = self._delay(attempt, error) if retryable and attempt < attempts else None
            if delay is None:
                raise error  # Outside the except block, so nothing is chained onto it.
            self._sleep(delay)
            attempt += 1

    def _attempt[T](
        self,
        method: str,
        url: str,
        data: bytes | None,
        headers: dict[str, str],
        read: "_Reader[T]",
        seconds: float,
    ) -> T:
        """One attempt, redirects included, that fails as timed out once it has taken ``seconds``."""
        deadline = _Deadline(seconds, url)
        try:
            return self._follow(method, url, data, headers, read, deadline)
        except HttpError:
            if not deadline.expired:
                raise
            # Whatever the shut-down socket made the attempt fail with, it ran out of time.
        finally:
            deadline.close()
        raise deadline.error(method)

    def _follow[T](
        self,
        method: str,
        url: str,
        data: bytes | None,
        headers: dict[str, str],
        read: "_Reader[T]",
        deadline: "_Deadline",
    ) -> T:
        first = origin(url)
        current, sent = url, headers
        for _ in range(MAX_REDIRECTS + 1):
            deadline.url = current
            with self._open(method, current, data, sent, deadline) as response:
                status = response.status
                if method == "GET" and status in _REDIRECT_STATUSES:
                    location = response.headers.get("Location")
                    if not location:
                        raise HttpError(f"{method} {safe_url(current)} failed: HTTP {status} without a Location")
                    current = redirect_target(current, location)
                    if origin(current) != first:
                        # Once dropped, credentials stay dropped for the rest of the chain.
                        sent = {k: v for k, v in sent.items() if k.lower() not in _CREDENTIAL_HEADERS}
                    continue
                if 200 <= status < 300:
                    return read(response, method, current, deadline)
                raise _status_error(method, current, response)
        raise HttpError(f"{method} {safe_url(url)} failed: more than {MAX_REDIRECTS} redirects")

    def _open(
        self, method: str, url: str, data: bytes | None, headers: dict[str, str], deadline: "_Deadline"
    ) -> http.client.HTTPResponse:
        request = _Request(url, data=data, headers=headers, method=method)
        request.deadline = deadline
        try:
            response: http.client.HTTPResponse = self._opener.open(request, timeout=self._timeout)
            return response
        except (OSError, http.client.HTTPException) as exc:
            failure = _network_error(method, url, exc)
        raise failure

    def _read_json(
        self, response: http.client.HTTPResponse, method: str, url: str, deadline: "_Deadline"
    ) -> JsonResponse:
        body = _read_capped(response, self._max_json_bytes, method, url, deadline)
        if not body.strip():
            return JsonResponse(response.status, response.headers, None)
        try:
            data = json.loads(body)
        except (ValueError, RecursionError):  # UnicodeDecodeError and JSONDecodeError are ValueErrors.
            data = _NOT_JSON
        if data is _NOT_JSON:
            raise HttpError(f"{method} {safe_url(url)} failed: the response is not valid JSON", status=response.status)
        return JsonResponse(response.status, response.headers, data)

    def _delay(self, attempt: int, error: HttpError) -> float | None:
        """Seconds to wait before the next attempt, or None when the server asks for longer than the cap."""
        backoff = min(_BACKOFF_CAP, _BACKOFF_BASE * 2.0 ** (attempt - 1)) * (0.5 + 0.5 * self._jitter())
        asked = _retry_after(error.headers.get("Retry-After"), self._now) if error.headers is not None else None
        if asked is None:
            return backoff
        return None if asked > self._max_retry_after else max(asked, backoff)


_NOT_JSON = object()


class _Deadline:
    """Ends an attempt that runs past ``seconds``.

    Connecting to each address the host name resolves to may take only what is left of ``seconds`` (see
    ``_watched_connector``). Once connected, a timer thread shuts the socket down when the time is up, so a TLS
    handshake, send or read blocked on it returns at once, whatever the per-operation timeout. The name lookup
    itself (``getaddrinfo``) cannot be interrupted: its time counts, but a stuck lookup ends only when the
    system resolver gives up.

    ``expired`` says the timer fired. A shut-down socket reads as the end of the body, so a body read after expiry is
    refused (``check``) rather than taken as complete, and any failure of an expired attempt is reported as
    timed out (``error``). ``url`` is the address the attempt is at, for the message.
    """

    def __init__(self, seconds: float, url: str) -> None:
        self.url = url
        self.expired = False
        self._end = time.monotonic() + seconds
        self._lock = threading.Lock()
        self._sockets: list[socket.socket] = []
        self._closed = False
        self._timer = threading.Timer(seconds, self._expire)
        self._timer.daemon = True
        self._timer.start()

    def watch(self, sock: socket.socket) -> None:
        """Shut ``sock`` down when the time is up. A duplicate is kept: TLS takes ``sock`` over, and the
        duplicate still reaches the same connection, and cannot be closed under the timer."""
        copy = sock.dup()
        with self._lock:
            if not self._closed:
                self._sockets.append(copy)
                if self.expired:
                    _shutdown(copy)
                return
        copy.close()

    def remaining(self) -> float:
        """Seconds left, 0 or less once the time is up."""
        return self._end - time.monotonic()

    def check(self, method: str, url: str) -> None:
        if self.expired:
            raise self.error(method, url)

    def error(self, method: str, url: str | None = None) -> HttpError:
        return _network_error(method, self.url if url is None else url, TimeoutError())

    def close(self) -> None:
        self._timer.cancel()
        with self._lock:
            self._closed = True
            sockets, self._sockets = self._sockets, []
        for sock in sockets:
            sock.close()

    def _expire(self) -> None:
        with self._lock:
            if self._closed:
                return
            self.expired = True
            for sock in self._sockets:
                _shutdown(sock)


def _shutdown(sock: socket.socket) -> None:
    try:
        sock.shutdown(socket.SHUT_RDWR)
    except OSError:  # Already closed by the server.
        pass


class _Request(urllib.request.Request):
    """A request that carries its attempt's deadline to the connection."""

    deadline: _Deadline


def _deadline_of(request: urllib.request.Request) -> _Deadline:
    assert isinstance(request, _Request)
    return request.deadline


def _watched_connector(deadline: _Deadline) -> Callable[..., socket.socket]:
    """``socket.create_connection`` within ``deadline``, then the new socket handed to it.

    Like ``create_connection``, it tries each address the name resolves to in turn, but each connect may take
    only ``timeout`` or what is left of the deadline, whichever is shorter; with nothing left it fails as
    timed out. The connected socket gets ``timeout`` back for its later operations.
    """

    def connect(
        address: tuple[str, int], timeout: object = None, source_address: tuple[str, int] | None = None
    ) -> socket.socket:
        per_operation = float(timeout) if isinstance(timeout, int | float) else None
        host, port = address
        error: OSError | None = None
        for family, kind, proto, _, target in socket.getaddrinfo(host, port, 0, socket.SOCK_STREAM):
            left = deadline.remaining()
            if left <= 0:
                raise TimeoutError("timed out")
            sock = socket.socket(family, kind, proto)
            try:
                sock.settimeout(left if per_operation is None else min(per_operation, left))
                if source_address is not None:
                    sock.bind(source_address)
                sock.connect(target)
                sock.settimeout(per_operation)
            except OSError as exc:
                sock.close()
                error = exc
                continue
            deadline.watch(sock)
            return sock
        raise error if error is not None else OSError("the host name resolved to no address")

    return connect


class _HTTPConnection(http.client.HTTPConnection):
    def __init__(self, *args: Any, deadline: _Deadline, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        self._create_connection = _watched_connector(deadline)


class _HTTPSConnection(http.client.HTTPSConnection):
    def __init__(self, *args: Any, deadline: _Deadline, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        self._create_connection = _watched_connector(deadline)


class _HTTPHandler(urllib.request.HTTPHandler):
    def http_open(self, req: urllib.request.Request) -> http.client.HTTPResponse:
        return self.do_open(functools.partial(_HTTPConnection, deadline=_deadline_of(req)), req)


class _HTTPSHandler(urllib.request.HTTPSHandler):
    def __init__(self, context: ssl.SSLContext) -> None:
        super().__init__(context=context)
        self._tls = context

    def https_open(self, req: urllib.request.Request) -> http.client.HTTPResponse:
        connection = functools.partial(_HTTPSConnection, deadline=_deadline_of(req))
        return self.do_open(connection, req, context=self._tls)


type _Reader[T] = Callable[[http.client.HTTPResponse, str, str, _Deadline], T]
"""Reads a 2xx response: ``read(response, method, url, deadline)``."""


def safe_url(url: str) -> str:
    """Return ``url`` without user info, query or fragment, safe to show in a message."""
    try:
        parts = urlsplit(url)
    except ValueError:  # An invalid IPv6 address.
        return "an invalid address"
    host = parts.hostname or ""
    if ":" in host:
        host = f"[{host}]"
    try:
        port = f":{parts.port}" if parts.port is not None else ""
    except ValueError:
        port = ""
    return _printable(f"{parts.scheme}://{host}{port}{parts.path}")


def redirect_target(current: str, location: str) -> str:
    """Return the absolute URL a redirect points to, refusing https to http and non-http schemes."""
    try:
        target = urljoin(current, location.strip()).split("#", 1)[0]
        scheme = urlsplit(target).scheme.lower()
    except ValueError:  # An invalid IPv6 address.
        scheme = ""
    if scheme not in ("http", "https"):
        raise HttpError(f"GET {safe_url(current)} failed: redirected to an unsupported address")
    if urlsplit(current).scheme.lower() == "https" and scheme == "http":
        raise HttpError(f"GET {safe_url(current)} failed: refused a redirect from https to http")
    _check_url(target)
    return target


def origin(url: str) -> tuple[str, str, int]:
    """The (scheme, host, port) a URL's credentials belong to. Raises ValueError for an invalid address."""
    parts = urlsplit(url)
    scheme = parts.scheme.lower()
    return scheme, parts.hostname or "", parts.port or (443 if scheme == "https" else 80)


def _printable(text: str) -> str:
    return "".join(c if c.isprintable() else " " for c in text)


def _url_problem(url: str) -> str | None:
    if not url.isascii() or any(c.isspace() or not c.isprintable() for c in url):
        return "it contains spaces, control characters or non-ASCII characters"
    try:
        parts = urlsplit(url)
        parts.port  # noqa: B018 (raises ValueError for an invalid port)
    except ValueError:
        return "it is not a valid address"
    if parts.scheme.lower() not in ("http", "https") or not parts.hostname:
        return "only http and https addresses are supported"
    if parts.username is not None or parts.password is not None:
        return "it must not contain a user name or password"
    return None


def _check_url(url: str) -> None:
    problem = _url_problem(url)
    if problem is not None:
        raise HttpError(f"Refused the address {safe_url(url)}: {problem}")


def _check_headers(headers: Mapping[str, str], method: str, url: str) -> None:
    for value in headers.values():
        # http.client would raise with the value in the message; refuse first, without it.
        if not all(c == "\t" or " " <= c <= "~" for c in value):
            raise HttpError(f"{method} {safe_url(url)} refused: a request header has an invalid value")


def _headers(accept: str, extra: Mapping[str, str] | None, *, content_type: str | None = None) -> dict[str, str]:
    """Merge the caller's headers over the defaults, case-insensitively. ``User-Agent`` is always ours."""
    merged = {"Accept": accept}
    if content_type is not None:
        merged["Content-Type"] = content_type
    for name, value in {**(extra or {}), "User-Agent": USER_AGENT}.items():
        merged = {k: v for k, v in merged.items() if k.lower() != name.lower()}
        merged[name] = value
    return merged


def _network_error(method: str, url: str, exc: BaseException) -> HttpError:
    """Describe a network failure by its type only: exception text can hold proxy or host details."""
    reason: object = exc.reason if isinstance(exc, urllib.error.URLError) else exc
    retryable = True
    if isinstance(reason, ssl.SSLCertVerificationError):
        text, retryable = "the server's TLS certificate could not be verified", False
    elif isinstance(reason, ssl.SSLError):  # Such as SSLEOFError when a proxy drops the connection.
        text = "TLS error"
    elif isinstance(reason, TimeoutError):
        text = "timed out"
    elif isinstance(reason, socket.gaierror):
        text = "host not found"
    elif isinstance(reason, ConnectionRefusedError):
        text = "connection refused"
    elif isinstance(reason, ConnectionError):
        text = "connection lost"
    elif isinstance(reason, http.client.HTTPException):
        text = "invalid or incomplete response"
    else:
        text = "network error"
    return HttpError(f"{method} {safe_url(url)} failed: {text}", retryable=retryable)


def _read(response: http.client.HTTPResponse, size: int, method: str, url: str, deadline: _Deadline) -> bytes:
    try:
        data = response.read(size)
    except (OSError, http.client.HTTPException) as exc:
        failure = _network_error(method, url, exc)
    else:
        deadline.check(method, url)  # A body cut short by the deadline can look complete.
        return data
    raise failure


def _content_length(response: http.client.HTTPResponse) -> int | None:
    if response.chunked:  # http.client ignores Content-Length on a chunked body.
        return None
    value = response.headers.get("Content-Length", "").strip()
    return int(value) if value.isdecimal() and value.isascii() else None


def _incomplete(method: str, url: str) -> HttpError:
    # http.client's read(amt) returns b"" at a short body instead of raising IncompleteRead.
    return HttpError(f"{method} {safe_url(url)} failed: invalid or incomplete response", retryable=True)


def _too_large(method: str, url: str, limit: int, status: int) -> HttpError:
    return HttpError(f"{method} {safe_url(url)} failed: the response is larger than {limit} bytes", status=status)


def _read_capped(response: http.client.HTTPResponse, limit: int, method: str, url: str, deadline: _Deadline) -> bytes:
    length = _content_length(response)
    if length is not None and length > limit:
        raise _too_large(method, url, limit, response.status)
    chunks: list[bytes] = []
    total = 0
    while chunk := _read(response, _CHUNK, method, url, deadline):
        total += len(chunk)
        if total > limit:
            raise _too_large(method, url, limit, response.status)
        chunks.append(chunk)
    if length is not None and total != length:
        raise _incomplete(method, url)
    return b"".join(chunks)


def _save(
    response: http.client.HTTPResponse,
    method: str,
    url: str,
    deadline: _Deadline,
    dest: Path,
    max_bytes: int,
    on_progress: ProgressCallback | None = None,
) -> DownloadResponse:
    length = _content_length(response)
    if length is not None and length > max_bytes:
        raise _too_large(method, url, max_bytes, response.status)
    size = 0
    try:
        with dest.open("wb") as out:
            if on_progress is not None:
                on_progress(0, length)
            while chunk := _read(response, _CHUNK, method, url, deadline):
                size += len(chunk)
                if size > max_bytes:
                    raise _too_large(method, url, max_bytes, response.status)
                out.write(chunk)
                if on_progress is not None:
                    on_progress(size, length)
        if length is not None and size != length:
            raise _incomplete(method, url)
    except BaseException:
        dest.unlink(missing_ok=True)
        raise
    return DownloadResponse(response.status, response.headers, size)


def _status_error(method: str, url: str, response: http.client.HTTPResponse) -> HttpError:
    status = response.status
    try:
        phrase = f" {HTTPStatus(status).phrase}"
    except ValueError:
        phrase = ""
    server_message = _server_message(response)
    text = f"{method} {safe_url(url)} failed: HTTP {status}{phrase}"
    if server_message:
        text += f": {server_message}"
    return HttpError(
        text,
        status=status,
        headers=response.headers,
        server_message=server_message,
        retryable=status in _RETRY_STATUSES,
    )


def _server_message(response: http.client.HTTPResponse) -> str | None:
    """The error body's JSON ``message`` or ``error.message`` (OpenAI and Anthropic), printable, whitespace
    collapsed, at most 200 characters."""
    try:
        body = json.loads(response.read(_MAX_ERROR_BODY))
    except (OSError, http.client.HTTPException, ValueError, RecursionError):
        return None
    message = body.get("message") if isinstance(body, dict) else None
    if message is None and isinstance(body, dict) and isinstance(body.get("error"), dict):
        message = body["error"].get("message")
    if not isinstance(message, str) or not message.strip():
        return None
    message = " ".join(_printable(message).split())
    if len(message) > _MAX_SERVER_MESSAGE:
        message = message[: _MAX_SERVER_MESSAGE - 3] + "..."
    return message


def _retry_after(value: str | None, now: Callable[[], float]) -> float | None:
    """Seconds a ``Retry-After`` header asks to wait (delay seconds or an HTTP date), or None when unreadable."""
    if value is None:
        return None
    value = value.strip()
    if value.isdecimal() and value.isascii():
        return float(value)  # A very long number reads as infinity, which the caller caps.
    try:
        when = parsedate_to_datetime(value)
    except (TypeError, ValueError, IndexError):
        return None
    if when.tzinfo is None:
        when = when.replace(tzinfo=UTC)
    return max(0.0, when.timestamp() - now())
