package ai

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var (
	durationRe = regexp.MustCompile(`(?i)\b(\d+)\s+(días|dias|meses|horas|años|anos)\b`)
	wordSplit  = regexp.MustCompile(`[^\p{L}\p{N}]+`)

	spanishStopwords = map[string]bool{
		"para": true, "como": true, "este": true, "esta": true, "estos": true,
		"estas": true, "todo": true, "toda": true, "todos": true, "todas": true,
		"entre": true, "sobre": true, "bajo": true, "desde": true, "hasta": true,
		"donde": true, "cuando": true, "cada": true, "otro": true, "otra": true,
		"otros": true, "otras": true, "mismo": true, "misma": true, "seran": true,
		"sera": true, "tener": true, "tiene": true, "debe": true, "deben": true,
		"debera": true, "podra": true, "cualquier": true, "mediante": true,
		"segun": true, "cual": true, "cuales": true, "dicho": true, "dicha": true,
		"días": true, "dias": true, "meses": true, "horas": true, "años": true, "anos": true,
		"parte": true, "partes": true, "plazo": true, "contrato": true, "acuerdo": true,
		"clausula": true,
	}
)

// FakeEmbedder genera embeddings léxicos determinísticos de 768 dimensiones L2-normalizados para desarrollo y CI.
type FakeEmbedder struct {
	modelName string
}

// NewFakeEmbedder crea un FakeEmbedder con modelo fake-hash-768.
func NewFakeEmbedder() *FakeEmbedder {
	return &FakeEmbedder{modelName: DefaultFakeEmbedMod}
}

func (f *FakeEmbedder) Model() string {
	if f == nil || f.modelName == "" {
		return DefaultFakeEmbedMod
	}
	return f.modelName
}

func (f *FakeEmbedder) Dimensions() int { return EmbeddingDimensions }

func (f *FakeEmbedder) TaskType() string { return TaskTypeSemanticSim }

// EmbedTexts produce vectores determinísticos sensibles a tokens normalizados (sin tildes ni mayúsculas).
func (f *FakeEmbedder) EmbedTexts(ctx context.Context, texts []string) (res [][]float32, retErr error) {
	ctx, span := startAISpan(ctx, "ai.embed", ProviderFake, f.Model())
	defer func() {
		recordAIRequest(ctx, span, ProviderFake, "embed", retErr)
		span.End()
	}()

	out := make([][]float32, len(texts))
	for i, text := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vec := make([]float32, EmbeddingDimensions)
		tokens := tokenizeNormalized(text, 3)
		for _, tok := range tokens {
			addTokenFeature(vec, tok, 1.0)
			tokRunes := []rune(tok)
			if len(tokRunes) >= 5 {
				addTokenFeature(vec, "stem:"+string(tokRunes[:5]), 0.5)
			}
		}
		allZero := true
		for _, v := range vec {
			if v != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			vec[0] = 1.0
		}
		normed, err := L2Normalize(vec, EmbeddingDimensions)
		if err != nil {
			return nil, err
		}
		out[i] = normed
	}
	return out, nil
}

func addTokenFeature(vec []float32, feature string, weight float32) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(feature))
	sum := h.Sum64()
	bucket := sum % uint64(EmbeddingDimensions)
	sign := float32(1.0)
	if (sum>>63)&1 == 1 {
		sign = -1.0
	}
	vec[bucket] += sign * weight
}

func stripAccentsLower(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	res, _, err := transform.String(t, s)
	if err != nil {
		res = s
	}
	return strings.ToLower(res)
}

func tokenizeNormalized(s string, minRunes int) []string {
	cleaned := stripAccentsLower(s)
	parts := wordSplit.Split(cleaned, -1)
	var out []string
	for _, p := range parts {
		if len([]rune(p)) >= minRunes {
			out = append(out, p)
		}
	}
	return out
}

// FakeContradictionDetector detecta contradicciones de plazos numéricos de forma determinística en desarrollo y CI.
type FakeContradictionDetector struct {
	modelName string
	Fn        func(ContradictionRequest) []RawContradiction
}

// NewFakeContradictionDetector crea un detector determinístico (con heurística por defecto si Fn es nil).
func NewFakeContradictionDetector() *FakeContradictionDetector {
	return &FakeContradictionDetector{modelName: DefaultFakeGenMod}
}

func (f *FakeContradictionDetector) Model() string {
	if f == nil || f.modelName == "" {
		return DefaultFakeGenMod
	}
	return f.modelName
}

// DetectContradictions ejecuta Fn si está configurada; si no, aplica la heurística de plazos incompatibles.
// Rellena DetectionUsage determinísticamente sobre el prompt delimitado real y el JSON de hallazgos.
func (f *FakeContradictionDetector) DetectContradictions(ctx context.Context, req ContradictionRequest) (outResp DetectionResponse, retErr error) {
	ctx, span := startAISpan(ctx, "ai.detect_contradictions", ProviderFake, f.Model())
	defer func() {
		recordAIRequest(ctx, span, ProviderFake, "detect", retErr)
		if retErr == nil {
			recordAITokens(ctx, ProviderFake, f.Model(), outResp.Usage.InputTokens, outResp.Usage.OutputTokens)
		}
		span.End()
	}()

	if err := ctx.Err(); err != nil {
		return DetectionResponse{}, err
	}
	start := time.Now()
	sysPrompt, userPrompt := BuildDelimitedPrompt(req)
	inTokens := estimateFakeTokens(sysPrompt) + estimateFakeTokens(userPrompt)

	if f != nil && f.Fn != nil {
		findings := f.Fn(req)
		return DetectionResponse{
			Findings: findings,
			Usage: DetectionUsage{
				InputTokens:  inTokens,
				OutputTokens: estimateFindingsTokens(findings),
				Latency:      time.Since(start),
			},
		}, nil
	}

	srcText := joinHeadingBody(req.Source)
	srcDurations := extractDurations(srcText)
	if len(srcDurations) == 0 {
		findings := []RawContradiction{}
		return DetectionResponse{
			Findings: findings,
			Usage: DetectionUsage{
				InputTokens:  inTokens,
				OutputTokens: estimateFindingsTokens(findings),
				Latency:      time.Since(start),
			},
		}, nil
	}
	srcTokens := meaningfulTokenSet(srcText)

	var findings []RawContradiction
	for _, cand := range req.Candidates {
		if cand.DocKey == req.Source.DocKey && cand.ClauseID == req.Source.ClauseID {
			continue
		}
		candText := joinHeadingBody(cand)
		candDurations := extractDurations(candText)
		if len(candDurations) == 0 {
			continue
		}
		candTokens := meaningfulTokenSet(candText)
		if sharedTokenCount(srcTokens, candTokens) < 2 {
			continue
		}
		for _, sd := range srcDurations {
			matched := false
			for _, cd := range candDurations {
				if sd.unit == cd.unit && sd.num != cd.num {
					findings = append(findings, RawContradiction{
						SourceDocKey:    req.Source.DocKey,
						SourceClauseID:  req.Source.ClauseID,
						RelatedDocKey:   cand.DocKey,
						RelatedClauseID: cand.ClauseID,
						SourceExcerpt:   sd.sentence,
						RelatedExcerpt:  cd.sentence,
						Explanation:     "plazo numérico incompatible (" + sd.raw + " frente a " + cd.raw + ") sobre la misma materia",
						SeverityHint:    "warning",
					})
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
	}
	if findings == nil {
		findings = []RawContradiction{}
	}
	return DetectionResponse{
		Findings: findings,
		Usage: DetectionUsage{
			InputTokens:  inTokens,
			OutputTokens: estimateFindingsTokens(findings),
			Latency:      time.Since(start),
		},
	}, nil
}

func estimateFakeTokens(s string) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

func estimateFindingsTokens(findings []RawContradiction) int {
	if findings == nil {
		findings = []RawContradiction{}
	}
	raw, err := json.Marshal(struct {
		Findings []RawContradiction `json:"findings"`
	}{Findings: findings})
	if err != nil {
		return 0
	}
	return estimateFakeTokens(string(raw))
}

type durationHit struct {
	num      string
	unit     string
	raw      string
	sentence string
}

func joinHeadingBody(c ClauseInput) string {
	h := strings.TrimSpace(c.Heading)
	b := strings.TrimSpace(c.Body)
	if b == "" {
		return h
	}
	if h == "" {
		return b
	}
	return h + " " + b
}

func extractDurations(text string) []durationHit {
	segments := strings.FieldsFunc(text, func(r rune) bool {
		return r == '.' || r == ';' || r == '\n'
	})
	var hits []durationHit
	for _, seg := range segments {
		s := strings.TrimSpace(seg)
		if s == "" {
			continue
		}
		matches := durationRe.FindAllStringSubmatch(s, -1)
		for _, m := range matches {
			unit := stripAccentsLower(m[2])
			hits = append(hits, durationHit{
				num:      strings.TrimLeft(m[1], "0"),
				unit:     unit,
				raw:      strings.TrimSpace(m[0]),
				sentence: s,
			})
		}
	}
	for i := range hits {
		if hits[i].num == "" {
			hits[i].num = "0"
		}
	}
	return hits
}

func meaningfulTokenSet(text string) map[string]bool {
	set := make(map[string]bool)
	for _, tok := range tokenizeNormalized(text, 4) {
		if !spanishStopwords[tok] {
			set[tok] = true
		}
	}
	return set
}

func sharedTokenCount(a, b map[string]bool) int {
	n := 0
	for tok := range a {
		if b[tok] {
			n++
		}
	}
	return n
}
