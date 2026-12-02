SET LOCAL lock_timeout = '5s';
ALTER TABLE groups ADD COLUMN IF NOT EXISTS video_presentation JSONB NULL;
COMMENT ON COLUMN groups.video_presentation IS '视频模型的客户说明和显示顺序；NULL 表示无人工设置';
