import { useEffect, useRef, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  Loader2,
  RefreshCw,
  Wand2,
} from "lucide-react";
import {
  formatMarkdown,
  parseMarkdown,
  type ParseOutputBody,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { cn, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CodeMirrorEditor } from "@/components/CodeMirrorEditor";

export const PARSE_DEBOUNCE_MS = 400;
export const CLIENT_MAX_PARSE_BYTES = 256 * 1024; // 256 KiB límite preventivo en cliente

export interface MarkdownValidationState {
  valid: boolean;
  parsing: boolean;
  errorCode: string | null;
  errorDetail: string | null;
  rateLimited: boolean;
  docTreeHash: string | null;
  docKey: string | null;
}

interface MarkdownSplitEditorProps {
  value: string;
  onChange: (value: string) => void;
  ariaLabel?: string;
  minHeight?: string;
  onValidationChange?: (state: MarkdownValidationState) => void;
  readOnly?: boolean;
}

function byteLengthUTF8(text: string): number {
  return new TextEncoder().encode(text).byteLength;
}

export function MarkdownSplitEditor({
  value,
  onChange,
  ariaLabel = "Editor Markdown canónico",
  minHeight = "420px",
  onValidationChange,
  readOnly = false,
}: MarkdownSplitEditorProps) {
  const [mobileTab, setMobileTab] = useState<"editor" | "preview">("editor");
  const [parsed, setParsed] = useState<ParseOutputBody | null>(null);
  const [parsedForValue, setParsedForValue] = useState<string | null>(null);
  const [parsing, setParsing] = useState(false);
  const [errorCode, setErrorCode] = useState<string | null>(null);
  const [errorDetail, setErrorDetail] = useState<string | null>(null);
  const [rateLimited, setRateLimited] = useState(false);
  const [oversized, setOversized] = useState(false);
  const [formatPending, setFormatPending] = useState(false);
  const [formatNotice, setFormatNotice] = useState<string | null>(null);
  const [retryToken, setRetryToken] = useState(0);

  const lastParsedTextRef = useRef<string | null>(null);
  const lastHandledRetryRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const onValidationChangeRef = useRef(onValidationChange);
  onValidationChangeRef.current = onValidationChange;

  const isCurrentParseValid =
    !parsing &&
    !errorDetail &&
    !oversized &&
    !rateLimited &&
    Boolean(parsed) &&
    parsedForValue === value;

  useEffect(() => {
    onValidationChangeRef.current?.({
      valid: isCurrentParseValid,
      parsing,
      errorCode,
      errorDetail,
      rateLimited,
      docTreeHash: isCurrentParseValid ? (parsed?.doc_tree_hash ?? null) : null,
      docKey: isCurrentParseValid ? (parsed?.meta.doc_key ?? null) : null,
    });
  }, [
    isCurrentParseValid,
    parsing,
    errorCode,
    errorDetail,
    rateLimited,
    parsed,
  ]);

  useEffect(() => {
    // Limpieza de abort al desmontar.
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (!value.trim()) {
      abortRef.current?.abort();
      setParsed(null);
      setParsedForValue(null);
      setErrorCode("INVALID_FRONTMATTER");
      setErrorDetail("El documento no puede estar vacío.");
      setOversized(false);
      setParsing(false);
      lastParsedTextRef.current = null;
      return;
    }

    const bytes = byteLengthUTF8(value);
    if (bytes > CLIENT_MAX_PARSE_BYTES) {
      abortRef.current?.abort();
      setOversized(true);
      setErrorCode("INVALID_REQUEST");
      setErrorDetail(
        `El documento supera el tamaño preventivo de vista previa (${Math.round(CLIENT_MAX_PARSE_BYTES / 1024)} KiB). Reduce el contenido sin perder tu borrador.`,
      );
      setParsing(false);
      return;
    }
    setOversized(false);

    if (rateLimited) {
      return;
    }

    const isForcedRetry = lastHandledRetryRef.current !== retryToken;
    if (!isForcedRetry && lastParsedTextRef.current === value && parsedForValue === value) {
      abortRef.current?.abort();
      setErrorCode(null);
      setErrorDetail(null);
      setParsing(false);
      return;
    }

    // Cancela cualquier solicitud previa en vuelo al detectar un nuevo cambio antes del debounce.
    abortRef.current?.abort();

    const timer = window.setTimeout(() => {
      const controller = new AbortController();
      abortRef.current = controller;
      lastHandledRetryRef.current = retryToken;

      setParsing(true);
      setErrorCode(null);
      setErrorDetail(null);

      void parseMarkdown(value, { signal: controller.signal })
        .then((res) => {
          if (controller.signal.aborted) return;
          lastParsedTextRef.current = value;
          setParsed(res);
          setParsedForValue(value);
          setErrorCode(null);
          setErrorDetail(null);
          setRateLimited(false);
          setParsing(false);
        })
        .catch((err) => {
          if (controller.signal.aborted) return;
          if (err instanceof DOMException && err.name === "AbortError") {
            return;
          }
          setParsing(false);
          if (isApiProblemError(err)) {
            setErrorCode(err.code);
            if (err.status === 429) {
              setRateLimited(true);
              setErrorDetail(
                "Límite de tasa alcanzado (429 RATE_LIMIT_EXCEEDED). Se pausó la vista previa automática para proteger tu sesión; tu borrador está intacto.",
              );
            } else if (err.status === 413) {
              setErrorDetail(
                "El servidor rechazó el tamaño del documento (413 INVALID_REQUEST). Reduce el texto para continuar; tu borrador está intacto.",
              );
            } else {
              setErrorDetail(err.detail);
            }
          } else {
            setErrorCode("NETWORK_ERROR");
            setErrorDetail(
              "No fue posible conectar con el analizador Go (/api/v1/parse).",
            );
          }
        });
    }, PARSE_DEBOUNCE_MS);

    return () => {
      window.clearTimeout(timer);
    };
  }, [value, rateLimited, retryToken, parsedForValue]);

  const handleRetryPreview = () => {
    lastParsedTextRef.current = null;
    setParsedForValue(null);
    setRateLimited(false);
    setErrorCode(null);
    setErrorDetail(null);
    setRetryToken((n) => n + 1);
  };

  const handleFormatIDs = async () => {
    if (!value.trim() || readOnly) return;
    setFormatPending(true);
    setFormatNotice(null);
    try {
      const res = await formatMarkdown(value);
      if (res.changed) {
        lastParsedTextRef.current = null;
        setParsedForValue(null);
        setRateLimited(false);
        onChange(res.formatted_markdown);
        setFormatNotice(
          "Encabezados {#clause-id} formateados canónicamente por Go.",
        );
        setRetryToken((n) => n + 1);
      } else {
        setFormatNotice(
          "Los encabezados {#clause-id} ya están formateados canónicamente.",
        );
      }
    } catch (err) {
      if (isApiProblemError(err)) {
        setErrorCode(err.code);
        setErrorDetail(err.detail);
        if (err.status === 429) {
          setRateLimited(true);
        }
      } else {
        setErrorCode("NETWORK_ERROR");
        setErrorDetail("No fue posible formatear con /api/v1/format.");
      }
    } finally {
      setFormatPending(false);
    }
  };

  const termEntries = parsed?.terms
    ? Object.entries(parsed.terms).sort(([a], [b]) => a.localeCompare(b))
    : [];
  const clauses = parsed?.clauses ?? [];
  const danglingRefs = parsed?.dangling_refs ?? [];

  return (
    <div data-testid="markdown-split-editor" className="space-y-3">
      {/* Barra de estado del analizador Go */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-[#C8C0B2] bg-[#F3EFE7] px-3 py-2">
        <div
          className="flex flex-wrap items-center gap-2 text-xs"
          aria-live="polite"
        >
          {parsing ? (
            <Badge variant="info">
              <Loader2 className="h-3 w-3 animate-spin" aria-hidden="true" />
              Analizando en Go…
            </Badge>
          ) : rateLimited ? (
            <Badge variant="warning">
              <AlertTriangle className="h-3 w-3" aria-hidden="true" />
              Límite de tasa alcanzado
            </Badge>
          ) : errorDetail ? (
            <Badge variant="danger">
              <AlertTriangle className="h-3 w-3" aria-hidden="true" />
              {errorCode ? `Error (${errorCode})` : "Error de sintaxis"}
            </Badge>
          ) : parsed ? (
            <Badge variant="success">
              <CheckCircle2 className="h-3 w-3" aria-hidden="true" />
              Válido · {shortHash(parsed.doc_tree_hash, 10)}
            </Badge>
          ) : (
            <Badge variant="neutral">Listo para analizar</Badge>
          )}
          <span className="text-[#545863]">
            Vista previa exclusiva del parser Go (POST /api/v1/parse)
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {rateLimited || errorDetail ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={handleRetryPreview}
              disabled={parsing}
            >
              <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
              Reintentar vista previa
            </Button>
          ) : null}
          {!readOnly ? (
            <Button
              type="button"
              data-testid="editor-format-ids-button"
              variant="outline"
              size="sm"
              onClick={() => void handleFormatIDs()}
              disabled={formatPending || !value.trim()}
            >
              <Wand2 className="h-3.5 w-3.5" aria-hidden="true" />
              {formatPending ? "Formateando…" : "Formatear IDs"}
            </Button>
          ) : null}
        </div>
      </div>

      {formatNotice ? (
        <Alert variant="info" aria-live="polite">
          <AlertDescription>{formatNotice}</AlertDescription>
        </Alert>
      ) : null}

      {errorDetail ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <AlertTitle>
            {errorCode ? `Error de validación (${errorCode})` : "Error de validación"}
          </AlertTitle>
          <AlertDescription>{errorDetail}</AlertDescription>
        </Alert>
      ) : null}

      {/* Selector móvil Editor | Vista previa Go */}
      <div
        role="tablist"
        aria-label="Cambiar entre editor y vista previa"
        className="inline-flex rounded-md border border-[#8F8677] bg-white p-0.5 lg:hidden"
      >
        <button
          type="button"
          role="tab"
          aria-selected={mobileTab === "editor"}
          onClick={() => setMobileTab("editor")}
          className={cn(
            "rounded px-3 py-1 text-xs font-medium",
            mobileTab === "editor"
              ? "bg-[#1E3A5F] text-white"
              : "text-[#545863]",
          )}
        >
          Editor
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={mobileTab === "preview"}
          onClick={() => setMobileTab("preview")}
          className={cn(
            "rounded px-3 py-1 text-xs font-medium",
            mobileTab === "preview"
              ? "bg-[#1E3A5F] text-white"
              : "text-[#545863]",
          )}
        >
          Vista previa Go
        </button>
      </div>

      {/* Vista dividida */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div className={cn(mobileTab === "preview" ? "hidden lg:block" : "block")}>
          <p className="mb-1.5 text-xs font-semibold tracking-wider text-[#545863] uppercase">
            Markdown canónico (CodeMirror 6)
          </p>
          <CodeMirrorEditor
            value={value}
            onChange={onChange}
            language="markdown"
            ariaLabel={ariaLabel}
            readOnly={readOnly}
            minHeight={minHeight}
          />
        </div>

        <section
          data-testid="editor-preview-panel"
          aria-label="Vista previa editorial generada por Go"
          className={cn(
            "rounded-md border border-[#C8C0B2] bg-white p-5",
            mobileTab === "editor" ? "hidden lg:block" : "block",
          )}
          style={{ minHeight }}
        >
          <p className="mb-3 border-b border-[#EFEAE0] pb-2 text-xs font-semibold tracking-wider text-[#545863] uppercase">
            Vista previa Go (solo lectura)
          </p>

          {!parsed ? (
            <p className="text-sm text-[#545863]">
              Escribe o corrige el documento para visualizar el análisis canónico
              del servidor Go.
            </p>
          ) : (
            <div className="space-y-4">
              <header className="border-b border-[#E4DDD0] pb-3">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="info">{parsed.meta.doc_type}</Badge>
                  <span className="font-mono text-xs text-[#545863]">
                    {parsed.meta.doc_key}
                  </span>
                </div>
                <h3 className="mt-1.5 font-serif text-2xl font-semibold text-[#1E2028]">
                  {parsed.meta.title || parsed.meta.doc_key}
                </h3>
              </header>

              {termEntries.length > 0 ? (
                <div className="rounded border border-[#E2DACB] bg-[#FAF8F4] p-3">
                  <p className="mb-2 text-xs font-semibold text-[#545863]">
                    Términos de portada (terms:)
                  </p>
                  <ul className="space-y-1 font-mono text-xs text-[#1E2028]">
                    {termEntries.map(([k, t]) => (
                      <li key={k}>
                        <span className="font-semibold text-[#1E3A5F]">{k}:</span>{" "}
                        {t.canonical_value} {t.canonical_unit}
                        {t.currency ? ` (${t.currency})` : ""}
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}

              {parsed.preamble ? (
                <div className="rounded border border-[#E4DDD0] bg-[#FAF8F4]/70 p-3">
                  <div className="mb-1 flex items-center gap-2">
                    <span className="font-serif text-sm font-semibold text-[#1E2028]">
                      Preámbulo
                    </span>
                    <Badge variant="neutral" className="font-mono text-[10px]">
                      #preambulo
                    </Badge>
                  </div>
                  <p className="clause-prose whitespace-pre-wrap text-sm text-[#1E2028]">
                    {parsed.preamble}
                  </p>
                </div>
              ) : null}

              {danglingRefs.length > 0 ? (
                <Alert variant="warning">
                  <AlertTitle>
                    Referencias colgantes ({danglingRefs.length})
                  </AlertTitle>
                  <AlertDescription>
                    <ul className="list-disc pl-5 font-mono text-xs">
                      {danglingRefs.map((ref, idx) => (
                        <li key={`${ref.from_clause_id}-${ref.target_id}-${idx}`}>
                          #{ref.from_clause_id} → #{ref.target_id} ({ref.code})
                        </li>
                      ))}
                    </ul>
                  </AlertDescription>
                </Alert>
              ) : null}

              <div data-testid="editor-preview-clauses" className="space-y-3">
                {clauses.map((cl) => (
                  <div
                    key={cl.id}
                    className="rounded border border-[#EFEAE0] p-3"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <h4 className="font-serif text-base font-semibold text-[#1E2028]">
                        {cl.raw_heading}
                      </h4>
                      <Badge variant="neutral" className="font-mono text-[10px]">
                        #{cl.id}
                      </Badge>
                    </div>
                    {cl.normalized_body ? (
                      <p className="clause-prose mt-1.5 whitespace-pre-wrap text-sm text-[#1E2028]">
                        {cl.normalized_body}
                      </p>
                    ) : null}
                  </div>
                ))}
              </div>
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
