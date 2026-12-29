export interface ProxyEnv {
  LEXDAG_API_ORIGIN?: string;
  LEXDAG_PROXY_SHARED_SECRET?: string;
}

const HOP_BY_HOP_HEADERS = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "host",
]);

const BODYLESS_METHODS = new Set(["GET", "HEAD"]);

export const DEFAULT_UPSTREAM_TIMEOUT_MS = 25_000;

function problemResponse(
  status: number,
  code: string,
  title: string,
  detail: string,
): Response {
  return new Response(
    JSON.stringify({
      type: `https://lexdag.dev/errors/${code.toLowerCase()}`,
      title,
      status,
      detail,
      code,
    }),
    {
      status,
      headers: {
        "Content-Type": "application/problem+json",
        "Cache-Control": "no-store",
        "X-Content-Type-Options": "nosniff",
      },
    },
  );
}

function parseApiOrigin(rawOrigin: string | undefined): URL | null {
  if (!rawOrigin) return null;
  const trimmed = rawOrigin.trim();
  if (!trimmed) return null;

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }

  if (parsed.username || parsed.password) return null;
  if (parsed.search || parsed.hash) return null;
  if (parsed.pathname !== "/" && parsed.pathname !== "") return null;

  const isLocalHttp =
    parsed.protocol === "http:" &&
    (parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1");
  if (parsed.protocol !== "https:" && !isLocalHttp) {
    return null;
  }

  return parsed;
}

function isAllowedUpstreamPath(rawPathname: string): string | null {
  let decoded: string;
  try {
    decoded = decodeURIComponent(rawPathname);
  } catch {
    return null;
  }

  // Bloqueo explícito de path traversal, backslashes y barras dobles.
  if (
    decoded.includes("\\") ||
    decoded.includes("\0") ||
    decoded.includes("//") ||
    decoded.split("/").some((seg) => seg === "." || seg === "..")
  ) {
    return null;
  }

  // Allowlist estricta: solo /healthz y /api/v1(/...).
  // Nunca exponer /mcp, /openapi.json ni /docs desde Cloudflare Pages Functions.
  if (decoded === "/healthz") {
    return "/healthz";
  }
  if (decoded === "/api/v1" || decoded.startsWith("/api/v1/")) {
    return rawPathname;
  }

  return null;
}

function stripCookieDomain(rawCookie: string): string {
  return rawCookie
    .split(";")
    .filter((part) => !/^\s*domain\s*=/i.test(part))
    .join(";");
}

function extractSetCookies(headers: Headers): string[] {
  const maybeGetSetCookie = headers as Headers & {
    getSetCookie?: () => string[];
  };
  if (typeof maybeGetSetCookie.getSetCookie === "function") {
    return maybeGetSetCookie.getSetCookie();
  }
  const combined = headers.get("set-cookie");
  return combined ? [combined] : [];
}

/**
 * Núcleo puro de proxy first-party para Cloudflare Pages Functions (`/api/*` y `/healthz`).
 * Solo utiliza Web Standard Fetch API para permitir pruebas unitarias directas en Vitest.
 */
export async function proxyApiRequest(
  request: Request,
  env: ProxyEnv,
  fetchImpl: typeof fetch = globalThis.fetch,
  timeoutMs: number = DEFAULT_UPSTREAM_TIMEOUT_MS,
): Promise<Response> {
  const origin = parseApiOrigin(env.LEXDAG_API_ORIGIN);
  const proxySecret = env.LEXDAG_PROXY_SHARED_SECRET?.trim() ?? "";
  if (!origin || !proxySecret) {
    return problemResponse(
      503,
      "SERVICE_UNAVAILABLE",
      "Proxy no configurado",
      "El proxy first-party no tiene configuradas las variables de entorno requeridas.",
    );
  }

  const incomingUrl = new URL(request.url);
  const allowedPath = isAllowedUpstreamPath(incomingUrl.pathname);
  if (!allowedPath) {
    return problemResponse(
      404,
      "RESOURCE_NOT_FOUND",
      "Ruta no disponible",
      "La ruta solicitada no está habilitada a través del proxy web.",
    );
  }

  const upstreamUrl = new URL(`${origin.origin}${allowedPath}${incomingUrl.search}`);

  // Construir cabeceras seguras alineadas con ResolveClientIP (internal/httpapi/ip.go).
  const outHeaders = new Headers();
  const connectionTokens = new Set<string>();
  const connHeader = request.headers.get("connection");
  if (connHeader) {
    for (const token of connHeader.split(",")) {
      const clean = token.trim().toLowerCase();
      if (clean) connectionTokens.add(clean);
    }
  }

  request.headers.forEach((value, key) => {
    const lower = key.toLowerCase();
    if (HOP_BY_HOP_HEADERS.has(lower) || connectionTokens.has(lower)) return;
    // Anti-spoofing: nunca confiar en secreto ni en X-Forwarded-For arbitrario del cliente.
    if (lower === "x-lexdag-proxy-secret" || lower === "x-forwarded-for") return;
    outHeaders.append(key, value);
  });

  // Inyección del secreto compartido autenticado.
  outHeaders.set("X-LexDAG-Proxy-Secret", proxySecret);

  const controller = new AbortController();
  let timedOut = false;
  const onCallerAbort = () => {
    controller.abort(request.signal.reason);
  };
  if (request.signal) {
    if (request.signal.aborted) {
      controller.abort(request.signal.reason);
    } else {
      request.signal.addEventListener("abort", onCallerAbort, { once: true });
    }
  }
  const timeoutId = setTimeout(() => {
    timedOut = true;
    controller.abort(new DOMException("Upstream timeout", "TimeoutError"));
  }, timeoutMs);

  const method = request.method.toUpperCase();
  const init: RequestInit = {
    method,
    headers: outHeaders,
    redirect: "manual",
    signal: controller.signal,
  };
  if (!BODYLESS_METHODS.has(method) && request.body) {
    init.body = request.body;
    // Requerido por runtimes Fetch streaming (Node/Workers) al reenviar ReadableStream.
    (init as RequestInit & { duplex?: "half" }).duplex = "half";
  }

  let upstreamRes: Response;
  try {
    upstreamRes = await fetchImpl(upstreamUrl.toString(), init);
  } catch {
    if (timedOut || (controller.signal.aborted && !request.signal?.aborted)) {
      return problemResponse(
        504,
        "GATEWAY_TIMEOUT",
        "Tiempo de espera agotado",
        "El servidor lexdagd tardó demasiado en responder.",
      );
    }
    return problemResponse(
      502,
      "SERVICE_UNAVAILABLE",
      "Servicio temporalmente no disponible",
      "No fue posible comunicarse con el servidor lexdagd.",
    );
  } finally {
    clearTimeout(timeoutId);
    if (request.signal) {
      request.signal.removeEventListener("abort", onCallerAbort);
    }
  }

  const resConnectionTokens = new Set<string>();
  const resConnHeader = upstreamRes.headers.get("connection");
  if (resConnHeader) {
    for (const token of resConnHeader.split(",")) {
      const clean = token.trim().toLowerCase();
      if (clean) resConnectionTokens.add(clean);
    }
  }

  const resHeaders = new Headers();
  upstreamRes.headers.forEach((value, key) => {
    const lower = key.toLowerCase();
    if (
      HOP_BY_HOP_HEADERS.has(lower) ||
      resConnectionTokens.has(lower) ||
      lower === "set-cookie"
    ) {
      return;
    }
    resHeaders.append(key, value);
  });

  // Preservar múltiples encabezados Set-Cookie sin Domain para garantizar cookies first-party host-only.
  for (const cookie of extractSetCookies(upstreamRes.headers)) {
    resHeaders.append("Set-Cookie", stripCookieDomain(cookie));
  }

  // Estados sin cuerpo (204, 205, 304) exigen body null en Response().
  const resBody =
    upstreamRes.status === 204 ||
    upstreamRes.status === 205 ||
    upstreamRes.status === 304
      ? null
      : upstreamRes.body;

  return new Response(resBody, {
    status: upstreamRes.status,
    statusText: upstreamRes.statusText,
    headers: resHeaders,
  });
}
