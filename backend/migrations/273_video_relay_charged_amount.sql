ALTER TABLE video_relay_tasks ADD COLUMN charged_amount DECIMAL(20,8);
ALTER TABLE video_relay_tasks ADD CONSTRAINT video_relay_charged_amount_check
    CHECK (charged_amount IS NULL OR (billing_state = 'charged' AND charged_amount >= 0 AND charged_amount <= hold_amount));
