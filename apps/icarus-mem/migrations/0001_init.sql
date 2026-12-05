-- icarus-mem 初始表结构迁移（PostgreSQL 17 + pgvector）
-- 覆盖 memory、event、rule、entity、knowledge、channel、link 七表及并发唯一/查询索引。

CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS memory (
    id           uuid PRIMARY KEY,
    kind         text NOT NULL CHECK (kind IN ('entity', 'event', 'rule', 'knowledge')),
    status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived', 'deleted')),
    tier         text NOT NULL CHECK (tier IN ('short', 'mid', 'long')),
    importance   real NOT NULL CHECK (importance >= 0 AND importance <= 1),
    source_trust real NOT NULL CHECK (source_trust >= 0 AND source_trust <= 1),
    source       text NOT NULL,
    source_ref   text,
    decay_days   real CHECK (decay_days IS NULL OR (decay_days > 0 AND decay_days < 'Infinity'::real)),
    last_used_at timestamptz,
    use_count    integer NOT NULL DEFAULT 0 CHECK (use_count >= 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    embedding    vector
);

CREATE INDEX IF NOT EXISTS idx_memory_status_kind_tier
    ON memory (status, kind, tier);

CREATE INDEX IF NOT EXISTS idx_memory_decay_scan
    ON memory (COALESCE(last_used_at, created_at), id)
    WHERE status = 'active' AND decay_days IS NOT NULL;

CREATE TABLE IF NOT EXISTS event (
    memory_id  uuid PRIMARY KEY REFERENCES memory (id) ON DELETE CASCADE,
    content    text NOT NULL,
    time_text  text,
    time_range tstzrange
);

CREATE TABLE IF NOT EXISTS rule (
    memory_id uuid PRIMARY KEY REFERENCES memory (id) ON DELETE CASCADE,
    content   text NOT NULL,
    condition text
);

CREATE TABLE IF NOT EXISTS entity (
    memory_id   uuid PRIMARY KEY REFERENCES memory (id) ON DELETE CASCADE,
    node_type   text NOT NULL CHECK (node_type IN ('entity', 'attribute')),
    entity_type text,
    name        text,
    attr_key    text,
    attr_value  jsonb,
    CHECK (
        (node_type = 'entity' AND entity_type IS NOT NULL AND name IS NOT NULL AND attr_key IS NULL AND attr_value IS NULL)
        OR
        (node_type = 'attribute' AND entity_type IS NULL AND name IS NULL AND attr_key IS NOT NULL AND attr_value IS NOT NULL)
    )
);

CREATE TABLE IF NOT EXISTS knowledge (
    memory_id         uuid PRIMARY KEY REFERENCES memory (id) ON DELETE CASCADE,
    title             text NOT NULL,
    description       text NOT NULL,
    tags              text[] NOT NULL DEFAULT '{}'::text[],
    document_path     text NOT NULL,
    document_revision text NOT NULL,
    content_hash      text NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_knowledge_tags
    ON knowledge USING GIN (tags);

CREATE TABLE IF NOT EXISTS channel (
    id          uuid PRIMARY KEY,
    name        text NOT NULL,
    description text NOT NULL,
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived', 'deleted')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_channel_active_name
    ON channel (name)
    WHERE status = 'active';

CREATE TABLE IF NOT EXISTS link (
    id          uuid PRIMARY KEY,
    from_kind   text NOT NULL CHECK (from_kind IN ('memory', 'channel')),
    from_ref    uuid NOT NULL,
    to_kind     text NOT NULL CHECK (to_kind IN ('memory', 'channel')),
    to_ref      uuid NOT NULL,
    category    text NOT NULL CHECK (category IN ('related', 'identity', 'attribute', 'evolution', 'membership')),
    description text NOT NULL,
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived', 'deleted')),
    source      text NOT NULL,
    source_ref  text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT (from_kind = to_kind AND from_ref = to_ref))
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_link_active_tuple
    ON link (from_kind, from_ref, to_kind, to_ref, category)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_link_from_status
    ON link (from_kind, from_ref, status);

CREATE INDEX IF NOT EXISTS idx_link_to_status
    ON link (to_kind, to_ref, status);
