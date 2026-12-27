package eval

import (
	"context"
	"sync/atomic"
	"unicode/utf8"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
)

// EstimateTokens estima tokens de forma determinística (ceil(runes/4)).
func EstimateTokens(s string) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

// CountingEmbedder envuelve un ai.Embedder contabilizando llamadas, textos y tokens estimados
// sin alterar los vectores devueltos.
type CountingEmbedder struct {
	inner           ai.Embedder
	calls           atomic.Int64
	texts           atomic.Int64
	estimatedTokens atomic.Int64
}

// NewCountingEmbedder construye un envoltorio medidor alrededor de inner.
func NewCountingEmbedder(inner ai.Embedder) *CountingEmbedder {
	return &CountingEmbedder{inner: inner}
}

func (c *CountingEmbedder) Model() string    { return c.inner.Model() }
func (c *CountingEmbedder) Dimensions() int  { return c.inner.Dimensions() }
func (c *CountingEmbedder) TaskType() string { return c.inner.TaskType() }

// EmbedTexts delega en inner e incrementa los contadores atómicos.
func (c *CountingEmbedder) EmbedTexts(ctx context.Context, texts []string) ([][]float32, error) {
	c.calls.Add(1)
	c.texts.Add(int64(len(texts)))
	var tok int64
	for _, t := range texts {
		tok += int64(EstimateTokens(t))
	}
	c.estimatedTokens.Add(tok)
	return c.inner.EmbedTexts(ctx, texts)
}

// EmbedStats devuelve una instantánea de los contadores acumulados.
type EmbedStats struct {
	Calls           int64
	Texts           int64
	EstimatedTokens int64
}

// Stats devuelve los valores acumulados hasta el momento.
func (c *CountingEmbedder) Stats() EmbedStats {
	if c == nil {
		return EmbedStats{}
	}
	return EmbedStats{
		Calls:           c.calls.Load(),
		Texts:           c.texts.Load(),
		EstimatedTokens: c.estimatedTokens.Load(),
	}
}

// Reset reinicia los contadores a cero.
func (c *CountingEmbedder) Reset() {
	if c == nil {
		return
	}
	c.calls.Store(0)
	c.texts.Store(0)
	c.estimatedTokens.Store(0)
}
