package database

const createInstancesTableSQL = `
CREATE TABLE IF NOT EXISTS instances (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  key TEXT UNIQUE NOT NULL,
  name TEXT NOT NULL UNIQUE,
  port INTEGER,
  status TEXT DEFAULT 'stopped',
  config TEXT DEFAULT '{}',
  gowa_version TEXT DEFAULT 'latest',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  error_message TEXT DEFAULT NULL
);`

var additiveInstanceColumns = []struct {
	name string
	sql  string
}{
	{"gowa_version", `ALTER TABLE instances ADD COLUMN gowa_version TEXT DEFAULT 'latest'`},
	{"error_message", `ALTER TABLE instances ADD COLUMN error_message TEXT DEFAULT NULL`},
}

// authTablesSQL creates the user management tables. Session and API key
// tokens are stored only as SHA-256 hashes; deleting a user cascades to
// its sessions and API keys.
var authTablesSQL = []string{
	`CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'user',
  is_active INTEGER NOT NULL DEFAULT 1,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);`,
	`CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at DATETIME NOT NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);`,
	`CREATE TABLE IF NOT EXISTS api_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  prefix TEXT NOT NULL,
  key_hash TEXT NOT NULL UNIQUE,
  last_used_at DATETIME DEFAULT NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);`,
	`CREATE INDEX IF NOT EXISTS idx_api_keys_user_id ON api_keys(user_id);`,
	`CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);`,
}

// resourceAnalyticsTablesSQL stores resource usage samples for the analytics
// feature: raw samples for a short window, and hourly rollups for longer
// ranges. Timestamps are Unix seconds. Rows go away with their instance.
var resourceAnalyticsTablesSQL = []string{
	`CREATE TABLE IF NOT EXISTS resource_samples (
  instance_id INTEGER NOT NULL REFERENCES instances(id) ON DELETE CASCADE,
  ts INTEGER NOT NULL,
  cpu_percent REAL NOT NULL,
  memory_mb REAL NOT NULL,
  disk_mb REAL
);`,
	`CREATE INDEX IF NOT EXISTS idx_resource_samples_instance_ts ON resource_samples(instance_id, ts);`,
	`CREATE INDEX IF NOT EXISTS idx_resource_samples_ts ON resource_samples(ts);`,
	`CREATE TABLE IF NOT EXISTS resource_rollups_hourly (
  instance_id INTEGER NOT NULL REFERENCES instances(id) ON DELETE CASCADE,
  hour INTEGER NOT NULL,
  cpu_avg REAL NOT NULL,
  cpu_max REAL NOT NULL,
  memory_avg REAL NOT NULL,
  memory_max REAL NOT NULL,
  disk_max REAL,
  samples INTEGER NOT NULL,
  PRIMARY KEY (instance_id, hour)
);`,
	`CREATE INDEX IF NOT EXISTS idx_resource_rollups_hour ON resource_rollups_hourly(hour);`,
}
