#!/usr/bin/env bash
# Ensure the dev datastores are up: postgres + redis (+ jaeger for tracing).
# Starts the existing containers, or creates them on a fresh machine, then waits for pg.
set -uo pipefail

start_or_run() {
  local name="$1"; shift
  if docker ps -a --format '{{.Names}}' | grep -qx "$name"; then
    docker start "$name" >/dev/null
  else
    echo "creating $name ..."
    docker run -d --name "$name" "$@" >/dev/null
  fi
}

start_or_run aap-pg    -p 5432:5432 -e POSTGRES_USER=aap -e POSTGRES_PASSWORD=aap -e POSTGRES_DB=aap pgvector/pgvector:pg16
start_or_run aap-redis -p 6379:6379 redis:7-alpine
start_or_run aap-jaeger -p 16686:16686 -p 4318:4318 jaegertracing/all-in-one:latest

# An aap-pg created from a plain postgres image has no pgvector, which the api schema needs.
# It is never recreated here (that would drop its data): warn and leave the choice to the developer.
PG_IMAGE="$(docker inspect -f '{{.Config.Image}}' aap-pg 2>/dev/null)"
case "$PG_IMAGE" in
  pgvector/*) ;;
  *) echo "WARNING: container aap-pg runs image '$PG_IMAGE' (no pgvector); the api needs pgvector/pgvector:pg16." >&2
     echo "         Back up its data, remove the container yourself, then re-run this script." >&2 ;;
esac

echo -n "waiting for postgres "
for _ in $(seq 1 30); do
  if docker exec aap-pg pg_isready -U aap >/dev/null 2>&1; then echo "ready"; exit 0; fi
  echo -n "."; sleep 1
done
echo "postgres not ready in time" >&2; exit 1
