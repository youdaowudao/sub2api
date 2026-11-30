SET LOCAL lock_timeout = '5s';
CREATE INDEX video_relay_tasks_user_list_idx ON video_relay_tasks (user_id, created_at DESC, task_id DESC);
CREATE INDEX video_relay_tasks_key_list_idx ON video_relay_tasks (api_key_id, created_at DESC, task_id DESC);
CREATE INDEX video_relay_tasks_user_held_list_idx ON video_relay_tasks (user_id, created_at DESC, task_id DESC)
    WHERE billing_state = 'held';
