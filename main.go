package main

import (
	"context"
	"os"

	_ "wallet_service/models" // registers the ORM models
	_ "wallet_service/routers"

	"wallet_service/controllers"
	"wallet_service/middleware"
	"wallet_service/observability"
	"wallet_service/services"

	"github.com/beego/beego/v2/client/orm"
	beego "github.com/beego/beego/v2/server/web"
	_ "github.com/lib/pq" // PostgreSQL driver
)

func main() {
	// Logging first, so everything after this is structured JSON.
	level := os.Getenv("LOG_LEVEL")
	if level == "" {
		level = beego.AppConfig.DefaultString("loglevel", "info")
	}
	service := beego.AppConfig.DefaultString("servicename", "wallet-service")
	observability.Setup(service, level, os.Stdout)
	middleware.Register()

	ctx := context.Background()

	// DATABASE_URL (environment) wins over app.conf so credentials need not be
	// committed. The connection string contains the password and is never logged.
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		var err error
		dsn, err = beego.AppConfig.String("sqlconn")
		if err != nil || dsn == "" {
			observability.Error(ctx, "config_error", "key", "sqlconn/DATABASE_URL", "hint", "set DATABASE_URL or sqlconn in conf/app.conf")
			os.Exit(1)
		}
	}
	if err := orm.RegisterDataBase("default", "postgres", dsn); err != nil {
		observability.Error(ctx, "database_register_failed", "error", err.Error())
		os.Exit(1)
	}
	orm.SetMaxOpenConns("default", beego.AppConfig.DefaultInt("db_max_open", 25))
	orm.SetMaxIdleConns("default", beego.AppConfig.DefaultInt("db_max_idle", 10))
	observability.Info(ctx, "database_registered", "alias", "default", "driver", "postgres")

	svc := services.New(services.Config{}, nil) // nil publisher: events are logged until a broker is plugged in
	controllers.SetService(svc)

	if beego.AppConfig.DefaultBool("background_jobs", true) {
		bg, cancel := context.WithCancel(ctx)
		defer cancel()
		svc.StartBackground(bg) // outbox relay, ledger reconciliation, idempotency purge
		observability.Info(ctx, "background_jobs_started")
	}

	if beego.BConfig.RunMode == "dev" {
		beego.BConfig.WebConfig.DirectoryIndex = true
		beego.BConfig.WebConfig.StaticDir["/swagger"] = "swagger"
	}

	observability.Info(ctx, "service_starting",
		"run_mode", beego.BConfig.RunMode,
		"http_port", beego.BConfig.Listen.HTTPPort,
		"log_level", level)

	beego.RunWithMiddleWares("", middleware.AccessLog)
}
