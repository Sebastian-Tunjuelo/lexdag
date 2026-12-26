package ai

import (
	"fmt"
	"math"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
)

// L2Normalize valida dimensión, finitud y norma positiva del vector y retorna una copia unitaria.
func L2Normalize(vec []float32, expectedDim int) ([]float32, error) {
	if expectedDim <= 0 {
		return nil, &outbox.PermanentError{
			Code:   "AI_INVALID_RESPONSE",
			Detail: "dimensión esperada inválida para embedding",
		}
	}
	if len(vec) == 0 {
		return nil, &outbox.PermanentError{
			Code:   "AI_INVALID_RESPONSE",
			Detail: "vector de embedding vacío",
		}
	}
	if len(vec) != expectedDim {
		return nil, &outbox.PermanentError{
			Code:   "AI_INVALID_RESPONSE",
			Detail: fmt.Sprintf("dimensión de embedding inesperada: %d (esperada %d)", len(vec), expectedDim),
		}
	}

	var sumSq float64
	for i, v := range vec {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, &outbox.PermanentError{
				Code:   "AI_INVALID_RESPONSE",
				Detail: fmt.Sprintf("vector de embedding contiene valor no finito en índice %d", i),
			}
		}
		sumSq += f * f
	}
	norm := math.Sqrt(sumSq)
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil, &outbox.PermanentError{
			Code:   "AI_INVALID_RESPONSE",
			Detail: "vector de embedding con norma cero o no finita",
		}
	}

	out := make([]float32, len(vec))
	for i, v := range vec {
		out[i] = float32(float64(v) / norm)
	}
	return out, nil
}
