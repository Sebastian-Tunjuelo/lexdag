package httpapi

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

const (
	// ProxySecretHeader valida la procedencia del proxy Cloudflare Pages Functions.
	ProxySecretHeader = "X-LexDAG-Proxy-Secret" // #nosec G101 -- nombre de cabecera HTTP, no credencial
	// CFConnectingIPHeader transporta la IP real cuando el proxy confiable está autenticado.
	CFConnectingIPHeader = "CF-Connecting-IP"
)

// ProxyConfig controla la extracción segura de la IP del cliente tras proxies.
type ProxyConfig struct {
	SharedSecret      string
	TrustProxyHeaders bool
	TrustedHops       int // por defecto 1 (saltos confiables desde la derecha en X-Forwarded-For)
}

// ResolveClientIP determina la IP del cliente con defensa anti-spoofing:
// 1. Acepta CF-Connecting-IP solo si X-LexDAG-Proxy-Secret coincide en tiempo constante.
// 2. Sin secreto válido, ignora CF-Connecting-IP por completo.
// 3. Si TrustProxyHeaders es true, lee X-Forwarded-For tomando el salto confiable.
// 4. En caso contrario, usa RemoteAddr.
func ResolveClientIP(r *http.Request, cfg ProxyConfig) string {
	if cfg.SharedSecret != "" {
		provided := r.Header.Get(ProxySecretHeader)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(cfg.SharedSecret)) == 1 {
			if ip := parseCleanIP(r.Header.Get(CFConnectingIPHeader)); ip != "" {
				return ip
			}
		}
	}

	if cfg.TrustProxyHeaders {
		if xffValues := r.Header.Values("X-Forwarded-For"); len(xffValues) > 0 {
			xff := strings.Join(xffValues, ",")
			parts := strings.Split(xff, ",")
			hops := cfg.TrustedHops
			if hops < 1 {
				hops = 1
			}
			idx := len(parts) - hops
			if idx < 0 {
				idx = 0
			}
			if ip := parseCleanIP(parts[idx]); ip != "" {
				return ip
			}
		}
	}

	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil {
		if ip := parseCleanIP(host); ip != "" {
			return ip
		}
	}
	if ip := parseCleanIP(r.RemoteAddr); ip != "" {
		return ip
	}
	return "unknown"
}

func parseCleanIP(raw string) string {
	candidate := strings.TrimSpace(raw)
	if candidate == "" {
		return ""
	}
	addr, err := netip.ParseAddr(candidate)
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}
