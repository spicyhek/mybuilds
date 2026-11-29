-- The subject line and author of an application release's source commit,
-- from the workflow run's head commit. Config releases keep theirs in
-- gitops_subject and gitops_author.
ALTER TABLE releases ADD COLUMN source_subject TEXT;
ALTER TABLE releases ADD COLUMN source_author TEXT;
