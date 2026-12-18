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


# evaluation-runner: asks observability-controller for batches of traces, scores them and runs custom
# evaluator code in a locked-down sandbox. Build context: the repository root. Run it with the
# settings in README.md: read-only, no network but the server's and the judge's, and only the
# SETUID, SETGID and KILL capabilities.

FROM public.ecr.aws/docker/library/python:3.13.18-alpine3.25@sha256:b47659d21a60135f52f162f9a9234784dcef99bdbaf6cd57c8486bfd0eddb29d

LABEL org.opencontainers.image.source="https://github.com/wso2/ai-agent-management-platform"
LABEL org.opencontainers.image.description="AMP evaluation runner: scores agent traces with built-in, judge and custom evaluators"
LABEL org.opencontainers.image.licenses="Apache-2.0"

# libseccomp for the sandbox's system call filter; tini reaps what the sandbox leaves behind.
RUN apk add --no-cache libseccomp=2.6.2-r0 tini=0.19.0-r3 \
    ca-certificates=20261020-r0 ca-certificates-bundle=20261020-r0

COPY libs/amp-evaluation/pyproject.toml libs/amp-evaluation/README.md /build/sdk/
COPY libs/amp-evaluation/src/ /build/sdk/src/
COPY evaluation-job/requirements.txt evaluation-job/constraints.txt /build/
RUN pip install --no-cache-dir --prefer-binary -c /build/constraints.txt /build/sdk -r /build/requirements.txt \
    && pip check \
    && rm -rf /build

# The sandbox user: its own ID, no home, no shell. /sandbox is its temp folder, a tmpfs at run time.
RUN addgroup -S -g 47110 sandbox \
    && adduser -S -D -H -u 47110 -G sandbox -h /sandbox -s /sbin/nologin sandbox \
    && mkdir /sandbox && chown sandbox:sandbox /sandbox && chmod 0755 /sandbox \
    && find / -xdev -type f -perm /6000 -exec chmod a-s {} + \
    && chmod 0700 /tmp /var/tmp

# The harness's files: root's only, so the sandbox can't read them.
COPY evaluation-job/main.py evaluation-job/scorer.py evaluation-job/sandbox.py evaluation-job/sandbox_child.py \
     evaluation-job/settings.py evaluation-job/prompts.py /app/
RUN python -m compileall -q /app && chmod -R go-rwx /app

ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1
EXPOSE 8080
# /healthz answers 503 once the work loop stalls, which urlopen raises on. The port
# comes from the runner's own settings, so a blank or custom value matches it.
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
    CMD ["python", "-c", "import sys, urllib.request; sys.path.insert(0, '/app'); import settings; urllib.request.urlopen('http://127.0.0.1:%d/healthz' % settings.load().port, timeout=4)"]
WORKDIR /
ENTRYPOINT ["/sbin/tini", "--", "python", "/app/main.py"]
