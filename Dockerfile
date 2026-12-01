# 短链接平台 · 第 4 周：Docker 上线
# 多阶段构建：先编译出静态二进制，再放进一个很小的运行镜像。

# ---- 构建阶段 ----
FROM golang:1.25-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# CGO_ENABLED=0：纯 Go 静态编译，运行镜像里不用装任何库
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /shortlink ./cmd/server

# ---- 运行阶段 ----
FROM alpine:3.21
RUN apk --no-cache add ca-certificates
WORKDIR /app
COPY --from=build /shortlink /shortlink
EXPOSE 8080
ENV PORT=8080
CMD ["/shortlink"]
