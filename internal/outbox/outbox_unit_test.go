package outbox

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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
