-- +goose Up
-- 聊天只登记投递标识和请求指纹，消息、图片引用、请求选项均不入事件表。
ALTER TABLE event
    ADD COLUMN IF NOT EXISTS kind varchar(16) NOT NULL DEFAULT 'observation',
    ADD COLUMN IF NOT EXISTS workspace_key varchar(128),
    ADD COLUMN IF NOT EXISTS submission_id varchar(128),
    ADD COLUMN IF NOT EXISTS request_hash varchar(64),
    ADD COLUMN IF NOT EXISTS queued_at timestamptz;

CREATE UNIQUE INDEX IF NOT EXISTS idx_event_chat_submission
    ON event (service_id, workspace_key, session_id, submission_id) WHERE kind = 'chat';

-- +goose Down
DROP INDEX IF EXISTS idx_event_chat_submission;
ALTER TABLE event
    DROP COLUMN IF EXISTS queued_at,
    DROP COLUMN IF EXISTS request_hash,
    DROP COLUMN IF EXISTS submission_id,
    DROP COLUMN IF EXISTS workspace_key,
    DROP COLUMN IF EXISTS kind;
