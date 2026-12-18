#!/usr/bin/env bash
# 初始化本地后端并应用当前的增量迁移，不启动常驻的 Go 进程。
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
umask 077

for tool in docker go openssl; do
    command -v "$tool" >/dev/null || { printf '缺少命令：%s\n' "$tool" >&2; exit 1; }
done
docker compose version >/dev/null

# 仅加载本地受信任的配置，默认不打印任何密码或 Key。
if [[ ! -e .env ]]; then
    touch .env
fi
chmod 600 .env
set -a
source ./.env
set +a
for name in ICARUS_BACKEND_POSTGRES_PASSWORD ICARUS_BACKEND_REDIS_PASSWORD ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY; do
    if [[ -z ${!name:-} ]]; then
        value=$(openssl rand -hex 32)
        printf '\n%s=%s\n' "$name" "$value" >> .env
        export "$name=$value"
    fi
done
if [[ ! $ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY =~ ^[[:xdigit:]]{64}$ ]]; then
    printf '加密主密钥必须为 64 位十六进制字符串。\n' >&2
    exit 1
fi

docker compose up -d --wait postgres redis nats

# 初始化 service、event 及聊天投递索引，只执行 Up 段。
for file in migrations/00001_service.sql migrations/00002_event.sql migrations/00003_event_chat.sql; do
    sql=$(<"$file")
    [[ $sql == '-- +goose Up'* && $sql == *'-- +goose Down'* ]] || { printf '建表文件格式错误：%s\n' "$file" >&2; exit 1; }
    printf '%s\n' "${sql%%-- +goose Down*}"
done | docker compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -1 -U icarus_admin -d icarus_backend -f -

GOPROXY="${GOPROXY:-https://goproxy.cn}" go run ./services/servicemanage/rpc/cmd/bootstrap
printf '后端初始化完成。重复执行不会替换已注册服务的凭据。\n'
