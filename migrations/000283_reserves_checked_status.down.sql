UPDATE reserves SET status = 'checking' WHERE status = 'checked';

ALTER TABLE reserves DROP CONSTRAINT IF EXISTS reserves_status_check;
ALTER TABLE reserves
    ADD CONSTRAINT reserves_status_check CHECK ("status" IN ('new', 'checking', 'done'));
