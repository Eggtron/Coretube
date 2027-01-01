package store

// migrations are applied in order; PRAGMA user_version holds the number applied.
// Never edit an entry that has shipped, only append.
var migrations = []string{`
CREATE TABLE users(
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  is_admin INTEGER NOT NULL DEFAULT 0,
  disabled INTEGER NOT NULL DEFAULT 0,
  totp_secret TEXT NOT NULL DEFAULT '',
  totp_enabled INTEGER NOT NULL DEFAULT 0,
  totp_last_step INTEGER NOT NULL DEFAULT 0,
  webauthn_id BLOB NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE recovery_codes(
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash TEXT NOT NULL,
  PRIMARY KEY(user_id, code_hash)
) WITHOUT ROWID;
CREATE TABLE sessions(
  id INTEGER PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  user_agent TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  last_seen INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE TABLE passkeys(
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  cred_id BLOB NOT NULL UNIQUE,
  data TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  last_used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;
CREATE TABLE creators(
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  platform TEXT NOT NULL,
  key TEXT NOT NULL COLLATE NOCASE, -- stable identity: channel id on YouTube, else the handle
  handle TEXT NOT NULL,
  name TEXT NOT NULL,
  url TEXT NOT NULL DEFAULT '',
  avatar_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE(user_id, platform, key)
);
CREATE TABLE subscriptions(
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  creator_id INTEGER REFERENCES creators(id) ON DELETE SET NULL,
  platform TEXT NOT NULL,
  kind TEXT NOT NULL,
  url TEXT NOT NULL,
  name TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  interval_min INTEGER NOT NULL,
  tabs TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL,
  quality TEXT NOT NULL,
  codec TEXT NOT NULL,
  audio_format TEXT NOT NULL,
  title_regex TEXT NOT NULL DEFAULT '',
  skip_members INTEGER NOT NULL DEFAULT 1,
  backfill INTEGER NOT NULL DEFAULT 0,
  initialized INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  last_checked INTEGER NOT NULL DEFAULT 0,
  next_check INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  fail_count INTEGER NOT NULL DEFAULT 0,
  UNIQUE(user_id, url)
);
CREATE TABLE seen(
  subscription_id INTEGER NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
  ext_id TEXT NOT NULL,
  PRIMARY KEY(subscription_id, ext_id)
) WITHOUT ROWID;
CREATE TABLE jobs(
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  subscription_id INTEGER REFERENCES subscriptions(id) ON DELETE SET NULL,
  platform TEXT NOT NULL,
  url TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL,
  quality TEXT NOT NULL,
  codec TEXT NOT NULL,
  audio_format TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'queued',
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  media_id INTEGER REFERENCES media(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX jobs_status ON jobs(status, next_attempt);
CREATE INDEX jobs_user ON jobs(user_id, id);
CREATE TABLE media(
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  creator_id INTEGER REFERENCES creators(id) ON DELETE SET NULL,
  subscription_id INTEGER REFERENCES subscriptions(id) ON DELETE SET NULL,
  platform TEXT NOT NULL,
  ext_id TEXT NOT NULL,
  mode TEXT NOT NULL,
  kind TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  source_url TEXT NOT NULL DEFAULT '',
  duration REAL NOT NULL DEFAULT 0,
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  has_thumb INTEGER NOT NULL DEFAULT 0,
  published_at INTEGER NOT NULL,
  downloaded_at INTEGER NOT NULL,
  favorite INTEGER NOT NULL DEFAULT 0,
  UNIQUE(user_id, platform, ext_id, mode)
);
CREATE INDEX media_downloaded ON media(user_id, downloaded_at DESC, id DESC);
CREATE INDEX media_published ON media(user_id, published_at DESC, id DESC);
CREATE INDEX media_creator ON media(creator_id);
CREATE TABLE media_files(
  id INTEGER PRIMARY KEY,
  media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
  idx INTEGER NOT NULL,
  kind TEXT NOT NULL,
  storage TEXT NOT NULL,
  key TEXT NOT NULL,
  mime TEXT NOT NULL,
  size INTEGER NOT NULL,
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX media_files_media ON media_files(media_id, idx);
CREATE INDEX media_files_storage ON media_files(storage, id);
CREATE TABLE albums(
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE album_items(
  album_id INTEGER NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
  media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
  added_at INTEGER NOT NULL,
  PRIMARY KEY(album_id, media_id)
) WITHOUT ROWID;
CREATE INDEX album_items_media ON album_items(media_id);
`,
	// New posts overtake the back catalogue of a freshly added subscription.
	`ALTER TABLE jobs ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`,
	// What the user deleted, so that subscriptions never load it again. Earlier
	// deletions are recovered from finished jobs that lost their medium.
	`CREATE TABLE deleted(
	  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	  platform TEXT NOT NULL,
	  ext_id TEXT NOT NULL,
	  PRIMARY KEY(user_id, platform, ext_id)
	) WITHOUT ROWID;
	INSERT OR IGNORE INTO deleted SELECT j.user_id,j.platform,s.ext_id FROM jobs j JOIN seen s ON s.subscription_id=j.subscription_id
	WHERE j.status='done' AND j.media_id IS NULL AND instr(j.url,s.ext_id)>0`,
	// Snapshots are pictures taken from a video (parent) at a time in seconds.
	// snap_at stays when the video goes. brightness and contrast: how to show it.
	`ALTER TABLE media ADD COLUMN parent_id INTEGER REFERENCES media(id) ON DELETE SET NULL;
	ALTER TABLE media ADD COLUMN snap_at REAL;
	ALTER TABLE media ADD COLUMN brightness REAL NOT NULL DEFAULT 1;
	ALTER TABLE media ADD COLUMN contrast REAL NOT NULL DEFAULT 1;
	CREATE INDEX media_parent ON media(parent_id) WHERE parent_id IS NOT NULL`,
	// SQLite hands out the id of a deleted last row again, but browsers keep
	// files and thumbnails by id.
	`CREATE TABLE last_ids(name TEXT PRIMARY KEY, id INTEGER NOT NULL) WITHOUT ROWID;
	INSERT INTO last_ids SELECT 'media',coalesce(max(id),0) FROM media;
	INSERT INTO last_ids SELECT 'media_files',coalesce(max(id),0) FROM media_files`,
	// How much the single frame view sharpens a video, from 0 to 1.
	`ALTER TABLE media ADD COLUMN sharpness REAL NOT NULL DEFAULT 0;
	ALTER TABLE media ADD COLUMN clarity REAL NOT NULL DEFAULT 0`,
	// Set on the sharper version of a snapshot, which stands beside the original.
	`ALTER TABLE media_files ADD COLUMN ai INTEGER NOT NULL DEFAULT 0`,
	// Downloads of a stopped subscription are held, outside of the queue.
	`UPDATE jobs SET status='held' WHERE status='queued' AND subscription_id IN (SELECT id FROM subscriptions WHERE enabled=0);
	CREATE INDEX jobs_held ON jobs(subscription_id) WHERE status='held'`,
}
