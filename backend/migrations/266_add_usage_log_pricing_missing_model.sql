-- Non-NULL means the recorded billing result fell back due to missing pricing.
-- Empty text preserves a missing-price result for which the model name is unknown.
-- Historical rows remain NULL: do not infer missing pricing from zero cost.
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS pricing_missing_model TEXT;
