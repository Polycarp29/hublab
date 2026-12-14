-- A deployed app's environment, encrypted with the hub's own key.
ALTER TABLE jobs ADD COLUMN env BLOB;
