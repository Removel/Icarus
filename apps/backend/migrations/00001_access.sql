-- +goose Up
CREATE TABLE identity (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    identity_type varchar(16) NOT NULL UNIQUE CHECK (identity_type IN ('user', 'agent')),
    username varchar(64) UNIQUE,
    password_hash text,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((identity_type = 'user' AND username IS NOT NULL AND password_hash IS NOT NULL)
        OR (identity_type = 'agent' AND username IS NULL AND password_hash IS NULL))
);

INSERT INTO identity (identity_type) VALUES ('agent');
