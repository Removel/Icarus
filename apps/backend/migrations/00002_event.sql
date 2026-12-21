-- +goose Up
CREATE TABLE IF NOT EXISTS event (
    event_id uuid PRIMARY KEY,

    -- 事件来源
    service_id uuid NOT NULL,
    source varchar(128) NOT NULL,
    identity_type varchar(16) NOT NULL,
    sender varchar(128) NOT NULL,
    user_id varchar(128),

    -- 事件内容
    priority varchar(16) NOT NULL DEFAULT 'normal',
    content text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}',

    -- 事件投递
    target_service_id uuid,
    delivery_status varchar(16) NOT NULL DEFAULT 'pending',

    -- Agent 处理信息
    channel_id varchar(128),
    session_id varchar(128),
    task_id varchar(128),

    -- Agent 处理结果
    status varchar(32),
    outcome varchar(32),
    summary text,
    draft_reply text,
    approval_request jsonb,
    error text,

    -- 时间记录
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz,
    completed_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT chk_event_identity_type
        CHECK (identity_type IN ('user', 'service')),

    CONSTRAINT chk_event_priority
        CHECK (priority IN ('normal', 'urgent')),

    CONSTRAINT chk_event_delivery_status
        CHECK (delivery_status IN ('pending', 'delivered', 'failed')),

    CONSTRAINT chk_event_status
        CHECK (status IN (
            'in_progress', 'blocked', 'waiting_approval', 'completed'
        )),

    CONSTRAINT chk_event_outcome
        CHECK (outcome IN (
            'ignored', 'silent_noted', 'replied', 'needs_user', 'failed'
        ))
);

CREATE INDEX IF NOT EXISTS idx_event_created_at ON event (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_event_service_created_at ON event (service_id, created_at DESC);

-- +goose Down
DROP TABLE event;
