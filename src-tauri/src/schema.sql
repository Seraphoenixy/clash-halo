CREATE TABLE IF NOT EXISTS meta (
      key   TEXT PRIMARY KEY,
      value TEXT NOT NULL
    );
CREATE TABLE IF NOT EXISTS subscriptions (
      id             TEXT PRIMARY KEY,
      name           TEXT NOT NULL,
      url            TEXT NOT NULL,
      enabled        INTEGER NOT NULL DEFAULT 1,
      auto_update    INTEGER NOT NULL DEFAULT 0,
      interval_min   INTEGER NOT NULL DEFAULT 1440,
      last_updated   INTEGER NOT NULL DEFAULT 0,
      last_error     TEXT,
      node_count     INTEGER NOT NULL DEFAULT 0,
      etag           TEXT,
      created_at     INTEGER NOT NULL DEFAULT 0,
      sort_index     INTEGER NOT NULL DEFAULT 0,
      kind           TEXT NOT NULL DEFAULT 'remote',
      group_id       TEXT,
      use_proxy      INTEGER,
      proxy_url      TEXT
    );
CREATE TABLE IF NOT EXISTS subscription_groups (
      id          TEXT PRIMARY KEY,
      name        TEXT NOT NULL,
      sort_index  INTEGER NOT NULL DEFAULT 0,
      created_at  INTEGER NOT NULL DEFAULT 0
    );
CREATE TABLE IF NOT EXISTS nodes (
      id           TEXT PRIMARY KEY,
      fingerprint  TEXT NOT NULL,
      name         TEXT NOT NULL,
      protocol     TEXT NOT NULL,
      server       TEXT NOT NULL,
      port         INTEGER NOT NULL,
      secrets      TEXT NOT NULL DEFAULT '{}',
      transport    TEXT NOT NULL DEFAULT '{}',
      tls          TEXT NOT NULL DEFAULT '{}',
      source       TEXT NOT NULL DEFAULT 'manual',
      profile_id   TEXT,
      sort_index   INTEGER NOT NULL DEFAULT 0,
      created_at   INTEGER NOT NULL DEFAULT 0,
      updated_at   INTEGER NOT NULL DEFAULT 0,
      extras       TEXT NOT NULL DEFAULT '{}',
      FOREIGN KEY (profile_id) REFERENCES subscriptions(id) ON DELETE SET NULL
    );
CREATE TABLE IF NOT EXISTS settings (
      key   TEXT PRIMARY KEY,
      value TEXT NOT NULL
    );
CREATE TABLE IF NOT EXISTS applied_config (
      version     INTEGER PRIMARY KEY,
      node_id     TEXT,
      node_name   TEXT,
      mode        TEXT NOT NULL,
      config_hash TEXT NOT NULL,
      payload     TEXT NOT NULL,
      created_at  INTEGER NOT NULL,
      rolled_back INTEGER NOT NULL DEFAULT 0
    );
CREATE TABLE IF NOT EXISTS import_log (
      id          INTEGER PRIMARY KEY AUTOINCREMENT,
      at          INTEGER NOT NULL,
      source      TEXT NOT NULL,
      format      TEXT NOT NULL,
      imported    INTEGER NOT NULL,
      skipped     INTEGER NOT NULL,
      failed      INTEGER NOT NULL,
      detail      TEXT
    );
CREATE UNIQUE INDEX IF NOT EXISTS idx_nodes_fingerprint ON nodes(fingerprint);
CREATE INDEX IF NOT EXISTS idx_nodes_profile ON nodes(profile_id,sort_index);
INSERT OR IGNORE INTO meta VALUES('schema_version','8');
INSERT OR IGNORE INTO subscriptions(id,name,url,kind,sort_index) VALUES('local','本地','','local',-1);
