-- +goose Up
CREATE TABLE agent_instance (
    device_id uuid PRIMARY KEY,
    name varchar(128) NOT NULL,
    endpoint varchar(512) NOT NULL,
    agent_key_hash bytea NOT NULL CHECK (octet_length(agent_key_hash) = 32),
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
