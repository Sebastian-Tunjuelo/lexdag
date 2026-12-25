package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	defaultArgon2MemoryKiB     uint32 = 32768 // 32 MiB
	defaultArgon2Time          uint32 = 2
	defaultArgon2Threads       uint8  = 1
	defaultArgon2SaltLength    uint32 = 16
	defaultArgon2KeyLength     uint32 = 32
	defaultArgon2MaxConcurrent        = 2
	defaultArgon2AcquireWait          = 5 * time.Second

	// Límites defensivos al parsear hashes PHC para prevenir DoS por parámetros excesivos.
	maxArgon2MemoryKiB  uint32 = 262144 // 256 MiB
	maxArgon2Time       uint32 = 10
	maxArgon2Threads    uint8  = 4
	minArgon2SaltLength uint32 = 8
	maxArgon2SaltLength uint32 = 64
	minArgon2KeyLength  uint32 = 16
	maxArgon2KeyLength  uint32 = 64
)

// Argon2Config parametriza PasswordHasher con semáforo de concurrencia seguro para 512 MB RAM.
type Argon2Config struct {
	MemoryKiB     uint32
	Time          uint32
	Threads       uint8
	SaltLength    uint32
	KeyLength     uint32
	MaxConcurrent int
	AcquireWait   time.Duration
}

// PasswordHasher ejecuta hashing y verificación Argon2id acotados por semáforo.
type PasswordHasher struct {
	cfg       Argon2Config
	sem       chan struct{}
	dummyHash string
}

// NewPasswordHasher valida la configuración, inicializa el semáforo y precalcula el hash ficticio anti-enumeración.
func NewPasswordHasher(cfg Argon2Config) (*PasswordHasher, error) {
	if cfg.MemoryKiB == 0 {
		cfg.MemoryKiB = defaultArgon2MemoryKiB
	}
	if cfg.Time == 0 {
		cfg.Time = defaultArgon2Time
	}
	if cfg.Threads == 0 {
		cfg.Threads = defaultArgon2Threads
	}
	if cfg.SaltLength == 0 {
		cfg.SaltLength = defaultArgon2SaltLength
	}
	if cfg.KeyLength == 0 {
		cfg.KeyLength = defaultArgon2KeyLength
	}
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = defaultArgon2MaxConcurrent
	}
	if cfg.AcquireWait == 0 {
		cfg.AcquireWait = defaultArgon2AcquireWait
	}

	if cfg.MemoryKiB > maxArgon2MemoryKiB {
		return nil, fmt.Errorf("auth: MemoryKiB (%d) excede el máximo (%d)", cfg.MemoryKiB, maxArgon2MemoryKiB)
	}
	if cfg.Time > maxArgon2Time {
		return nil, fmt.Errorf("auth: Time (%d) excede el máximo (%d)", cfg.Time, maxArgon2Time)
	}
	if cfg.Threads > maxArgon2Threads {
		return nil, fmt.Errorf("auth: Threads (%d) excede el máximo (%d)", cfg.Threads, maxArgon2Threads)
	}
	if cfg.SaltLength < minArgon2SaltLength || cfg.SaltLength > maxArgon2SaltLength {
		return nil, fmt.Errorf("auth: SaltLength (%d) fuera de rango [%d..%d]", cfg.SaltLength, minArgon2SaltLength, maxArgon2SaltLength)
	}
	if cfg.KeyLength < minArgon2KeyLength || cfg.KeyLength > maxArgon2KeyLength {
		return nil, fmt.Errorf("auth: KeyLength (%d) fuera de rango [%d..%d]", cfg.KeyLength, minArgon2KeyLength, maxArgon2KeyLength)
	}
	if cfg.MaxConcurrent < 1 {
		return nil, fmt.Errorf("auth: MaxConcurrent (%d) debe ser >= 1", cfg.MaxConcurrent)
	}
	if cfg.AcquireWait < 0 {
		return nil, fmt.Errorf("auth: AcquireWait (%s) debe ser >= 0", cfg.AcquireWait)
	}

	h := &PasswordHasher{
		cfg: cfg,
		sem: make(chan struct{}, cfg.MaxConcurrent),
	}

	// Precomputar un hash ficticio con los mismos parámetros para verificación anti-enumeración.
	salt := make([]byte, cfg.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("auth: error al generar sal ficticia: %w", err)
	}
	sum := argon2.IDKey([]byte("lexdag-dummy-password-anti-enum"), salt, cfg.Time, cfg.MemoryKiB, cfg.Threads, cfg.KeyLength)
	h.dummyHash = encodePHC(cfg.MemoryKiB, cfg.Time, cfg.Threads, salt, sum)
	return h, nil
}

func (h *PasswordHasher) acquire(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case h.sem <- struct{}{}:
		return nil
	default:
	}

	timer := time.NewTimer(h.cfg.AcquireWait)
	defer timer.Stop()

	select {
	case h.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ErrHasherBusy
	case <-timer.C:
		return ErrHasherBusy
	}
}

func (h *PasswordHasher) release() {
	<-h.sem
}

// Hash deriva un hash Argon2id en formato PHC estándar usando sal aleatoria criptográfica.
func (h *PasswordHasher) Hash(ctx context.Context, password string) (string, error) {
	if err := h.acquire(ctx); err != nil {
		return "", err
	}
	defer h.release()

	salt := make([]byte, h.cfg.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: error al generar sal aleatoria: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, h.cfg.Time, h.cfg.MemoryKiB, h.cfg.Threads, h.cfg.KeyLength)
	return encodePHC(h.cfg.MemoryKiB, h.cfg.Time, h.cfg.Threads, salt, key), nil
}

// Verify verifica password contra una cadena PHC Argon2id en tiempo constante.
// Retorna (false, nil) si la contraseña no coincide o el formato PHC es inválido.
// Retorna ErrHasherBusy si el semáforo de concurrencia está saturado o ctx vence.
func (h *PasswordHasher) Verify(ctx context.Context, password, encodedHash string) (bool, error) {
	params, salt, expectedKey, err := decodePHC(encodedHash)
	if err != nil {
		return false, nil
	}

	if err := h.acquire(ctx); err != nil {
		return false, err
	}
	defer h.release()

	// #nosec G115 -- decodePHC garantiza len(expectedKey) <= maxArgon2KeyLength (64)
	actualKey := argon2.IDKey([]byte(password), salt, params.time, params.memory, params.threads, uint32(len(expectedKey)))
	return subtle.ConstantTimeCompare(actualKey, expectedKey) == 1, nil
}

// VerifyDummy ejecuta una verificación Argon2id ficticia para mitigar enumeración por tiempo en login.
func (h *PasswordHasher) VerifyDummy(ctx context.Context, password string) error {
	_, err := h.Verify(ctx, password, h.dummyHash)
	return err
}

type phcParams struct {
	memory  uint32
	time    uint32
	threads uint8
}

func encodePHC(memory, iterations uint32, threads uint8, salt, key []byte) string {
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Key := base64.RawStdEncoding.EncodeToString(key)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memory, iterations, threads, b64Salt, b64Key)
}

func decodePHC(encoded string) (phcParams, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return phcParams{}, nil, nil, errors.New("formato PHC inválido")
	}

	var version int
	if !strings.HasPrefix(parts[2], "v=") {
		return phcParams{}, nil, nil, errors.New("versión PHC ausente")
	}
	version, err := strconv.Atoi(strings.TrimPrefix(parts[2], "v="))
	if err != nil || version != argon2.Version {
		return phcParams{}, nil, nil, errors.New("versión Argon2id no soportada")
	}

	paramParts := strings.Split(parts[3], ",")
	if len(paramParts) != 3 {
		return phcParams{}, nil, nil, errors.New("parámetros PHC inválidos")
	}
	var mVal, tVal, pVal uint64
	if !strings.HasPrefix(paramParts[0], "m=") || !strings.HasPrefix(paramParts[1], "t=") || !strings.HasPrefix(paramParts[2], "p=") {
		return phcParams{}, nil, nil, errors.New("claves de parámetros PHC inválidas")
	}
	mVal, err = strconv.ParseUint(strings.TrimPrefix(paramParts[0], "m="), 10, 32)
	if err != nil || mVal == 0 || mVal > uint64(maxArgon2MemoryKiB) {
		return phcParams{}, nil, nil, errors.New("parámetro m fuera de rango")
	}
	tVal, err = strconv.ParseUint(strings.TrimPrefix(paramParts[1], "t="), 10, 32)
	if err != nil || tVal == 0 || tVal > uint64(maxArgon2Time) {
		return phcParams{}, nil, nil, errors.New("parámetro t fuera de rango")
	}
	pVal, err = strconv.ParseUint(strings.TrimPrefix(paramParts[2], "p="), 10, 8)
	if err != nil || pVal == 0 || pVal > uint64(maxArgon2Threads) {
		return phcParams{}, nil, nil, errors.New("parámetro p fuera de rango")
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < int(minArgon2SaltLength) || len(salt) > int(maxArgon2SaltLength) {
		return phcParams{}, nil, nil, errors.New("sal PHC inválida")
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(key) < int(minArgon2KeyLength) || len(key) > int(maxArgon2KeyLength) {
		return phcParams{}, nil, nil, errors.New("hash PHC inválido")
	}

	return phcParams{
		memory:  uint32(mVal),
		time:    uint32(tVal),
		threads: uint8(pVal),
	}, salt, key, nil
}
