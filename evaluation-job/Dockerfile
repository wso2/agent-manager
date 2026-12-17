# Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
#
# WSO2 LLC. licenses this file to you under the Apache License,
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

# Production Dockerfile for AMP Evaluation Monitor Job
# Builds amp-evaluation SDK directly from source in libs/amp-evaluation
# Build context: project root

FROM public.ecr.aws/docker/library/python:3.11-alpine

LABEL org.opencontainers.image.source="https://github.com/wso2/ai-agent-management-platform"
LABEL org.opencontainers.image.description="AMP Evaluation Monitor - AI Agent evaluation job for monitoring workflows"
LABEL org.opencontainers.image.licenses="Apache-2.0"

WORKDIR /app

# Install system dependencies
RUN apk add --no-cache git 'ca-certificates>=20261020' 'ca-certificates-bundle>=20261020' 'krb5-libs>=1.22.3-r0' 'sqlite-libs>=3.54.1-r1'

# Install amp-evaluation SDK from local source
# This is temporary until amp-evaluation is published to PyPI. It allows us to use the latest code without needing a release.
COPY libs/amp-evaluation/pyproject.toml libs/amp-evaluation/README.md ./sdk/
COPY libs/amp-evaluation/src/ ./sdk/src/
COPY evaluation-job/requirements.txt ./
RUN pip install --no-cache-dir --prefer-binary ./sdk -r requirements.txt

# Copy the job entrypoint
COPY evaluation-job/main.py ./

# Create non-root user
RUN adduser -D -u 1000 ampuser && \
    chown -R ampuser:ampuser /app

USER ampuser

# Set Python to run in unbuffered mode for better logging
ENV PYTHONUNBUFFERED=1

# Argo tracks the evaluation job by its exit status.
HEALTHCHECK NONE

# Run the monitor job
ENTRYPOINT ["python", "main.py"]
