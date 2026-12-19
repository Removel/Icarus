#!/usr/bin/env bash
# Build on the same OS, CPU and Python minor version as the target server.
set -euo pipefail
cd -- "$(dirname -- "$0")/.."
root=$PWD
if [[ -e runtime && ! -f runtime/.icarus-runtime ]]; then
    printf 'Refusing to replace unmanaged %s/runtime\n' "$root" >&2
    exit 1
fi
stage=$(mktemp -d "$root/.icarus-build.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
out=$stage/runtime
mkdir -p "$out"/{agent/{packages/gateway_protocol,wheels},backend/etc,memory,webui/{apps/shell,server}}

for pair in service:servicemanage event:event; do
    name=${pair%:*} app=${pair#*:}
    for kind in rpc api; do
        src=services/$app/$kind
        go -C apps/backend build -mod=readonly -trimpath -ldflags='-s -w' -o "$out/backend/$name-$kind" "./$src"
        cp apps/backend/"$src"/etc/*.yaml "$out/backend/etc/$name-$kind.yaml"
    done
done
go -C apps/backend build -mod=readonly -trimpath -ldflags='-s -w' -o "$out/backend/bootstrap" ./services/servicemanage/rpc/cmd/bootstrap
go -C apps/icarus-mem build -mod=readonly -trimpath -ldflags='-s -w' -o "$out/memory/icarus-mem" ./cmd/icarus-mem
cp -R apps/backend/migrations "$out/backend/"
cp -R apps/icarus-mem/migrations "$out/memory/"

py=apps/agent/.venv/bin/python
[[ -x $py ]] || bash apps/agent/scripts/install.sh
# A wheel built in-place can retain removed plugins from an old build/lib.
mkdir -p "$stage/agent/src"
cp apps/agent/{pyproject.toml,requirements.txt} "$stage/agent/"
cp -R apps/agent/src/{agent_app,icarus} "$stage/agent/src/"
"$py" -m pip wheel --disable-pip-version-check -q -w "$out/agent/wheels" "$stage/agent"
cp packages/__init__.py "$out/agent/packages/"
cp packages/gateway_protocol/*.py "$out/agent/packages/gateway_protocol/"
cp apps/agent/src/agent_app/resources/default_settings.json "$out/agent/settings.json"

bash apps/webui/scripts/install.sh
cp apps/webui/server/*.mjs "$out/webui/server/"
cp -R apps/webui/apps/shell/dist "$out/webui/apps/shell/"
touch "$out/.icarus-runtime"
if [[ -d runtime ]]; then mv runtime "$stage/previous"; fi
mv "$out" runtime
if [[ ${1:-} != --runtime ]]; then
    mkdir -p dist
    install -m 600 .example.env "$stage/.env"
    file="dist/icarus-$(go env GOOS)-$(go env GOARCH)-$($py -c 'import sys;print(sys.implementation.cache_tag)').tar.gz"
    tar -czf "$stage/release.tar.gz" icarus icarus.toml cli/*.py cli/compose.yaml runtime LICENSE THIRD_PARTY_NOTICES.md -C "$stage" .env
    mv "$stage/release.tar.gz" "$file"
    printf '分发包: %s\n' "$file"
fi
