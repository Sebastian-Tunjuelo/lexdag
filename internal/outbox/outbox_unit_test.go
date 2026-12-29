package outbox

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRF6_BackoffAndSanitization(t *testing.T) {
	t.Run("RF-6: computeBackoff respeta crecimiento exponencial, techo MaxBackoff y jitter acotado", func(t *testing.T) {
		wp := &WorkerPool{
			cfg: WorkerConfig{
				BaseBackoff: 5 * time.Second,
				MaxBackoff:  30 * time.Second,
				JitterRatio: 0.2,
			},
		}

		cases := []struct {
			attempt int32
			min     time.Duration
			max     time.Duration
		}{
			{1, 5 * time.Second, 6 * time.Second},
			{2, 10 * time.Second, 12 * time.Second},
			{3, 20 * time.Second, 24 * time.Second},
			{4, 30 * time.Second, 36 * time.Second},
			{10, 30 * time.Second, 36 * time.Second},
		}
		for _, tc := range cases {
			for range 20 {
				got := wp.computeBackoff(tc.attempt)
				if got < tc.min || got > tc.max {
					t.Fatalf("attempt=%d: backoff=%s fuera de [%s, %s]", tc.attempt, got, tc.min, tc.max)
				}
			}
		}
	})

	t.Run("RF-6: DisableJitter desactiva el jitter explicitamente sin afectar default", func(t *testing.T) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("GenerateKey: %v", err)
		}

		wpNoJitter, err := NewWorkerPool(&pgxpool.Pool{}, priv, WorkerConfig{
			BaseBackoff:   5 * time.Second,
			MaxBackoff:    30 * time.Second,
			DisableJitter: true,
		})
		if err != nil {
			t.Fatalf("NewWorkerPool(DisableJitter=true): %v", err)
		}
		if wpNoJitter.cfg.JitterRatio != 0 {
			t.Fatalf("esperaba JitterRatio=0 con DisableJitter=true, obtuve %.3f", wpNoJitter.cfg.JitterRatio)
		}
		for range 10 {
			if got := wpNoJitter.computeBackoff(2); got != 10*time.Second {
				t.Fatalf("esperaba backoff exacto 10s sin jitter, obtuve %s", got)
			}
		}

		wpDefault, err := NewWorkerPool(&pgxpool.Pool{}, priv, WorkerConfig{
			BaseBackoff: 5 * time.Second,
			MaxBackoff:  30 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewWorkerPool(default): %v", err)
		}
		if wpDefault.cfg.JitterRatio != DefaultJitterRatio {
			t.Fatalf("esperaba DefaultJitterRatio (%.2f), obtuve %.2f", DefaultJitterRatio, wpDefault.cfg.JitterRatio)
		}
	})

	t.Run("RF-6: SanitizeErrorCode y SanitizeErrorDetail truncan por runas y eliminan caracteres de control", func(t *testing.T) {
		if got := SanitizeErrorCode("   "); got != "JOB_EXECUTION_FAILED" {
			t.Fatalf("esperaba fallback, obtuve %q", got)
		}
		longCode := strings.Repeat("A", 150)
		if got := SanitizeErrorCode(longCode); len(got) != maxErrorCodeRunes {
			t.Fatalf("esperaba longitud %d, obtuve %d", maxErrorCodeRunes, len(got))
		}
		if got := SanitizeErrorCode("ERR BAD!@#"); got != "ERR_BAD" {
			t.Fatalf("código sanitizado inesperado: %q", got)
		}

		rawDetail := "línea 1\n\t  línea 2\r\n" + strings.Repeat("á", 600)
		gotDetail := SanitizeErrorDetail(rawDetail)
		if strings.ContainsAny(gotDetail, "\n\r\t") {
			t.Fatalf("detail no debe contener saltos/tabs: %q", gotDetail)
		}
		if utf8.RuneCountInString(gotDetail) > maxErrorDetailRunes {
			t.Fatalf("detail excede %d runas: %d", maxErrorDetailRunes, utf8.RuneCountInString(gotDetail))
		}

		pe := &PermanentError{Code: "PR_NOT_FOUND", Detail: "no existe\nPR"}
		if pe.Error() != "PR_NOT_FOUND: no existe PR" {
			t.Fatalf("PermanentError.Error() inesperado: %q", pe.Error())
		}
	})
}
