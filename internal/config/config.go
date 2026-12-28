package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// CustomHMACProviderConfig registers a config-driven timestamped HMAC-SHA256 provider.
type CustomHMACProviderConfig struct {
	Name   string
	Header string
}

// Config holds all runtime configuration for Transyt.
type Config struct {
	DatabaseURL string
	// EncryptionKey is a 32-byte key (base64 or 64-char hex) for AES-256-GCM secret encryption.
	EncryptionKey string

	AppAddr         string
	IngestAddr      string
	AppPublicURL    string
	IngestPublicURL string
	StaticUIDir     string

	// Role selects which subsystems run in this process: all, api, ingest, worker.
	Role        string
	AutoMigrate bool
	LogLevel    string

	// Sign-In configuration: oidc | token | none
	SignInMode           string
	AdminToken           string
	OIDCIssuerURL        string
	OIDCClientID         string
	OIDCClientSecret     string
	OIDCRedirectURL      string
	OIDCSignoutURL       string
	OIDCRequiredAppClaim string
	OIDCRequiredApp      string
	OIDCAppsAdminURL     string

	SessionCookieName   string
	SessionCookieSecure bool
	SessionTTL          time.Duration

	// Organisation Directory configuration: default | visi
	OrgDirectoryMode         string
	DefaultOrgID             uuid.UUID
	DefaultOrgName           string
	VisiAccountsBaseURL      string
	VisiAccountsClientID     string
	VisiAccountsClientSecret string
	MembershipWebhookSecret  string

	// Delivery worker & security
	WorkerConcurrency        int
	WorkerPollInterval       time.Duration
	MaxDeliveryAttempts      int
	MaxWebhookBodyBytes      int64
	AllowPrivateDeliveryURLs bool

	// SMTP configuration for email destinations & failure alerts
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string

	// Optional config-driven HMAC-SHA256 providers: CUSTOM_HMAC_PROVIDERS=name:X-Custom-Signature
	CustomHMACProviders []CustomHMACProviderConfig

	// Optional legacy consumer callback token (enables /admin/events/{id}[/ack|/fail] on ingest when set)
	LegacyAdminToken string
}

// Load reads configuration from environment variables with safe defaults.
func Load() (*Config, error) {
	defaultOrgIDStr := getEnv("DEFAULT_ORG_ID", "00000000-0000-0000-0000-000000000001")
	defaultOrgID, err := uuid.Parse(defaultOrgIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid DEFAULT_ORG_ID: %w", err)
	}

	appPublicURL := strings.TrimRight(getEnv("APP_PUBLIC_URL", "http://localhost:8080"), "/")
	ingestPublicURL := strings.TrimRight(getEnv("INGEST_PUBLIC_URL", "http://localhost:8081"), "/")

	cfg := &Config{
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		EncryptionKey: os.Getenv("ENCRYPTION_KEY"),

		AppAddr:         getEnv("APP_ADDR", ":8080"),
		IngestAddr:      getEnv("INGEST_ADDR", ":8081"),
		AppPublicURL:    appPublicURL,
		IngestPublicURL: ingestPublicURL,
		StaticUIDir:     os.Getenv("STATIC_UI_DIR"),

		Role:        strings.ToLower(getEnv("ROLE", "all")),
		AutoMigrate: getEnvBool("AUTO_MIGRATE", true),
		LogLevel:    strings.ToLower(getEnv("LOG_LEVEL", "info")),

		SignInMode:           strings.ToLower(getEnv("SIGNIN_MODE", "token")),
		AdminToken:           os.Getenv("ADMIN_TOKEN"),
		OIDCIssuerURL:        strings.TrimRight(os.Getenv("OIDC_ISSUER_URL"), "/"),
		OIDCClientID:         os.Getenv("OIDC_CLIENT_ID"),
		OIDCClientSecret:     os.Getenv("OIDC_CLIENT_SECRET"),
		OIDCRedirectURL:      getEnv("OIDC_REDIRECT_URL", appPublicURL+"/auth/suite/callback"),
		OIDCSignoutURL:       os.Getenv("OIDC_SIGNOUT_URL"),
		OIDCRequiredAppClaim: os.Getenv("OIDC_REQUIRED_APP_CLAIM"),
		OIDCRequiredApp:      os.Getenv("OIDC_REQUIRED_APP"),
		OIDCAppsAdminURL:     getEnv("OIDC_APPS_ADMIN_URL", "https://accounts.visioffice.app/admin/apps"),

		SessionCookieName:   getEnv("SESSION_COOKIE_NAME", "transyt_session"),
		SessionCookieSecure: getEnvBool("SESSION_COOKIE_SECURE", strings.HasPrefix(appPublicURL, "https://")),
		SessionTTL:          time.Duration(getEnvInt("SESSION_TTL_HOURS", 168)) * time.Hour,

		OrgDirectoryMode:         strings.ToLower(getEnv("ORG_DIRECTORY_MODE", "default")),
		DefaultOrgID:             defaultOrgID,
		DefaultOrgName:           getEnv("DEFAULT_ORG_NAME", "Default Organisation"),
		VisiAccountsBaseURL:      strings.TrimRight(os.Getenv("VISI_ACCOUNTS_BASE_URL"), "/"),
		VisiAccountsClientID:     os.Getenv("VISI_ACCOUNTS_CLIENT_ID"),
		VisiAccountsClientSecret: os.Getenv("VISI_ACCOUNTS_CLIENT_SECRET"),
		MembershipWebhookSecret:  os.Getenv("TRANSYT_MEMBERSHIP_WEBHOOK_SECRET"),

		WorkerConcurrency:        getEnvInt("WORKER_CONCURRENCY", 16),
		WorkerPollInterval:       time.Duration(getEnvInt("WORKER_POLL_INTERVAL_SECONDS", 2)) * time.Second,
		MaxDeliveryAttempts:      getEnvInt("MAX_DELIVERY_ATTEMPTS", 10),
		MaxWebhookBodyBytes:      int64(getEnvInt("MAX_WEBHOOK_BODY_BYTES", 10*1024*1024)),
		AllowPrivateDeliveryURLs: getEnvBool("ALLOW_PRIVATE_DELIVERY_URLS", false),

		SMTPHost:     os.Getenv("SMTP_HOST"),
		SMTPPort:     getEnvInt("SMTP_PORT", 587),
		SMTPUsername: os.Getenv("SMTP_USERNAME"),
		SMTPPassword: os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:     getEnv("SMTP_FROM", "notifications@transyt.com"),

		CustomHMACProviders: parseCustomHMACProviders(os.Getenv("CUSTOM_HMAC_PROVIDERS")),
		LegacyAdminToken:    strings.TrimSpace(os.Getenv("LEGACY_ADMIN_TOKEN")),
	}

	if cfg.VisiAccountsClientID == "" {
		cfg.VisiAccountsClientID = cfg.OIDCClientID
	}
	if cfg.VisiAccountsClientSecret == "" {
		cfg.VisiAccountsClientSecret = cfg.OIDCClientSecret
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks required settings for the chosen role and modes.
func (c *Config) Validate() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.EncryptionKey == "" {
		return fmt.Errorf("ENCRYPTION_KEY is required (generate with: openssl rand -base64 32)")
	}
	switch c.Role {
	case "all", "api", "ingest", "worker":
	default:
		return fmt.Errorf("invalid ROLE %q (must be all, api, ingest, or worker)", c.Role)
	}
	if c.Role == "all" || c.Role == "api" {
		switch c.SignInMode {
		case "oidc":
			if c.OIDCIssuerURL == "" || c.OIDCClientID == "" || c.OIDCClientSecret == "" {
				return fmt.Errorf("OIDC_ISSUER_URL, OIDC_CLIENT_ID, and OIDC_CLIENT_SECRET are required when SIGNIN_MODE=oidc")
			}
		case "token":
			if c.AdminToken == "" {
				return fmt.Errorf("ADMIN_TOKEN is required when SIGNIN_MODE=token")
			}
		case "none":
		default:
			return fmt.Errorf("invalid SIGNIN_MODE %q (must be oidc, token, or none)", c.SignInMode)
		}

		switch c.OrgDirectoryMode {
		case "default":
		case "visi":
			if c.VisiAccountsBaseURL == "" || c.VisiAccountsClientID == "" || c.VisiAccountsClientSecret == "" {
				return fmt.Errorf("VISI_ACCOUNTS_BASE_URL, VISI_ACCOUNTS_CLIENT_ID, and VISI_ACCOUNTS_CLIENT_SECRET are required when ORG_DIRECTORY_MODE=visi")
			}
		default:
			return fmt.Errorf("invalid ORG_DIRECTORY_MODE %q (must be default or visi)", c.OrgDirectoryMode)
		}
	}
	return nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func parseCustomHMACProviders(raw string) []CustomHMACProviderConfig {
	var out []CustomHMACProviderConfig
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		name, header, ok := strings.Cut(entry, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		header = strings.TrimSpace(header)
		if name == "" || header == "" {
			continue
		}
		out = append(out, CustomHMACProviderConfig{
			Name:   name,
			Header: header,
		})
	}
	return out
}
