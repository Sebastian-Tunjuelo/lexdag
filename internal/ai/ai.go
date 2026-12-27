package ai

import (
	"context"
	"errors"
	"time"
)

const (
	ProviderFake   = "fake"
	ProviderGemini = "gemini"

	EmbeddingDimensions   = 768
	TaskTypeSemanticSim   = "SEMANTIC_SIMILARITY"
	DefaultGeminiEmbedMod = "gemini-embedding-001"
	DefaultGeminiGenMod   = "gemini-2.5-flash"
	DefaultFakeEmbedMod   = "fake-hash-768"
	DefaultFakeGenMod     = "fake-detector-v1"
	DefaultRequestTimeout = 20 * time.Second
	DefaultEmbedBatchSize = 32
)

// ErrTransient marca errores transitorios y reintentables del proveedor IA (HTTP 429, 5xx, timeout, JSON inválido).
var ErrTransient = errors.New("ai: error transitorio del proveedor IA")

// Embedder genera embeddings vectoriales L2-normalizados de dimensión fija.
type Embedder interface {
	Model() string
	Dimensions() int
	TaskType() string
	EmbedTexts(ctx context.Context, texts []string) ([][]float32, error)
}

// ClauseInput describe una cláusula contractual enviada como dato no confiable al detector.
type ClauseInput struct {
	DocKey   string `json:"doc_key"`
	ClauseID string `json:"clause_id"`
	Heading  string `json:"heading"`
	Body     string `json:"body"`
}

// ContradictionRequest agrupa la cláusula origen y las candidatas recuperadas por RAG.
type ContradictionRequest struct {
	Source     ClauseInput
	Candidates []ClauseInput
}

// RawContradiction representa un hallazgo crudo retornado por el modelo antes de validación en servidor.
type RawContradiction struct {
	SourceDocKey    string `json:"source_doc_key"`
	SourceClauseID  string `json:"source_clause_id"`
	RelatedDocKey   string `json:"related_doc_key"`
	RelatedClauseID string `json:"related_clause_id"`
	SourceExcerpt   string `json:"source_excerpt"`
	RelatedExcerpt  string `json:"related_excerpt"`
	Explanation     string `json:"explanation"`
	SeverityHint    string `json:"severity,omitempty"` // ignorado/forzado a "warning" por D-13
}

// DetectionUsage registra métricas operativas sin contenido contractual ni PII.
type DetectionUsage struct {
	InputTokens  int
	OutputTokens int
	Latency      time.Duration
}

// DetectionResponse encapsula los hallazgos crudos y el uso de tokens/latencia.
type DetectionResponse struct {
	Findings []RawContradiction
	Usage    DetectionUsage
}

// ContradictionDetector analiza posibles contradicciones entre una cláusula origen y sus candidatas.
type ContradictionDetector interface {
	Model() string
	DetectContradictions(ctx context.Context, req ContradictionRequest) (DetectionResponse, error)
}
