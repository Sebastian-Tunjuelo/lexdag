package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"google.golang.org/genai"
)

// GeminiConfig configura GeminiClient (google.golang.org/genai).
type GeminiConfig struct {
	APIKey     string
	EmbedModel string
	GenModel   string
	Timeout    time.Duration
	BatchSize  int
	BaseURL    string // opcional; usado exclusivamente en pruebas con httptest
	HTTPClient *http.Client
}

// GeminiClient implementa Embedder y ContradictionDetector sobre el SDK oficial google.golang.org/genai.
type GeminiClient struct {
	client     *genai.Client
	embedModel string
	genModel   string
	timeout    time.Duration
	batchSize  int
}

// NewGeminiClient construye un cliente Gemini validando APIKey y deshabilitando reintentos internos del SDK.
func NewGeminiClient(ctx context.Context, cfg GeminiConfig) (*GeminiClient, error) {
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, errors.New("ai: LEXDAG_GEMINI_API_KEY es obligatoria para el proveedor gemini")
	}

	embedModel := strings.TrimSpace(cfg.EmbedModel)
	if embedModel == "" {
		embedModel = DefaultGeminiEmbedMod
	}
	genModel := strings.TrimSpace(cfg.GenModel)
	if genModel == "" {
		genModel = DefaultGeminiGenMod
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	batchSize := cfg.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultEmbedBatchSize
	}

	noRetry := int32(1)
	httpOpts := genai.HTTPOptions{
		BaseURL: strings.TrimSpace(cfg.BaseURL),
		Timeout: &timeout,
		RetryOptions: &genai.HTTPRetryOptions{
			Attempts: &noRetry,
		},
	}

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:      apiKey,
		Backend:     genai.BackendGeminiAPI,
		HTTPOptions: httpOpts,
		HTTPClient:  cfg.HTTPClient,
	})
	if err != nil {
		return nil, errors.New("ai: no se pudo inicializar cliente Gemini")
	}

	return &GeminiClient{
		client:     client,
		embedModel: embedModel,
		genModel:   genModel,
		timeout:    timeout,
		batchSize:  batchSize,
	}, nil
}

func (c *GeminiClient) Model() string    { return c.embedModel }
func (c *GeminiClient) GenModel() string { return c.genModel }
func (c *GeminiClient) Dimensions() int  { return EmbeddingDimensions }
func (c *GeminiClient) TaskType() string { return TaskTypeSemanticSim }

// EmbedTexts invoca Gemini Embeddings en lotes acotados (768d, SEMANTIC_SIMILARITY) y normaliza L2 cada vector.
func (c *GeminiClient) EmbedTexts(ctx context.Context, texts []string) (res [][]float32, retErr error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}

	ctx, span := startAISpan(ctx, "ai.embed", ProviderGemini, c.embedModel)
	defer func() {
		recordAIRequest(ctx, span, ProviderGemini, "embed", retErr)
		span.End()
	}()

	dim := int32(EmbeddingDimensions)
	out := make([][]float32, 0, len(texts))

	for start := 0; start < len(texts); start += c.batchSize {
		end := start + c.batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch := texts[start:end]
		contents := make([]*genai.Content, len(batch))
		for i, text := range batch {
			contents[i] = genai.NewContentFromText(text, genai.RoleUser)
		}

		reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
		resp, err := c.client.Models.EmbedContent(reqCtx, c.embedModel, contents, &genai.EmbedContentConfig{
			TaskType:             TaskTypeSemanticSim,
			OutputDimensionality: &dim,
		})
		cancel()
		if err != nil {
			return nil, classifyGeminiError(err, "embeddings")
		}
		if resp == nil || len(resp.Embeddings) != len(batch) {
			return nil, &outbox.PermanentError{
				Code:   "AI_INVALID_RESPONSE",
				Detail: "cantidad inesperada de embeddings en respuesta de Gemini",
			}
		}
		for _, emb := range resp.Embeddings {
			if emb == nil {
				return nil, &outbox.PermanentError{
					Code:   "AI_INVALID_RESPONSE",
					Detail: "embedding nulo en respuesta de Gemini",
				}
			}
			normed, normErr := L2Normalize(emb.Values, EmbeddingDimensions)
			if normErr != nil {
				return nil, normErr
			}
			out = append(out, normed)
		}
	}

	return out, nil
}

type geminiContradictionPayload struct {
	Findings []RawContradiction `json:"findings"`
}

func contradictionResponseSchema() *genai.Schema {
	return &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"findings": {
				Type: genai.TypeArray,
				Items: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"source_doc_key":    {Type: genai.TypeString},
						"source_clause_id":  {Type: genai.TypeString},
						"related_doc_key":   {Type: genai.TypeString},
						"related_clause_id": {Type: genai.TypeString},
						"source_excerpt":    {Type: genai.TypeString},
						"related_excerpt":   {Type: genai.TypeString},
						"explanation":       {Type: genai.TypeString},
						"severity":          {Type: genai.TypeString},
					},
					Required: []string{
						"source_doc_key",
						"source_clause_id",
						"related_doc_key",
						"related_clause_id",
						"source_excerpt",
						"related_excerpt",
						"explanation",
					},
				},
			},
		},
		Required: []string{"findings"},
	}
}

// DetectContradictions invoca gemini-2.5-flash con delimitadores anti-prompt injection y salida JSON estructurada.
func (c *GeminiClient) DetectContradictions(ctx context.Context, req ContradictionRequest) (outResp DetectionResponse, retErr error) {
	ctx, span := startAISpan(ctx, "ai.detect_contradictions", ProviderGemini, c.genModel)
	defer func() {
		recordAIRequest(ctx, span, ProviderGemini, "detect", retErr)
		if retErr == nil {
			recordAITokens(ctx, ProviderGemini, c.genModel, outResp.Usage.InputTokens, outResp.Usage.OutputTokens)
		}
		span.End()
	}()

	systemPrompt, userPrompt := BuildDelimitedPrompt(req)
	temp := float32(0)

	start := time.Now()
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	resp, err := c.client.Models.GenerateContent(
		reqCtx,
		c.genModel,
		[]*genai.Content{genai.NewContentFromText(userPrompt, genai.RoleUser)},
		&genai.GenerateContentConfig{
			SystemInstruction: &genai.Content{
				Parts: []*genai.Part{{Text: systemPrompt}},
			},
			ResponseMIMEType: "application/json",
			ResponseSchema:   contradictionResponseSchema(),
			Temperature:      &temp,
		},
	)
	cancel()
	latency := time.Since(start)
	if err != nil {
		return DetectionResponse{}, classifyGeminiError(err, "generate")
	}
	if resp == nil {
		return DetectionResponse{}, fmt.Errorf("%w: respuesta vacía de Gemini (AI_INVALID_JSON)", ErrTransient)
	}

	rawText := strings.TrimSpace(resp.Text())
	if rawText == "" {
		return DetectionResponse{}, fmt.Errorf("%w: respuesta JSON vacía de Gemini (AI_INVALID_JSON)", ErrTransient)
	}

	var parsed geminiContradictionPayload
	if err := json.Unmarshal([]byte(rawText), &parsed); err != nil {
		return DetectionResponse{}, fmt.Errorf("%w: respuesta JSON inválida de Gemini (AI_INVALID_JSON)", ErrTransient)
	}
	if parsed.Findings == nil {
		parsed.Findings = []RawContradiction{}
	}

	var usage DetectionUsage
	usage.Latency = latency
	if resp.UsageMetadata != nil {
		usage.InputTokens = int(resp.UsageMetadata.PromptTokenCount)
		usage.OutputTokens = int(resp.UsageMetadata.CandidatesTokenCount)
	}

	return DetectionResponse{
		Findings: parsed.Findings,
		Usage:    usage,
	}, nil
}

// GeminiDetectorAdapter adapta *GeminiClient para exponer GenModel() como Model() en ContradictionDetector.
type GeminiDetectorAdapter struct {
	client *GeminiClient
}

// NewGeminiDetectorAdapter crea un ContradictionDetector respaldado por *GeminiClient.
func NewGeminiDetectorAdapter(client *GeminiClient) *GeminiDetectorAdapter {
	return &GeminiDetectorAdapter{client: client}
}

func (a *GeminiDetectorAdapter) Model() string {
	if a == nil || a.client == nil {
		return DefaultGeminiGenMod
	}
	return a.client.genModel
}

func (a *GeminiDetectorAdapter) DetectContradictions(ctx context.Context, req ContradictionRequest) (DetectionResponse, error) {
	if a == nil || a.client == nil {
		return DetectionResponse{}, errors.New("ai: GeminiDetectorAdapter nulo")
	}
	return a.client.DetectContradictions(ctx, req)
}

func classifyGeminiError(err error, op string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: timeout en llamada Gemini (%s)", ErrTransient, op)
	}

	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		return classifyAPIStatus(apiErr.Code, op)
	}
	var apiErrPtr *genai.APIError
	if errors.As(err, &apiErrPtr) && apiErrPtr != nil {
		return classifyAPIStatus(apiErrPtr.Code, op)
	}

	return fmt.Errorf("%w: fallo de red en llamada Gemini (%s)", ErrTransient, op)
}

func classifyAPIStatus(code int, op string) error {
	switch code {
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w: Gemini rate limit HTTP %d (%s)", ErrTransient, code, op)
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return &outbox.PermanentError{
			Code:   "AI_PROVIDER_REJECTED",
			Detail: outbox.SanitizeErrorDetail(fmt.Sprintf("solicitud rechazada por Gemini HTTP %d (%s)", code, op)),
		}
	default:
		if code >= 500 && code <= 599 {
			return fmt.Errorf("%w: Gemini error servidor HTTP %d (%s)", ErrTransient, code, op)
		}
		return &outbox.PermanentError{
			Code:   "AI_PROVIDER_REJECTED",
			Detail: outbox.SanitizeErrorDetail(fmt.Sprintf("error HTTP %d de Gemini (%s)", code, op)),
		}
	}
}
