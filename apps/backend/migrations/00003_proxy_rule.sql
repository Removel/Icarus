-- +goose Up
-- 旧规则缺少路由，保留授权值但禁止自动启用。
ALTER TABLE permission RENAME TO proxy_rule;
ALTER TABLE proxy_rule
    ADD COLUMN target varchar(128),
    ADD COLUMN method varchar(16),
    ADD COLUMN path varchar(512),
    ADD COLUMN protocol varchar(16) NOT NULL DEFAULT 'http',
    ADD COLUMN enabled boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT proxy_rule_protocol CHECK (protocol IN ('http', 'sse', 'websocket')),
    ADD CONSTRAINT proxy_rule_route CHECK (
        (NOT enabled AND target IS NULL AND method IS NULL AND path IS NULL) OR
        (target IS NOT NULL AND method IS NOT NULL AND path IS NOT NULL AND
         (protocol <> 'websocket' OR method = 'GET'))
    ),
    ADD CONSTRAINT proxy_rule_unique_route UNIQUE (target, method, path);
