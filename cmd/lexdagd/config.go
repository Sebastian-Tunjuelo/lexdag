package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/observability"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultListenAddr           = ":8080"
	defaultSessionTTL           = 168 * time.Hour
	minSessionTTL               = 1 * time.Hour
	maxSessionTTL               = 720 * time.Hour
	defaultArgon2MaxConcurrent  = 2
	maxAllowedArgon2Concurrency = 8
	defaultS3Region             = "us-east-1"
	maxAllowedOutboxConcurrency = 8
	minOutboxLeaseTTL           = 15 * time.Second
	maxOutboxLeaseTTL           = 15 * time.Minute
	minAITimeout                = 2 * time.Second
	maxAITimeout                = 120 * time.Second
	defaultTrustedProxyHops     = 1
	maxTrustedProxyHops         = 5
	defaultDBMaxConns           = 10
	maxAllowedDBMaxConns        = 25
	defaultWorkerDBMaxConns     = 4
	maxAllowedWorkerDBMaxConns  = 10
	defaultDBMaxConnIdleTime    = 4 * time.Minute
	maxAllowedDBMaxConnIdleTime = 5 * time.Minute
)

// Config contiene la configuración validada al arranque de lexdagd.
type Config struct {
	ListenAddr          string
	AppDSN              string
	WorkerDSN           string
	DBSimpleProtocol    bool
	DBMaxConns          int32
	WorkerDBMaxConns    int32
	DBMaxConnIdleTime   time.Duration
	SigningKey          ed25519.PrivateKey
	AllowedOrigins      []string
	CookieSecure        bool
	SessionTTL          time.Duration
	ProxySharedSecret   string
	TrustProxyHeaders   bool
	TrustedProxyHops    int
	Argon2MaxConcurrent int
	EnableDocs          bool
	MCPEnabled          bool
	LogLevel            slog.Level
	Observability       observability.Config
	S3                  blobs.S3Config
	MaxEvidenceBytes    int64
	OutboxConcurrency   int
	OutboxLeaseTTL      time.Duration
	AIProvider          string
	GeminiAPIKey        string
	GeminiEmbedModel    string
	GeminiGenModel      string
	AITimeout           time.Duration
}

// LoadConfig lee y valida de forma fail-fast las variables de entorno de SPEC-07, SPEC-09 §5.4 y SPEC-13 §5.3.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		return Config{}, errors.New("lexdagd: función getenv nula")
	}

	appDSN := strings.TrimSpace(getenv("LEXDAG_APP_DSN"))
	if appDSN == "" {
		return Config{}, errors.New("lexdagd: LEXDAG_APP_DSN es obligatoria")
	}

	workerDSN := strings.TrimSpace(getenv("LEXDAG_WORKER_DSN"))
	if workerDSN == "" {
		return Config{}, errors.New("lexdagd: LEXDAG_WORKER_DSN es obligatoria")
	}

	rawSigningKey := strings.TrimSpace(getenv("LEXDAG_SIGNING_KEY"))
	if rawSigningKey == "" {
		return Config{}, errors.New("lexdagd: LEXDAG_SIGNING_KEY es obligatoria")
	}
	signingKey, err := ParseSigningKey(rawSigningKey)
	if err != nil {
		return Config{}, err
	}

	rawOrigins := strings.TrimSpace(getenv("LEXDAG_ALLOWED_ORIGINS"))
	if rawOrigins == "" {
		return Config{}, errors.New("lexdagd: LEXDAG_ALLOWED_ORIGINS es obligatoria")
	}
	var allowedOrigins []string
	for _, part := range strings.Split(rawOrigins, ",") {
		norm := httpapi.NormalizeOrigin(part)
		if norm == "" {
			return Config{}, fmt.Errorf("lexdagd: origen inválido en LEXDAG_ALLOWED_ORIGINS: %q", strings.TrimSpace(part))
		}
		allowedOrigins = append(allowedOrigins, norm)
	}
	if len(allowedOrigins) == 0 {
		return Config{}, errors.New("lexdagd: LEXDAG_ALLOWED_ORIGINS debe contener al menos un origen válido")
	}

	listenAddr, err := resolveListenAddr(getenv)
	if err != nil {
		return Config{}, err
	}

	simpleProtocol, err := parseBoolDefault(getenv("LEXDAG_DB_SIMPLE_PROTOCOL"), false, "LEXDAG_DB_SIMPLE_PROTOCOL")
	if err != nil {
		return Config{}, err
	}
	if !simpleProtocol {
		if err := validateNoPoolerWithoutSimpleProtocol("LEXDAG_APP_DSN", appDSN); err != nil {
			return Config{}, err
		}
		if err := validateNoPoolerWithoutSimpleProtocol("LEXDAG_WORKER_DSN", workerDSN); err != nil {
			return Config{}, err
		}
	}

	dbMaxConns := defaultDBMaxConns
	if raw := strings.TrimSpace(getenv("LEXDAG_DB_MAX_CONNS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxAllowedDBMaxConns {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_DB_MAX_CONNS (%q) debe ser un entero entre 1 y %d", raw, maxAllowedDBMaxConns)
		}
		dbMaxConns = n
	}

	workerDBMaxConns := defaultWorkerDBMaxConns
	if raw := strings.TrimSpace(getenv("LEXDAG_WORKER_DB_MAX_CONNS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxAllowedWorkerDBMaxConns {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_WORKER_DB_MAX_CONNS (%q) debe ser un entero entre 1 y %d", raw, maxAllowedWorkerDBMaxConns)
		}
		workerDBMaxConns = n
	}

	dbMaxConnIdleTime := defaultDBMaxConnIdleTime
	if raw := strings.TrimSpace(getenv("LEXDAG_DB_MAX_CONN_IDLE_TIME")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 || d >= maxAllowedDBMaxConnIdleTime {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_DB_MAX_CONN_IDLE_TIME (%q) debe ser > 0 y < 5m para Neon Free", raw)
		}
		dbMaxConnIdleTime = d
	}

	cookieSecure, err := parseBoolDefault(getenv("LEXDAG_COOKIE_SECURE"), true, "LEXDAG_COOKIE_SECURE")
	if err != nil {
		return Config{}, err
	}
	trustProxy, err := parseBoolDefault(getenv("LEXDAG_TRUST_PROXY_HEADERS"), false, "LEXDAG_TRUST_PROXY_HEADERS")
	if err != nil {
		return Config{}, err
	}
	trustedProxyHops := defaultTrustedProxyHops
	if raw := strings.TrimSpace(getenv("LEXDAG_TRUSTED_PROXY_HOPS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxTrustedProxyHops {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_TRUSTED_PROXY_HOPS (%q) debe ser un entero entre 1 y %d", raw, maxTrustedProxyHops)
		}
		trustedProxyHops = n
	}
	enableDocs, err := parseBoolDefault(getenv("LEXDAG_ENABLE_DOCS"), false, "LEXDAG_ENABLE_DOCS")
	if err != nil {
		return Config{}, err
	}
	mcpEnabled, err := parseBoolDefault(getenv("LEXDAG_MCP_ENABLED"), true, "LEXDAG_MCP_ENABLED")
	if err != nil {
		return Config{}, err
	}
	obsCfg, err := observability.LoadConfigFromEnv(getenv, version)
	if err != nil {
		return Config{}, err
	}

	sessionTTL := defaultSessionTTL
	if rawTTL := strings.TrimSpace(getenv("LEXDAG_SESSION_TTL")); rawTTL != "" {
		d, err := time.ParseDuration(rawTTL)
		if err != nil || d < minSessionTTL || d > maxSessionTTL {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_SESSION_TTL (%q) debe ser una duración entre 1h y 720h", rawTTL)
		}
		sessionTTL = d
	}

	argon2Conc := defaultArgon2MaxConcurrent
	if rawConc := strings.TrimSpace(getenv("LEXDAG_ARGON2_MAX_CONCURRENT")); rawConc != "" {
		n, err := strconv.Atoi(rawConc)
		if err != nil || n < 1 || n > maxAllowedArgon2Concurrency {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_ARGON2_MAX_CONCURRENT (%q) debe ser un entero entre 1 y %d", rawConc, maxAllowedArgon2Concurrency)
		}
		argon2Conc = n
	}

	s3Cfg, err := loadS3Config(getenv)
	if err != nil {
		return Config{}, err
	}

	maxEvidenceBytes := evidence.DefaultMaxEvidenceBytes
	if rawMax := strings.TrimSpace(getenv("LEXDAG_MAX_EVIDENCE_BYTES")); rawMax != "" {
		n, err := strconv.ParseInt(rawMax, 10, 64)
		if err != nil || n < evidence.MinAllowedEvidenceBytes || n > evidence.MaxAllowedEvidenceBytes {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_MAX_EVIDENCE_BYTES (%q) debe ser un entero entre %d y %d",
				rawMax, evidence.MinAllowedEvidenceBytes, evidence.MaxAllowedEvidenceBytes)
		}
		maxEvidenceBytes = n
	}

	outboxConcurrency := outbox.DefaultConcurrency
	if rawOutboxConc := strings.TrimSpace(getenv("LEXDAG_OUTBOX_CONCURRENCY")); rawOutboxConc != "" {
		n, err := strconv.Atoi(rawOutboxConc)
		if err != nil || n < 1 || n > maxAllowedOutboxConcurrency {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_OUTBOX_CONCURRENCY (%q) debe ser un entero entre 1 y %d", rawOutboxConc, maxAllowedOutboxConcurrency)
		}
		outboxConcurrency = n
	}

	outboxLeaseTTL := outbox.DefaultLeaseTTL
	if rawLease := strings.TrimSpace(getenv("LEXDAG_OUTBOX_LEASE_TTL")); rawLease != "" {
		d, err := time.ParseDuration(rawLease)
		if err != nil || d < minOutboxLeaseTTL || d > maxOutboxLeaseTTL {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_OUTBOX_LEASE_TTL (%q) debe ser una duración entre %s y %s", rawLease, minOutboxLeaseTTL, maxOutboxLeaseTTL)
		}
		outboxLeaseTTL = d
	}

	aiProvider := strings.ToLower(strings.TrimSpace(getenv("LEXDAG_AI_PROVIDER")))
	if aiProvider == "" {
		return Config{}, fmt.Errorf("lexdagd: LEXDAG_AI_PROVIDER es obligatoria (use %q o %q)", ai.ProviderFake, ai.ProviderGemini)
	}
	if aiProvider != ai.ProviderFake && aiProvider != ai.ProviderGemini {
		return Config{}, fmt.Errorf("lexdagd: LEXDAG_AI_PROVIDER (%q) debe ser %q o %q", aiProvider, ai.ProviderFake, ai.ProviderGemini)
	}

	geminiAPIKey := strings.TrimSpace(getenv("LEXDAG_GEMINI_API_KEY"))
	if aiProvider == ai.ProviderGemini && geminiAPIKey == "" {
		return Config{}, errors.New("lexdagd: LEXDAG_GEMINI_API_KEY es obligatoria cuando LEXDAG_AI_PROVIDER=gemini")
	}

	geminiEmbedModel := strings.TrimSpace(getenv("LEXDAG_GEMINI_EMBED_MODEL"))
	if geminiEmbedModel == "" {
		geminiEmbedModel = ai.DefaultGeminiEmbedMod
	}
	geminiGenModel := strings.TrimSpace(getenv("LEXDAG_GEMINI_GEN_MODEL"))
	if geminiGenModel == "" {
		geminiGenModel = ai.DefaultGeminiGenMod
	}

	aiTimeout := ai.DefaultRequestTimeout
	if rawAITimeout := strings.TrimSpace(getenv("LEXDAG_AI_TIMEOUT")); rawAITimeout != "" {
		d, err := time.ParseDuration(rawAITimeout)
		if err != nil || d < minAITimeout || d > maxAITimeout {
			return Config{}, fmt.Errorf("lexdagd: LEXDAG_AI_TIMEOUT (%q) debe ser una duración entre %s y %s", rawAITimeout, minAITimeout, maxAITimeout)
		}
		aiTimeout = d
	}

	return Config{
		ListenAddr:          listenAddr,
		AppDSN:              appDSN,
		WorkerDSN:           workerDSN,
		DBSimpleProtocol:    simpleProtocol,
		DBMaxConns:          int32(dbMaxConns),       // #nosec G115 -- validado entre 1 y 25
		WorkerDBMaxConns:    int32(workerDBMaxConns), // #nosec G115 -- validado entre 1 y 10
		DBMaxConnIdleTime:   dbMaxConnIdleTime,
		SigningKey:          signingKey,
		AllowedOrigins:      allowedOrigins,
		CookieSecure:        cookieSecure,
		SessionTTL:          sessionTTL,
		ProxySharedSecret:   strings.TrimSpace(getenv("LEXDAG_PROXY_SHARED_SECRET")),
		TrustProxyHeaders:   trustProxy,
		TrustedProxyHops:    trustedProxyHops,
		Argon2MaxConcurrent: argon2Conc,
		EnableDocs:          enableDocs,
		MCPEnabled:          mcpEnabled,
		LogLevel:            obsCfg.LogLevel,
		Observability:       obsCfg,
		S3:                  s3Cfg,
		MaxEvidenceBytes:    maxEvidenceBytes,
		OutboxConcurrency:   outboxConcurrency,
		OutboxLeaseTTL:      outboxLeaseTTL,
		AIProvider:          aiProvider,
		GeminiAPIKey:        geminiAPIKey,
		GeminiEmbedModel:    geminiEmbedModel,
		GeminiGenModel:      geminiGenModel,
		AITimeout:           aiTimeout,
	}, nil
}

func resolveListenAddr(getenv func(string) string) (string, error) {
	if addr := strings.TrimSpace(getenv("LEXDAG_LISTEN_ADDR")); addr != "" {
		return addr, nil
	}
	if rawPort := strings.TrimSpace(getenv("PORT")); rawPort != "" {
		port, err := strconv.Atoi(rawPort)
		if err != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("lexdagd: PORT (%q) debe ser un entero entre 1 y 65535", rawPort)
		}
		return ":" + strconv.Itoa(port), nil
	}
	return defaultListenAddr, nil
}

func validateNoPoolerWithoutSimpleProtocol(envName, dsn string) error {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		// El error de parseo de DSN se reportará con el validador del pool; aquí solo detectamos -pooler.
		if strings.Contains(strings.ToLower(dsn), "-pooler.") {
			return fmt.Errorf("lexdagd: %s apunta a un endpoint pooled (-pooler.); debe activar LEXDAG_DB_SIMPLE_PROTOCOL=true", envName)
		}
		return nil
	}
	if strings.Contains(strings.ToLower(cfg.ConnConfig.Host), "-pooler.") {
		return fmt.Errorf("lexdagd: %s apunta a un endpoint pooled (-pooler.); debe activar LEXDAG_DB_SIMPLE_PROTOCOL=true", envName)
	}
	return nil
}

func loadS3Config(getenv func(string) string) (blobs.S3Config, error) {
	endpoint := strings.TrimSpace(getenv("LEXDAG_S3_ENDPOINT"))
	if endpoint == "" {
		return blobs.S3Config{}, errors.New("lexdagd: LEXDAG_S3_ENDPOINT es obligatoria")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return blobs.S3Config{}, errors.New("lexdagd: LEXDAG_S3_ENDPOINT debe ser una URL http(s) válida con host")
	}

	bucket := strings.TrimSpace(getenv("LEXDAG_S3_BUCKET"))
	if bucket == "" {
		return blobs.S3Config{}, errors.New("lexdagd: LEXDAG_S3_BUCKET es obligatoria")
	}
	accessKey := strings.TrimSpace(getenv("LEXDAG_S3_ACCESS_KEY_ID"))
	if accessKey == "" {
		return blobs.S3Config{}, errors.New("lexdagd: LEXDAG_S3_ACCESS_KEY_ID es obligatoria")
	}
	secretKey := strings.TrimSpace(getenv("LEXDAG_S3_SECRET_ACCESS_KEY"))
	if secretKey == "" {
		return blobs.S3Config{}, errors.New("lexdagd: LEXDAG_S3_SECRET_ACCESS_KEY es obligatoria")
	}

	region := strings.TrimSpace(getenv("LEXDAG_S3_REGION"))
	if region == "" {
		region = defaultS3Region
	}
	usePathStyle, err := parseBoolDefault(getenv("LEXDAG_S3_USE_PATH_STYLE"), true, "LEXDAG_S3_USE_PATH_STYLE")
	if err != nil {
		return blobs.S3Config{}, err
	}
	autoCreateBucket, err := parseBoolDefault(getenv("LEXDAG_S3_AUTO_CREATE_BUCKET"), false, "LEXDAG_S3_AUTO_CREATE_BUCKET")
	if err != nil {
		return blobs.S3Config{}, err
	}

	return blobs.S3Config{
		Endpoint:         endpoint,
		Region:           region,
		Bucket:           bucket,
		AccessKeyID:      accessKey,
		SecretAccessKey:  secretKey,
		UsePathStyle:     usePathStyle,
		AutoCreateBucket: autoCreateBucket,
	}, nil
}

// ParseSigningKey parsea una semilla Ed25519 de 64 hex (32 bytes) o una clave privada PEM PKCS#8.
// Nunca incluye el valor de la clave en mensajes de error.
func ParseSigningKey(raw string) (ed25519.PrivateKey, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		block, _ := pem.Decode([]byte(trimmed))
		if block == nil {
			return nil, errors.New("lexdagd: LEXDAG_SIGNING_KEY PEM inválido")
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("lexdagd: LEXDAG_SIGNING_KEY no es una clave privada PKCS#8 válida")
		}
		edKey, ok := parsed.(ed25519.PrivateKey)
		if !ok || len(edKey) != ed25519.PrivateKeySize {
			return nil, errors.New("lexdagd: LEXDAG_SIGNING_KEY PKCS#8 debe ser una clave Ed25519")
		}
		return edKey, nil
	}

	if len(trimmed) != ed25519.SeedSize*2 {
		return nil, errors.New("lexdagd: LEXDAG_SIGNING_KEY debe ser semilla Ed25519 de 64 caracteres hex o PEM PKCS#8")
	}
	seed, err := hex.DecodeString(trimmed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("lexdagd: LEXDAG_SIGNING_KEY hexadecimal inválida")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func parseBoolDefault(raw string, def bool, name string) (bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(trimmed)
	if err != nil {
		return false, fmt.Errorf("lexdagd: %s (%q) debe ser booleano", name, trimmed)
	}
	return b, nil
}
