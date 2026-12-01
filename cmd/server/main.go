package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"shortlink/internal/handler"
	"shortlink/internal/shortener"
)

func main() {
	// 第 2 周：存储可切换。设置了 DATABASE_URL 就用 Postgres
	//（启动时自动跑 migrations/0001_create_links.sql），
	// 没设置就继续用内存存储，方便本地快速试。
	var store shortener.Store
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ps, err := shortener.NewPostgresStore(ctx, dsn)
		if err != nil {
			log.Fatalf("Postgres 存储初始化失败: %v", err)
		}
		defer ps.Close()
		store = ps
		log.Println("shortlink: 使用 Postgres 存储")
	} else {
		store = shortener.NewMemoryStore()
		log.Println("shortlink: 未设置 DATABASE_URL，使用内存存储（重启后数据丢失）")
	}

	h := handler.New(store)

	r := gin.Default()
	h.RegisterRoutes(r)

	// 第 4 周：端口可配。PORT 不设就默认 8080，
	// 云平台（Railway / Render 这类）会自己注入 PORT。
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("shortlink listening on :%s", port)
	if err := r.Run(":"+port); err != nil {
		log.Fatal(err)
	}
}
