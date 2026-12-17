-- +goose Up
CREATE TABLE IF NOT EXISTS service (
    service_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    service_name varchar(128) NOT NULL UNIQUE,
    url text,

    allow_agent_control boolean NOT NULL DEFAULT false,
    allow_user_control boolean NOT NULL DEFAULT false,

    service_key_hash varchar(64) NOT NULL UNIQUE,
    user_key_hash varchar(64) UNIQUE,
    user_key_encrypted bytea,
    agent_key_encrypted bytea,

    enabled boolean NOT NULL DEFAULT true,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT chk_service_name
        CHECK (service_name ~ '^[a-z0-9_-]+$' AND service_name NOT IN ('services', 'healthz')),

    CONSTRAINT chk_agent_control
        CHECK (
            NOT allow_agent_control OR (
                url IS NOT NULL
                AND btrim(url) <> ''
                AND agent_key_encrypted IS NOT NULL
            )
        ),

    CONSTRAINT chk_user_key_pair
        CHECK ((user_key_hash IS NULL) = (user_key_encrypted IS NULL)),

    CONSTRAINT chk_user_control
        CHECK (NOT allow_user_control OR user_key_hash IS NOT NULL)
);

-- +goose Down
DROP TABLE service;
