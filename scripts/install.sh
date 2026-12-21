#!/usr/bin/env bash
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
if [[ ${1:-} == --dev ]]; then exec make -C "$root" install-dev; fi
exec "$root/icarus" init "$@"
