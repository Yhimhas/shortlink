-- 0001_create_links.sql：短链接表。
-- 服务启动时连上 Postgres 会自动执行这个文件（见 internal/shortener/postgres.go）。
-- 也可以手动跑：psql "$DATABASE_URL" -f migrations/0001_create_links.sql

CREATE TABLE IF NOT EXISTS links (
    code       TEXT PRIMARY KEY,
    url        TEXT NOT NULL,
    clicks     BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_links_created_at ON links (created_at DESC);
