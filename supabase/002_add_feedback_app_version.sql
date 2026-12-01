-- Upgrade: record the client app version and build number on each feedback row.
--
-- For databases created before these columns existed. Fresh databases get them from
-- 001_initial_schema.sql, and IF NOT EXISTS makes this script a safe no-op there.
-- Existing rows keep NULL (their version is unknown). Adding a nullable column with no
-- default is a metadata-only change in Postgres: no table rewrite, existing data untouched.
--
-- Apply this before deploying the server build that writes these columns; otherwise every
-- feedback INSERT fails. Older servers keep working after it is applied.

ALTER TABLE user_feedback
    ADD COLUMN IF NOT EXISTS app_version TEXT,
    ADD COLUMN IF NOT EXISTS build_number TEXT;

COMMENT ON COLUMN user_feedback.app_version IS 'CFBundleShortVersionString at submit time (NULL for older clients)';
COMMENT ON COLUMN user_feedback.build_number IS 'CFBundleVersion at submit time (NULL for older clients)';
