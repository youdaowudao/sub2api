SET LOCAL lock_timeout = '5s';

ALTER TABLE usage_dashboard_hourly
    ADD COLUMN image_requests BIGINT,
    ADD COLUMN image_tokens BIGINT,
    ADD COLUMN video_requests BIGINT,
    ADD COLUMN video_tokens BIGINT;

ALTER TABLE usage_dashboard_daily
    ADD COLUMN image_requests BIGINT,
    ADD COLUMN image_tokens BIGINT,
    ADD COLUMN video_requests BIGINT,
    ADD COLUMN video_tokens BIGINT;
