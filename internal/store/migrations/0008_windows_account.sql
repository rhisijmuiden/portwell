-- Windows account that owns the files a user creates on NTFS storage, so
-- they do not end up owned by the account the service runs under.
ALTER TABLE users ADD COLUMN windows_account TEXT NOT NULL DEFAULT '';
