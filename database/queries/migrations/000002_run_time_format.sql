-- Runs stored before this migration hold time.Time.String() values such as
-- "2026-12-06 17:42:02.642253051 +0100 CET m=+0.012345678": local time with a
-- monotonic clock reading. Convert them to the format written since, UTC with
-- second precision: "2026-12-06 16:42:02+00:00". The offset is the token after
-- the first space following the seconds. Values that don't parse are kept.

-- +goose Up
-- +goose StatementBegin
UPDATE `run`
SET `started_at` = COALESCE(
    datetime(
        substr(`started_at`, 1, 19)
            || substr(`started_at`, 20 + instr(substr(`started_at`, 20), ' '), 3)
            || ':'
            || substr(`started_at`, 23 + instr(substr(`started_at`, 20), ' '), 2)
    ) || '+00:00',
    `started_at`
)
WHERE instr(substr(`started_at`, 12), ' ') > 0;

UPDATE `run`
SET `finished_at` = COALESCE(
    datetime(
        substr(`finished_at`, 1, 19)
            || substr(`finished_at`, 20 + instr(substr(`finished_at`, 20), ' '), 3)
            || ':'
            || substr(`finished_at`, 23 + instr(substr(`finished_at`, 20), ' '), 2)
    ) || '+00:00',
    `finished_at`
)
WHERE instr(substr(`finished_at`, 12), ' ') > 0;
-- +goose StatementEnd

-- +goose Down
-- The old values can't be restored, and the converted ones remain valid.
SELECT 1;
