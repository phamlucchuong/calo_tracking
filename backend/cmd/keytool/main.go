package main

// keytool nạp activation key cho admin: tạo N key mới và in ra stdout để
// cấp tay cho user. Key dùng một lần, 1 key map 1 user.
//
//	Usage:
//	  go run ./cmd/keytool -count 10 -admin lucchuongg@gmail.com
//
// Flags:
//   -count số key cần tạo (1-500, mặc định 10)
//   -admin email admin tạo key (phải có role=admin và đã active)

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/feature/activation"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/logger"
	"chuongpl/calo-tracking/internal/platform/db"
)

func main() {
	count := flag.Int("count", 10, "số key cần tạo (1-500)")
	adminEmail := flag.String("admin", "", "email admin tạo key")
	flag.Parse()

	cfg, err := config.LoadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fail to load config:", err)
		os.Exit(1)
	}
	log := logger.NewLogger(cfg.Environment)
	slog.SetDefault(log)

	if *adminEmail == "" {
		fmt.Fprintln(os.Stderr, "missing -admin <email>: chỉ user role=admin được nạp key")
		os.Exit(1)
	}
	if *count < 1 || *count > 500 {
		fmt.Fprintln(os.Stderr, "count must be between 1 and 500")
		os.Exit(1)
	}

	gormDB, err := db.NewGormConfig(cfg.PostgresHost, cfg.PostgresUser, cfg.PostgresPassword, cfg.PostgresName, cfg.PostgresPort)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fail to connect db:", err)
		os.Exit(1)
	}

	ctx := context.Background()
	userRepo := user.NewRepository(gormDB)
	userSvc := user.NewService(userRepo, cfg, log)
	admin, err := userSvc.GetByEmailAndDeletedAtIsNull(ctx, *adminEmail)
	if err != nil {
		fmt.Fprintln(os.Stderr, "admin not found:", *adminEmail)
		os.Exit(1)
	}
	adminResp, err := userSvc.GetByID(ctx, admin.ID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "admin lookup failed:", err)
		os.Exit(1)
	}
	if !adminResp.IsActive || adminResp.Role != activation.RoleAdmin {
		fmt.Fprintln(os.Stderr, "permission denied:", *adminEmail, "is not an active admin")
		os.Exit(1)
	}

	activationSvc := activation.NewService(gormDB, activation.NewRepository(gormDB), userRepo)
	keys, err := activationSvc.GenerateKeys(ctx, admin.ID, *count)
	if err != nil {
		fmt.Fprintln(os.Stderr, "generate keys failed:", err)
		os.Exit(1)
	}
	for _, k := range keys {
		fmt.Println(k.Code)
	}
	fmt.Fprintf(os.Stderr, "OK: created %d keys by %s\n", len(keys), *adminEmail)
}
