package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTimeout   = 60 * time.Second
	defaultUserAgent = "lexdag-cli/0.2"
	maxErrorBodySize = 1 << 20 // 1 MiB
)

// Options configura el cliente HTTP tipado hacia lexdagd.
type Options struct {
	HTTPClient        *http.Client
	AllowInsecureHTTP bool
	UserAgent         string
	Timeout           time.Duration
}

// Client es el cliente HTTP reutilizable hacia lexdagd (exclusivamente PAT Bearer, sin cookies).
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
	userAgent  string
}

// ValidateServerURL normaliza y valida la URL base del servidor.
// Permite http:// únicamente en loopback (localhost, 127.0.0.1, ::1) o con allowInsecureHTTP.
func ValidateServerURL(rawURL string, allowInsecureHTTP bool) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", newLocalError(ErrCodeInsecureTransport, "la URL del servidor es obligatoria", nil)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", newLocalError(ErrCodeInsecureTransport, fmt.Sprintf("URL de servidor inválida %q: %v", trimmed, err), err)
	}
	if u.Host == "" {
		return "", newLocalError(ErrCodeInsecureTransport, fmt.Sprintf("la URL del servidor debe incluir un host: %q", trimmed), nil)
	}
	if u.User != nil {
		return "", newLocalError(ErrCodeInsecureTransport, "la URL del servidor no debe incluir credenciales embebidas", nil)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", newLocalError(ErrCodeInsecureTransport, "la URL base del servidor no debe incluir query string ni fragmento", nil)
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		host := strings.ToLower(u.Hostname())
		isLoopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
		if !isLoopback && !allowInsecureHTTP {
			return "", newLocalError(
				ErrCodeInsecureTransport,
				fmt.Sprintf("se requiere https:// para %q (use --insecure-http o LEXDAG_ALLOW_INSECURE_HTTP=true solo bajo su responsabilidad)", trimmed),
				nil,
			)
		}
	default:
		return "", newLocalError(ErrCodeInsecureTransport, fmt.Sprintf("esquema de URL no soportado %q (use https:// o http:// en loopback)", u.Scheme), nil)
	}

	u.Scheme = scheme
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// New crea un Client validando transporte TLS y evitando cualquier CookieJar.
func New(baseURL, token string, opts Options) (*Client, error) {
	normalized, err := ValidateServerURL(baseURL, opts.AllowInsecureHTTP)
	if err != nil {
		return nil, err
	}
	cleanToken := strings.TrimSpace(token)
	if cleanToken == "" {
		return nil, newLocalError("UNAUTHORIZED", "se requiere un PAT válido para comunicarse con lexdagd", nil)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	var hc *http.Client
	if opts.HTTPClient != nil {
		cloned := *opts.HTTPClient
		cloned.Jar = nil // Jamás almacenar ni enviar cookies de sesión humana.
		hc = &cloned
	} else {
		hc = &http.Client{
			Timeout: timeout,
			Jar:     nil,
		}
	}

	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = defaultUserAgent
	}

	return &Client{
		baseURL:    normalized,
		token:      cleanToken,
		httpClient: hc,
		userAgent:  ua,
	}, nil
}

// BaseURL devuelve la URL base normalizada del servidor.
func (c *Client) BaseURL() string {
	return c.baseURL
}

func (c *Client) buildURL(path string, query url.Values) string {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

func (c *Client) setCommonHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", c.userAgent)
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	var reqBody io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return newLocalError(ErrCodeNetworkError, "no se pudo serializar el cuerpo JSON de la petición", err)
		}
		reqBody = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.buildURL(path, query), reqBody)
	if err != nil {
		return newLocalError(ErrCodeNetworkError, "no se pudo construir la petición HTTP", err)
	}
	c.setCommonHeaders(req)
	req.Header.Set("Accept", "application/json, application/problem+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return newLocalError(ErrCodeNetworkError, fmt.Sprintf("error de conectividad con %s: %s", c.baseURL, sanitizeNetworkError(err, c.token)), err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return newLocalError(ErrCodeNetworkError, "error al leer la respuesta del servidor", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return newLocalError(ErrCodeNetworkError, "el servidor devolvió una respuesta JSON inválida", err)
	}
	return nil
}

func decodeAPIError(resp *http.Response) *APIError {
	apiErr := &APIError{
		Status: resp.StatusCode,
	}
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
			apiErr.RetryAfter = secs
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
	if err == nil && len(bytes.TrimSpace(raw)) > 0 {
		var problem struct {
			Code        string               `json:"code"`
			Detail      string               `json:"detail"`
			Title       string               `json:"title"`
			Conflicts   []TreeConflictDetail `json:"conflicts"`
			FailedGates []GateFailureDetail  `json:"failed_gates"`
		}
		if jsonErr := json.Unmarshal(raw, &problem); jsonErr == nil {
			apiErr.Code = strings.TrimSpace(problem.Code)
			apiErr.Detail = strings.TrimSpace(problem.Detail)
			if apiErr.Detail == "" {
				apiErr.Detail = strings.TrimSpace(problem.Title)
			}
			apiErr.Conflicts = problem.Conflicts
			apiErr.FailedGates = problem.FailedGates
		}
	}
	if apiErr.Code == "" {
		apiErr.Code = defaultCodeForStatus(resp.StatusCode)
	}
	if apiErr.Detail == "" {
		apiErr.Detail = http.StatusText(resp.StatusCode)
		if apiErr.Detail == "" {
			apiErr.Detail = fmt.Sprintf("error HTTP %d", resp.StatusCode)
		}
	}
	return apiErr
}

func defaultCodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return "INVALID_REQUEST"
	case http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case http.StatusForbidden:
		return "FORBIDDEN"
	case http.StatusNotFound:
		return "RESOURCE_NOT_FOUND"
	case http.StatusConflict:
		return "CONFLICT"
	case http.StatusUnprocessableEntity:
		return "VALIDATION_ERROR"
	case http.StatusTooManyRequests:
		return "RATE_LIMIT_EXCEEDED"
	case http.StatusServiceUnavailable:
		return "SERVICE_UNAVAILABLE"
	default:
		return "INTERNAL_ERROR"
	}
}

func sanitizeNetworkError(err error, secret string) string {
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[OCULTO]")
	}
	return msg
}

func pathSeg(s string) string {
	return url.PathEscape(s)
}
