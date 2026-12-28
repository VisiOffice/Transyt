package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/VisiOffice/Transyt/internal/alerting"
	"github.com/VisiOffice/Transyt/internal/api"
	"github.com/VisiOffice/Transyt/internal/auth"
	"github.com/VisiOffice/Transyt/internal/config"
	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/db"
	"github.com/VisiOffice/Transyt/internal/delivery"
	"github.com/VisiOffice/Transyt/internal/directory"
	"github.com/VisiOffice/Transyt/internal/ingest"
	"github.com/VisiOffice/Transyt/internal/migrate"
	"github.com/VisiOffice/Transyt/internal/netutil"
	"github.com/VisiOffice/Transyt/internal/provider"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "migrate":
			if err := runMigrateCmd(); err != nil {
				slog.Error("migration failed", "error", err)
				os.Exit(1)
			}
			return
		case "migrate-legacy":
			if err := runMigrateLegacyCmd(os.Args[2:]); err != nil {
				slog.Error("legacy migration failed", "error", err)
				os.Exit(1)
			}
			return
		}
	}

	if err := runServer(); err != nil {
		slog.Error("transyt exited with error", "error", err)
		os.Exit(1)
	}
}

func runMigrateCmd() error {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	return db.Migrate(ctx, pool)
}

func runMigrateLegacyCmd(args []string) error {
	fs := flag.NewFlagSet("migrate-legacy", flag.ExitOnError)
	var opts migrate.LegacyOptions
	fs.StringVar(&opts.RailsDBURL, "rails-db", os.Getenv("LEGACY_RAILS_DATABASE_URL"), "Legacy transyt-rails Postgres URL (read-only)")
	fs.StringVar(&opts.GatewayDBURL, "gateway-db", os.Getenv("LEGACY_GATEWAY_DATABASE_URL"), "Legacy webhook-gateway Postgres URL (read-only)")
	fs.StringVar(&opts.TargetDBURL, "target-db", os.Getenv("DATABASE_URL"), "Target unified Transyt Postgres URL")
	fs.StringVar(&opts.OrgMapPath, "org-map", "", "Path to JSON map of legacy_org_id -> accounts_org_uuid")
	fs.StringVar(&opts.EncryptionKey, "encryption-key", os.Getenv("ENCRYPTION_KEY"), "Target AES-256-GCM encryption key")
	fs.StringVar(&opts.LegacyFernetKey, "legacy-fernet-key", os.Getenv("LEGACY_FERNET_KEY"), "Optional legacy Python Fernet key")
	fs.BoolVar(&opts.IncludeEvents, "include-events", false, "Also copy historical integration_events from gateway DB")
	fs.IntVar(&opts.EventsDays, "events-days", 0, "Only copy events from the last N days (0 = all when --include-events is set)")
	fs.BoolVar(&opts.SkipPendingRedelivery, "skip-pending-redelivery", true, "Mark historical pending events as failed so importing never triggers duplicate deliveries")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if opts.RailsDBURL == "" || opts.TargetDBURL == "" || opts.OrgMapPath == "" || opts.EncryptionKey == "" {
		return errors.New("--rails-db, --target-db, --org-map, and --encryption-key are required")
	}
	return migrate.RunLegacy(context.Background(), opts)
}

func runServer() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	configureLogger(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.AutoMigrate {
		if err := db.Migrate(ctx, pool); err != nil {
			return err
		}
	}

	box, err := crypto.NewBox(cfg.EncryptionKey)
	if err != nil {
		return err
	}

	// SSRF-hardened outbound HTTP client for webhook deliveries, fan-out, and AWS SNS certs.
	safeHTTP := netutil.NewSafeHTTPClient(30*time.Second, cfg.AllowPrivateDeliveryURLs)
	// Standard HTTP client for trusted identity/directory endpoints (OIDC issuer, Visi Accounts).
	idpHTTP := &http.Client{Timeout: 10 * time.Second}

	registry := provider.NewRegistry(safeHTTP)
	for _, cp := range cfg.CustomHMACProviders {
		registry.Register(provider.NewCustomHMACProvider(cp.Name, cp.Header))
		slog.Info("registered custom hmac provider", "provider", cp.Name, "header", cp.Header)
	}
	mailer := &delivery.SMTPMailer{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword,
		From:     cfg.SMTPFrom,
	}

	worker := delivery.NewWorker(
		pool,
		box,
		safeHTTP,
		mailer,
		cfg.AppPublicURL,
		cfg.WorkerConcurrency,
		cfg.WorkerPollInterval,
		cfg.MaxDeliveryAttempts,
		cfg.AllowPrivateDeliveryURLs,
	)

	monitor := alerting.NewMonitor(
		pool,
		worker,
		mailer,
		safeHTTP,
		cfg.AppPublicURL,
		cfg.AllowPrivateDeliveryURLs,
	)

	// Build OrganisationDirectory implementation from config.
	var orgDir directory.OrganisationDirectory
	switch cfg.OrgDirectoryMode {
	case "visi":
		orgDir = directory.NewVisiDirectory(
			cfg.VisiAccountsBaseURL,
			cfg.VisiAccountsClientID,
			cfg.VisiAccountsClientSecret,
			cfg.MembershipWebhookSecret,
			idpHTTP,
		)
	default:
		orgDir = directory.NewDefaultDirectory(cfg.DefaultOrgID, cfg.DefaultOrgName)
	}

	// Build SignIn implementation from config.
	var signIn auth.SignIn
	switch cfg.SignInMode {
	case "oidc":
		signIn = auth.NewOIDCSignIn(cfg, pool, orgDir, idpHTTP)
	case "token":
		signIn = &auth.TokenSignIn{}
	default:
		signIn = &auth.NoneSignIn{}
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 4)

	runWorker := cfg.Role == "all" || cfg.Role == "worker"
	runIngest := cfg.Role == "all" || cfg.Role == "ingest"
	runAPI := cfg.Role == "all" || cfg.Role == "api"

	if runWorker {
		wg.Add(2)
		go func() {
			defer wg.Done()
			worker.Run(ctx)
		}()
		go func() {
			defer wg.Done()
			monitor.Run(ctx)
		}()
	}

	if runIngest {
		var notifier ingest.Notifier
		if runWorker {
			notifier = worker
		}
		ingestSvc := ingest.NewService(pool, box, registry, notifier)
		ingestSrv := &http.Server{
			Addr:              cfg.IngestAddr,
			Handler:           api.NewIngestServer(pool, ingestSvc, cfg.MaxWebhookBodyBytes, cfg.LegacyAdminToken).Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		startHTTPServer(ctx, &wg, errCh, "ingest", ingestSrv)
	}

	if runAPI {
		appSrv := &http.Server{
			Addr:              cfg.AppAddr,
			Handler:           api.NewServer(cfg, pool, box, registry, worker, monitor, orgDir, signIn).Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		startHTTPServer(ctx, &wg, errCh, "app", appSrv)
	}

	slog.Info("transyt running",
		"role", cfg.Role,
		"signin_mode", cfg.SignInMode,
		"org_directory", orgDir.Name(),
		"app_addr", cfg.AppAddr,
		"ingest_addr", cfg.IngestAddr,
	)

	select {
	case <-ctx.Done():
	case err := <-errCh:
		stop()
		wg.Wait()
		return err
	}

	wg.Wait()
	slog.Info("transyt shutdown complete")
	return nil
}

func startHTTPServer(ctx context.Context, wg *sync.WaitGroup, errCh chan<- error, name string, srv *http.Server) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		slog.Info("http listener started", "server", name, "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("%s server: %w", name, err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
}

func configureLogger(level string) {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})))
}
