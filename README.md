# 短链接平台 · 第 4 周：Docker 上线 + 限流

Go 短链接平台：第 1 周跑通了生成短链接、302 跳转、点击计数；
第 2 周换成了 Postgres 存储（GORM），加了自定义短码和迁移 SQL，
重启后数据不再丢失。第 3 周加了点击事件记录、统计接口和一个
管理页：从“只有 API”变成了能演示的产品——创建 → 分享 → 回来看点击。
第 4 周加了 Dockerfile + docker-compose，一条命令就能把服务和数据库
一起跑起来，还给创建短链接加了按 IP 的限流，防刷短码。

## 怎么跑

```bash
cd shortlink
go run ./cmd/server
```

服务跑在 `http://localhost:8080`。不设 `DATABASE_URL` 时用内存存储，
方便本地快速试；设置后用 Postgres 存储。

## 怎么用 Postgres

本机先起一个 Postgres（Docker 一行命令）：

```bash
docker run --name shortlink-pg \
  -e POSTGRES_PASSWORD=dev -e POSTGRES_DB=shortlink \
  -p 5432:5432 -d postgres:16
```

然后设好连接串再启动服务：

```bash
export DATABASE_URL=postgres://postgres:dev@localhost:5432/shortlink?sslmode=disable
go run ./cmd/server
```

服务启动时会执行内嵌的迁移 `internal/shortener/migrations/0001_create_links.sql`
建 `links` 表（code 主键、url、clicks、created_at），以及
`internal/shortener/migrations/0002_create_click_events.sql`
建 `click_events` 表（每次跳转记一条事件，用来做按天统计），
重复启动也不会报错。手动跑迁移也可以：

```bash
psql "$DATABASE_URL" -f internal/shortener/migrations/0001_create_links.sql
```

## Docker 上线

一条命令把服务 + Postgres 一起跑起来（先装好 Docker）：

```bash
docker compose up -d --build
```

- `app`：Go 服务，监听 8080，启动时自动跑迁移，数据存在 Postgres 里
- `db`：Postgres 16，数据存在 `pgdata` 卷里，`docker compose down` 也不会丢
- 改代码后重新构建：`docker compose up -d --build`

看日志、停服务：

```bash
docker compose logs -f app   # 看服务日志
docker compose down          # 停服务（数据保留在 pgdata 卷里）
docker compose down -v        # 停服务并清空数据（想从头测的时候用）
```

只跑服务镜像（已有自己的数据库时）：

```bash
docker build -t shortlink .
docker run -p 8080:8080 \
  -e DATABASE_URL=postgres://postgres:dev@host.docker.internal:5432/shortlink?sslmode=disable \
  shortlink
```

端口可配：服务默认监听 8080，设 `PORT` 环境变量就能改，
云平台（Railway / Render 这类）会自己注入 `PORT`。

## 试一试

```bash
# 健康检查
curl localhost:8080/healthz

# 生成短链接
curl -X POST localhost:8080/api/links \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/some/long/path"}'
# 返回：{"code":"aB3x9Q","short_url":"http://localhost:8080/aB3x9Q",...}

# 自定义短码
curl -X POST localhost:8080/api/links \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/x","code":"my-link"}'
# 返回的 code 就是 my-link；同一个 code 再传一次返回 409

# 浏览器打开 http://localhost:8080/aB3x9Q，会 302 跳到原地址

# 查一条链接的点击数
curl localhost:8080/api/links/aB3x9Q

# 统计：链接总数和总点击数
curl localhost:8080/api/stats
# 返回：{"total_links":1,"total_clicks":2}

# 每日点击：最近 7 天每天的点击数（?days=N 可改天数，默认 7）
curl "localhost:8080/api/stats/daily?days=7"

# 列出所有链接（最新在前，最多 100 条）
curl localhost:8080/api/links
```

## 管理页

浏览器打开 http://localhost:8080/admin 就能看到管理页：

- 顶部两张卡片：短链接总数、总点击数
- 最近 7 天点击柱状图（纯 canvas 画的，不用任何图表库）
- 新建短链接表单：填原地址、可选自定义短码，生成后直接显示短链接
- 全部短链接表格：短码、原地址、点击数、创建日期，每行都有复制按钮

管理页是内嵌在服务里的单文件 HTML（`internal/handler/admin.html`，
`go:embed` 编进去），不引用任何 CDN、字体和外部脚本，断网也能用。

## 跑测试

```bash
go test ./...
```

Postgres 集成测试默认跳过（本机没数据库也能跑全套测试），
想跑的话先设一个测试库连接串：

```bash
TEST_DATABASE_URL=postgres://postgres:dev@localhost:5432/shortlink_test?sslmode=disable go test ./...
```

## 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/healthz` | 健康检查 |
| POST | `/api/links` | `{"url": "..."}` → 201 + 短链接；可传可选的 `code` 自定义短码（字母、数字、`-`、`_`，1-32 位），重复返回 409；同一个 IP 1 分钟内最多新建 10 条，超了返回 429 并带 `Retry-After` |
| GET | `/api/links` | 列出所有链接，最新在前，最多 100 条 |
| GET | `/api/links/:code` | 查一条链接和点击数 |
| GET | `/api/stats` | `{"total_links": N, "total_clicks": M}` |
| GET | `/api/stats/daily?days=7` | 最近 N 天每天的点击数，`{"daily":[{"date":"2026-12-01","clicks":2},...]}`，含 0 的天 |
| GET | `/admin` | 管理页：总数卡片、7 天柱状图、建链接表单、链接表格 |
| GET | `/:code` | 302 跳转到原地址，点击数 +1，并记一条点击事件 |

## 目录

```
cmd/server/main.go                  入口：按 DATABASE_URL 选内存还是 Postgres，接线 store + handler + 路由；端口读 PORT，默认 8080
internal/shortener/                 核心逻辑：6 位 base62 短码、Store 接口、内存实现、Postgres 实现（GORM）
internal/shortener/migrations/      迁移 SQL：0001_create_links.sql、0002_create_click_events.sql，启动时自动执行
internal/handler/                   HTTP 层：解析请求、调 store、写响应；admin.html 是内嵌的管理页；ratelimit.go 是创建限流
Dockerfile                          多阶段构建：编译静态二进制，放进 alpine 运行镜像
docker-compose.yml                  一条命令起服务 + Postgres：docker compose up -d
.env.example                        DATABASE_URL、PORT 示例
```

## 第 1 周验收（都做到了）

- [x] `POST /api/links` 能生成 6 位短码
- [x] `GET /:code` 302 跳转到原地址
- [x] 跳转后点击数 +1，`GET /api/links/:code` 能查到
- [x] 非法 URL 返回 400，不存在的短码返回 404
- [x] `go test ./...` 全过

## 第 2 周验收（都做到了）

- [x] 用 Postgres（GORM）实现 `shortener.Store` 接口，`DATABASE_URL` 一设就切换，handler 不用改
- [x] 自定义短码：`POST /api/links` 支持传 `code` 字段，重复返回 409，非法短码返回 400
- [x] 迁移 SQL：`internal/shortener/migrations/0001_create_links.sql`，服务启动自动跑，重启不丢数据
- [x] 点击数 +1 用一条 `UPDATE ... clicks = clicks + 1` 完成，并发跳转不丢计数
- [x] `go test ./...` 全过（Postgres 集成测试用 `TEST_DATABASE_URL` 跑）

## 第 3 周验收（都做到了）

- [x] 点击事件：迁移 `0002_create_click_events.sql` 建 `click_events` 表；每次跳转（`GET /:code`）记一条事件，内存和 Postgres 两种存储都记；点击总数仍以 `links.clicks` 的原子 +1 为准
- [x] `GET /api/stats` 返回链接总数和总点击数
- [x] `GET /api/stats/daily?days=7` 返回最近 7 天每天的点击数，含 0 的天，今天跳转后当天就是 1
- [x] `GET /api/links` 按创建时间从新到旧列出链接，最多 100 条
- [x] 管理页 `GET /admin`：总数卡片、7 天柱状图（纯 canvas）、建链接表单、链接表格 + 复制按钮；单文件内嵌，无外部资源，离线可用
- [x] `go test ./...` 全过（Postgres 集成测试用 `TEST_DATABASE_URL` 跑）

## 第 3 周演示流程（创建 → 分享 → 看点击）

```bash
go run ./cmd/server
```

1. 创建：浏览器打开 http://localhost:8080/admin，在表单里贴一个长地址点“生成短链接”
2. 分享：点表格里的“复制”拿到短链接，发给别人（或自己在新标签页打开）
3. 看点击：每次有人打开短链接，管理页顶部的总点击数 +1，7 天柱状图今天那根柱子也会长高；刷新页面就能看到

## 第 4 周验收（都做到了）

- [x] Dockerfile：多阶段构建，`golang:1.25-alpine` 编译静态二进制，`alpine:3.21` 运行，镜像里只有二进制 + 证书
- [x] docker-compose：`docker compose up -d` 一条命令起服务 + Postgres 16，`depends_on` 等数据库健康检查通过再起服务，数据存在 `pgdata` 卷里，`down` 不丢
- [x] 端口可配：服务读 `PORT` 环境变量，默认 8080，云平台注入的端口直接能用
- [x] 限流：同一个 IP 1 分钟内最多新建 10 条短链接，超了返回 429 + `Retry-After: 60`；只限创建，跳转和统计不限；限流按 IP 算，互不影响
- [x] `go test ./...` 全过（Postgres 集成测试用 `TEST_DATABASE_URL` 跑）

## 4 周全部完成 🎉

第 1 周跑通核心功能 → 第 2 周 Postgres 落库 → 第 3 周统计看板 → 第 4 周 Docker 上线 + 限流。
现在它是个能部署、能演示、有统计、有防护的完整后端项目，简历上可以直接写：

- Go + Gin + GORM + Postgres，Docker 部署，`docker compose up` 一键启动
- 自定义短码、点击统计（按天趋势）、内嵌管理页、按 IP 限流

## 接下来可以做什么

1. 推到 GitHub：建个仓库，把代码推上去，简历上就有链接了
2. 部署到公网：把镜像推到云服务器或 Railway / Render，短链接能从公网访问
3. 登录鉴权：给管理页加个简单的登录，只有自己能看统计和删链接

## 技术栈

Go 1.25 + Gin + GORM + Postgres，和你的 blog-website 后端同一套路（`cmd/` + `internal/`）。
