-- +goose Up
CREATE TABLE device (
    device_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_name varchar(128) NOT NULL,
    service_paired boolean NOT NULL DEFAULT false,
    user_last_login_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
