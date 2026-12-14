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

import pytest

import settings


def test_defaults_are_the_architecture_limits():
    cfg = settings.load({})
    assert cfg.custom_code
    assert (cfg.max_traces, cfg.batch_seconds, cfg.port) == (20, 600, 8080)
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


def test_custom_code_switch():
    assert not settings.load({"EVALUATION_RUNNER_CUSTOM_CODE": "off"}).custom_code
    assert settings.load({"EVALUATION_RUNNER_CUSTOM_CODE": "ON"}).custom_code
    with pytest.raises(ValueError, match="on or off"):
        settings.load({"EVALUATION_RUNNER_CUSTOM_CODE": "maybe"})


def test_logs_keep_only_runner_records(capsys):
    import logging

    logger = settings.configure_logging()
    logging.getLogger("amp_evaluation").warning("a library line with trace content")
    logger.info("scored a batch", extra={"fields": {"scores": 3}})
    lines = capsys.readouterr().err.strip().splitlines()
    assert len(lines) == 1 and '"scores": 3' in lines[0] and "trace content" not in lines[0]
