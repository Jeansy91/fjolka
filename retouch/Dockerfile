# Optional cover retouch service. Builds for linux/amd64 and linux/arm64.
FROM python:3.15-slim@sha256:b70a7fb3e60ceaf202ec9643be7d05cfddd334840ec58c54cda64242d743e41d

ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_NO_CACHE_DIR=1 \
    FJOLKA_RETOUCH_MODEL_DIR=/models

WORKDIR /srv
COPY requirements.txt .
RUN pip install -r requirements.txt

RUN useradd --system --uid 10001 --home-dir /srv retouch \
    && mkdir /models && chown retouch /models
COPY app ./app

USER retouch
VOLUME /models
EXPOSE 8091

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD python -c "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8091/health', timeout=4).status == 200 else 1)"

CMD ["python", "-m", "app"]
