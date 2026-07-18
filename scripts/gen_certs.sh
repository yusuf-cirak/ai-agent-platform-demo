#!/usr/bin/env bash
# Generate a throwaway CA + server + client certs for worker<->control-plane mTLS.
# Idempotent: skips if they already exist. Demo certs only — regenerate for real use.
# Output: apps/worker/certs/ (inside the worker image build context).
set -euo pipefail
export MSYS_NO_PATHCONV=1  # Git Bash: keep openssl -subj "/CN=..." from becoming a Windows path
DIR="$(cd "$(dirname "$0")/.." && pwd)/apps/worker/certs"
mkdir -p "$DIR"
cd "$DIR"

if [ -f ca.crt ] && [ -f server.crt ] && [ -f client.crt ]; then
  echo "certs already present in $DIR"
  exit 0
fi

# CA
openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 3650 \
  -subj "/CN=aap-ca" 2>/dev/null

# server cert — SANs cover how workers dial the control plane
openssl req -newkey rsa:2048 -nodes -keyout server.key -out server.csr \
  -subj "/CN=aap-control-plane" 2>/dev/null
printf "subjectAltName=DNS:host.docker.internal,DNS:localhost,IP:127.0.0.1\n" > san.ext
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out server.crt -days 3650 \
  -extfile san.ext 2>/dev/null

# client cert — proves "a legitimate worker pod" (per-pod identity stays in the token)
openssl req -newkey rsa:2048 -nodes -keyout client.key -out client.csr \
  -subj "/CN=aap-worker" 2>/dev/null
openssl x509 -req -in client.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out client.crt -days 3650 2>/dev/null

rm -f ./*.csr ./*.srl san.ext
echo "mTLS certs generated in $DIR"
