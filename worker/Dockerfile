# Ephemeral agent worker. Multi-stage + non-root + no bytecode so it runs under a
# hardened pod (readOnlyRootFilesystem, runAsNonRoot). One session per pod, then exits.
FROM python:3.13-slim AS build
WORKDIR /build
COPY requirements.txt .
RUN pip install --no-cache-dir --target=/deps -r requirements.txt

FROM python:3.13-slim
WORKDIR /app
# PYTHONDONTWRITEBYTECODE: no .pyc writes (root fs is read-only). LOCAL_DB on the
# writable /tmp emptyDir. /workspace is the writable scratch (skill-driven later).
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PYTHONPATH=/deps \
    LOCAL_DB=/tmp/session.db
COPY --from=build /deps /deps
COPY worker/ ./worker/
# Non-root uid 1000 (matches the pod securityContext).
RUN useradd -u 1000 -m -s /usr/sbin/nologin appuser
USER 1000
ENTRYPOINT ["python", "-m", "worker"]
