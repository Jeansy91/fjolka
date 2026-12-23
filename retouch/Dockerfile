# Optional cover retouch service. Builds for linux/amd64 and linux/arm64.
# Stages: base (dependencies and app), test (pytest, run by CI with `--target test`)
# and the runtime image, which must stay the last stage.
FROM python:3.14-slim@sha256:03d49e06b761277805c529646a538515c22d7b1e2240fc62b704b0e027a2ae2e AS base

ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_NO_CACHE_DIR=1 \
    FJOLKA_RETOUCH_MODEL_DIR=/models

# Debian security updates that are newer than the pinned base image (Trivy flags them).
# CI sets PACKAGES_DATE to the current day, so a cached layer is at most a day old.
ARG PACKAGES_DATE
RUN apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /srv
COPY requirements.txt .
RUN pip install -r requirements.txt

RUN useradd --system --uid 10001 --home-dir /srv retouch \
    && mkdir /models && chown retouch /models
COPY app ./app

# Tests run with the exact image Python. Tests that need the LaMa model skip without it.
FROM base AS test
COPY requirements-dev.txt .
RUN pip install -r requirements-dev.txt
COPY tests ./tests
RUN python -m pytest -q

# Runtime image (keep last, so a plain `docker build` produces it).
FROM base

# pip is not needed at runtime, and its vendored SBOM lists an old setuptools that Trivy flags.
RUN python -m pip uninstall -y --root-user-action=ignore pip

USER retouch
VOLUME /models
EXPOSE 8091

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD python -c "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8091/health', timeout=4).status == 200 else 1)"

CMD ["python", "-m", "app"]
