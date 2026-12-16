-- +goose Up
ALTER TABLE audit_log ADD COLUMN ip_address INET;
ALTER TABLE audit_log RENAME COLUMN action TO event;
DROP TABLE IF EXISTS legacy_sessions;
CREATE TABLE "Feature_Flags" (
    "Key" VARCHAR(64) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT false,
    CONSTRAINT feature_flags_pk PRIMARY KEY ("Key")
);

-- +goose Down
ALTER TABLE audit_log RENAME COLUMN event TO action;
ALTER TABLE audit_log DROP COLUMN ip_address;
CREATE TABLE legacy_sessions (token TEXT, user_id BIGINT);
DROP TABLE "Feature_Flags";
