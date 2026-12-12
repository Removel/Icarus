-- +goose Up
-- 兼容已通过旧版 Access 迁移建表的环境，保留已有规则。
CREATE TABLE IF NOT EXISTS permission (
    action varchar(128) PRIMARY KEY,
    allow_user boolean NOT NULL DEFAULT false,
    allow_agent boolean NOT NULL DEFAULT false,
    description text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
