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


"""Tests for the runner's settings."""

import secrets
import socket

import pytest

import settings


def test_defaults_are_the_architecture_limits():
    cfg = settings.load({})
    assert cfg.custom_code
    assert (cfg.max_traces, cfg.batch_seconds, cfg.port, cfg.stop_seconds) == (20, 600, 8080, 8)
    assert cfg.limits == settings.Limits(
        memory_mb=512, processes=32, cpu_seconds=20, file_mb=16, wall_seconds=30, open_files=64
    )


def test_each_limit_is_a_setting():
    env = {
        "EVALUATION_RUNNER_SANDBOX_MEMORY_MB": "768",
        "EVALUATION_RUNNER_SANDBOX_PROCESSES": "8",
        "EVALUATION_RUNNER_SANDBOX_CPU_SECONDS": "5",
        "EVALUATION_RUNNER_SANDBOX_FILE_MB": "1",
        "EVALUATION_RUNNER_SANDBOX_WALL_SECONDS": "9",
        "EVALUATION_RUNNER_SANDBOX_OPEN_FILES": "32",
        "EVALUATION_RUNNER_MAX_TRACES": "5",
    }
    cfg = settings.load(env)
    assert cfg.limits == settings.Limits(
        memory_mb=768, processes=8, cpu_seconds=5, file_mb=1, wall_seconds=9, open_files=32
    )
    assert cfg.max_traces == 5


@pytest.mark.parametrize("name", ["SANDBOX_MEMORY_MB", "SANDBOX_WALL_SECONDS", "MAX_TRACES", "PORT"])
@pytest.mark.parametrize("value", ["0", "-1", "lots", "1.5"])
def test_any_bad_setting_stops_the_runner(name, value):
    with pytest.raises(ValueError, match=f"EVALUATION_RUNNER_{name} must be"):
        settings.load({f"EVALUATION_RUNNER_{name}": value})


def test_a_port_above_65535_stops_the_runner():
    assert settings.load({"EVALUATION_RUNNER_PORT": "65535"}).port == 65535
    with pytest.raises(ValueError, match="EVALUATION_RUNNER_PORT must be"):
        settings.load({"EVALUATION_RUNNER_PORT": "65536"})


def test_custom_code_switch():
    assert not settings.load({"EVALUATION_RUNNER_CUSTOM_CODE": "off"}).custom_code
    assert settings.load({"EVALUATION_RUNNER_CUSTOM_CODE": "ON"}).custom_code
    with pytest.raises(ValueError, match="on or off"):
        settings.load({"EVALUATION_RUNNER_CUSTOM_CODE": "maybe"})


def test_the_server_address_the_token_and_the_runner_name_are_read():
    token = secrets.token_hex(16)
    env = {
        "EVALUATION_CONTROLLER_URL": "https://controller.example.com:8443/base/",
        "EVALUATION_RUNNER_TOKEN": f" {token}\n",
    }
    conn = settings.load_connection({**env, "EVALUATION_RUNNER_ID": "runner-a"})
    assert (conn.url, conn.token, conn.runner_id) == ("https://controller.example.com:8443/base", token, "runner-a")
    assert token not in repr(conn)
    assert settings.load_connection(env).runner_id == socket.gethostname()


@pytest.mark.parametrize(
    "url",
    [
        "",
        "controller:8080",
        "ftp://controller",
        "http://",
        "http://name@controller",
        "http://controller?a=1",
        "http://controller#a",
        "http://controller:port",
        "http://controller/a b",
        "http://controller/a\tb",
        "http://controller/\u00e9vals",
        "http://[::1",
        "http://bad..host:9",
        "http://" + "a" * 64 + ".example:9",
    ],
)
def test_a_bad_server_address_stops_the_runner(url):
    with pytest.raises(ValueError, match="EVALUATION_CONTROLLER_URL must be"):
        settings.load_connection({"EVALUATION_CONTROLLER_URL": url, "EVALUATION_RUNNER_TOKEN": secrets.token_hex(16)})


@pytest.mark.parametrize(
    "make", [lambda t: "", lambda t: f"{t} {t}", lambda t: f"{t}\t{t}", lambda t: t + "\u00e9", lambda t: t * 200]
)
def test_a_bad_token_stops_the_runner_and_is_not_shown(make):
    token = make(secrets.token_hex(16))
    with pytest.raises(ValueError, match="EVALUATION_RUNNER_TOKEN must be set") as raised:
        settings.load_connection(
            {"EVALUATION_CONTROLLER_URL": "http://observability-controller:8081", "EVALUATION_RUNNER_TOKEN": token}
        )
    assert not token or token not in str(raised.value)


def test_the_token_is_read_from_its_file(tmp_path):
    token = secrets.token_hex(16)
    path = tmp_path / "runner-token"
    path.write_text(f"{token}\n")
    path.chmod(0o600)
    env = {
        "EVALUATION_CONTROLLER_URL": "http://observability-controller:8081",
        "EVALUATION_RUNNER_TOKEN_FILE": str(path),
    }
    conn = settings.load_connection(env)
    assert conn.token == token and token not in repr(conn)


def test_a_token_and_a_token_file_together_stop_the_runner(tmp_path):
    token = secrets.token_hex(16)
    path = tmp_path / "runner-token"
    path.write_text(token)
    path.chmod(0o600)
    env = {
        "EVALUATION_CONTROLLER_URL": "http://observability-controller:8081",
        "EVALUATION_RUNNER_TOKEN": token,
        "EVALUATION_RUNNER_TOKEN_FILE": str(path),
    }
    with pytest.raises(
        ValueError, match="set EVALUATION_RUNNER_TOKEN or EVALUATION_RUNNER_TOKEN_FILE, not both"
    ) as raised:
        settings.load_connection(env)
    assert token not in str(raised.value)


@pytest.mark.parametrize(
    "content, mode, error",
    [
        ("", 0o600, "is blank"),
        (" \n\t\n", 0o600, "is blank"),
        (None, 0o600, "can't be read"),
        ("{token}", 0o644, "readable by its owner only"),
        ("{token}", 0o640, "readable by its owner only"),
        ("{token} {token}", 0o600, "EVALUATION_RUNNER_TOKEN must be set"),
    ],
)
def test_a_bad_token_file_stops_the_runner_and_is_not_shown(tmp_path, content, mode, error):
    token = secrets.token_hex(16)
    path = tmp_path / "runner-token"
    if content is not None:
        path.write_text(content.format(token=token))
        path.chmod(mode)
    env = {
        "EVALUATION_CONTROLLER_URL": "http://observability-controller:8081",
        "EVALUATION_RUNNER_TOKEN_FILE": str(path),
    }
    with pytest.raises(ValueError, match=error) as raised:
        settings.load_connection(env)
    assert token not in str(raised.value)


def test_a_runner_name_that_is_too_long_stops_the_runner():
    env = {
        "EVALUATION_CONTROLLER_URL": "http://observability-controller:8081",
        "EVALUATION_RUNNER_TOKEN": secrets.token_hex(16),
    }
    with pytest.raises(ValueError, match="EVALUATION_RUNNER_ID must be"):
        settings.load_connection({**env, "EVALUATION_RUNNER_ID": "r" * 129})


@pytest.mark.parametrize("level", ["INF0", "verbose", "basic_format"])
def test_a_bad_log_level_stops_the_runner(level):
    with pytest.raises(ValueError, match="LOG_LEVEL must be one of"):
        settings.load({"LOG_LEVEL": level})
    assert settings.load({"LOG_LEVEL": " warn "}) == settings.load({})


def test_logs_keep_only_runner_records(capsys, monkeypatch):
    import logging

    monkeypatch.setenv("LOG_LEVEL", "INFO")
    logger = settings.configure_logging()
    logging.getLogger("amp_evaluation").warning("a library line with trace content")
    logger.info("scored a batch", extra={"fields": {"scores": 3}})
    lines = capsys.readouterr().err.strip().splitlines()
    assert len(lines) == 1 and '"scores": 3' in lines[0] and "trace content" not in lines[0]
