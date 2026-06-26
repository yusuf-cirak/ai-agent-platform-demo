# Ephemeral agent worker image. One pod per session; runs `python -m worker` then exits.
FROM python:3.13-slim

WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY worker/ ./worker/

# LOCAL_DB lives on the pod's ephemeral fs; gone when the Job pod dies (by design).
ENV LOCAL_DB=/tmp/session.db
ENTRYPOINT ["python", "-m", "worker"]
