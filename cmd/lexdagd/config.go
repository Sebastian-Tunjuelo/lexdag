package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
)

const (
	defaultListenAddr           = ":8080"
	defaultSessionTTL           = 168 * time.Hour
	minSessionTTL               = 1 * time.Hour
	maxSessionTTL               = 720 * time.Hour
	defaultArgon2MaxConcurrent  = 2
	maxAllowedArgon2Concurrency = 8
)

// Config contiene la configuración validada al arranque de lexdagd.
type Config struct {
	ListenAddr          string
	AppDSN              string
	DBSimpleProtocol    bool
	SigningKey          ed25519.PrivateKey
	AllowedOrigins      []string
	CookieSecure        bool
	SessionTTL          time.Duration
	ProxySharedSecret   string
	TrustProxyHeaders   bool
	Argon2MaxConcurrent int
	EnableDocs          bool
}

// LoadConfig lee y valida de forma fail-fast las 11 variables de entorno de SPEC-07 §5.4.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		return Config{}, errors.New("lexdagd: función getenv nula")
	}

	appDSN := strings.TrimSpace(getenv("LEXDAG_APP_DSN"))
	if appDSN == "" {
		return Config{}, errors.New("lexdagd: LEXDAG_APP_DSN es obligatoria")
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

	listenAddr := strings.TrimSpace(getenv("LEXDAG_LISTEN_ADDR"))
	if listenAddr == "" {
		listenAddr = defaultListenAddr
	}

	simpleProtocol, err := parseBoolDefault(getenv("LEXDAG_DB_SIMPLE_PROTOCOL"), false, "LEXDAG_DB_SIMPLE_PROTOCOL")
	if err != nil {
		return Config{}, err
	}
	cookieSecure, err := parseBoolDefault(getenv("LEXDAG_COOKIE_SECURE"), true, "LEXDAG_COOKIE_SECURE")
	if err != nil {
		return Config{}, err
	}
	trustProxy, err := parseBoolDefault(getenv("LEXDAG_TRUST_PROXY_HEADERS"), false, "LEXDAG_TRUST_PROXY_HEADERS")
	if err != nil {
		return Config{}, err
	}
	enableDocs, err := parseBoolDefault(getenv("LEXDAG_ENABLE_DOCS"), true, "LEXDAG_ENABLE_DOCS")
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

	return Config{
		ListenAddr:          listenAddr,
		AppDSN:              appDSN,
		DBSimpleProtocol:    simpleProtocol,
		SigningKey:          signingKey,
		AllowedOrigins:      allowedOrigins,
		CookieSecure:        cookieSecure,
		SessionTTL:          sessionTTL,
		ProxySharedSecret:   strings.TrimSpace(getenv("LEXDAG_PROXY_SHARED_SECRET")),
		TrustProxyHeaders:   trustProxy,
		Argon2MaxConcurrent: argon2Conc,
		EnableDocs:          enableDocs,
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
