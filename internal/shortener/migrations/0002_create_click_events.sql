-- 0002_create_click_events.sql：点击事件表。
-- 第 3 周：每次跳转（GET /:code）记一条事件，用来做按天统计。
-- 点击总数仍以 links.clicks 为准（Resolve 里那条原子 UPDATE），
-- 这张表只用来算每天的点击分布。
-- 服务启动时连上 Postgres 会自动执行这个文件（见 internal/shortener/postgres.go）。
-- 也可以手动跑：psql "$DATABASE_URL" -f migrations/0002_create_click_events.sql

CREATE TABLE IF NOT EXISTS click_events (
    id         BIGSERIAL PRIMARY KEY,
    code       TEXT NOT NULL,
    clicked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_click_events_clicked_at ON click_events (clicked_at);
CREATE INDEX IF NOT EXISTS idx_click_events_code ON click_events (code);
