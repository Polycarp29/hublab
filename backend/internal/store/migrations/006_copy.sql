-- Jobs for a single file, and copies that are forgotten once they have worked.
ALTER TABLE sync_jobs ADD COLUMN file TEXT NOT NULL DEFAULT '';    -- in src_path; '' = the whole folder
ALTER TABLE sync_jobs ADD COLUMN once INTEGER NOT NULL DEFAULT 0;
