#!/usr/bin/env bash
# Build the control-plane (api) binary. Called by Tilt's api resource (a plain script avoids
# the Windows cwd/quoting issues of an inline `bash -c 'cd ... && go build'`).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT/apps/api"
go build -o "$ROOT/bin/aapcp.exe" ./cmd/server
echo "built $ROOT/bin/aapcp.exe"
