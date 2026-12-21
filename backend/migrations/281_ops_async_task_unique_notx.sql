CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_ops_error_logs_async_task
ON ops_error_logs ((async_task->>'task_id'), (async_task->>'dedupe_key'))
WHERE async_task IS NOT NULL;
