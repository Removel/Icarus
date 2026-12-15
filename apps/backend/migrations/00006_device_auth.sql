-- +goose Up
ALTER TABLE device
    ADD COLUMN access_key_hash varchar(64),
    ADD COLUMN login_expires_at timestamptz,
    ADD COLUMN allow_control boolean NOT NULL DEFAULT true,
    ADD COLUMN local_agent boolean NOT NULL DEFAULT false;

UPDATE device SET local_agent = service_paired;

ALTER TABLE device
    DROP COLUMN service_paired,
    ALTER COLUMN local_agent DROP DEFAULT;
