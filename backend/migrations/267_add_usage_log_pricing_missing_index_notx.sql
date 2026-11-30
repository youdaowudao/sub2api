-- Keep the dashboard query restricted to recorded pricing anomalies.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_pricing_missing_created_at
    ON usage_logs (created_at)
    WHERE pricing_missing_model IS NOT NULL;
