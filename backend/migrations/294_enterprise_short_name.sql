-- Existing companies retain their original name until a manager sets a short name.
ALTER TABLE enterprises ADD COLUMN short_name TEXT;
