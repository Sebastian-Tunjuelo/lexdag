import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowRight, Search } from "lucide-react";
import {
  searchClauses,
  type SearchMode,
  type SearchOutput,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { searchModeLabel, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";

interface SearchClausesPageProps {
  orgId: string;
  repoId: string;
  branch: string;
  initialMode: SearchMode;
}

export function SearchClausesPage({
  orgId,
  repoId,
  branch,
  initialMode,
}: SearchClausesPageProps) {
  const navigate = useNavigate();

  // Privacidad: la consulta de texto libre permanece exclusivamente en estado local,
  // nunca en la URL ni en localStorage/sessionStorage.
  const [queryText, setQueryText] = useState("");
  const [validationError, setValidationError] = useState<string | null>(null);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [output, setOutput] = useState<SearchOutput | null>(null);
  const searchReqIdRef = useRef(0);

  // Reinicia resultados y errores al cambiar de organización, repositorio o rama
  // para impedir resultados obsoletos y enlaces profundos hacia el contexto equivocado.
  useEffect(() => {
    searchReqIdRef.current += 1;
    setOutput(null);
    setSearchError(null);
    setValidationError(null);
    setSearching(false);
  }, [orgId, repoId, branch]);

  const handleModeChange = (nextMode: SearchMode) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/search",
      params: { orgId, repoId, branch },
      search: { mode: nextMode },
    });
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = queryText.trim();
    if (trimmed.length < 1 || trimmed.length > 500) {
      setValidationError(
        "Ingresa una consulta de entre 1 y 500 caracteres antes de buscar.",
      );
      return;
    }

    setValidationError(null);
    setSearchError(null);
    setSearching(true);
    const reqId = ++searchReqIdRef.current;
    try {
      const res = await searchClauses(orgId, repoId, {
        query: trimmed,
        branch,
        mode: initialMode,
        limit: 10,
      });
      if (reqId !== searchReqIdRef.current) return;
      setOutput(res);
    } catch (err) {
      if (reqId !== searchReqIdRef.current) return;
      setOutput(null);
      setSearchError(
        isApiProblemError(err)
          ? err.detail
          : "No fue posible ejecutar la búsqueda en el repositorio.",
      );
    } finally {
      if (reqId === searchReqIdRef.current) {
        setSearching(false);
      }
    }
  };

  const results = output?.results ?? [];

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="search"
    >
      <div data-testid="search-clauses-page" className="mb-4">
        <h1 className="font-serif text-3xl font-semibold tracking-tight text-[#1E2028]">
          Búsqueda híbrida de cláusulas
        </h1>
        <p className="mt-1 text-sm text-[#545863]">
          Recupera cláusulas relevantes en{" "}
          <code className="font-mono text-xs text-[#1E2028]">{branch}</code>{" "}
          combinando texto exacto (FTS) y similitud semántica (RRF). Tu consulta
          no se guarda en la URL.
        </p>
      </div>

      <Card className="mb-5">
        <CardContent className="pt-5">
          <form onSubmit={(e) => void handleSubmit(e)} className="space-y-3" noValidate>
            <div className="flex flex-col gap-3 sm:flex-row">
              <div className="flex-1">
                <label
                  htmlFor="rag-search-query"
                  className="mb-1 block text-xs font-medium text-[#545863]"
                >
                  Consulta contractual
                </label>
                <Input
                  id="rag-search-query"
                  data-testid="search-query-input"
                  type="search"
                  value={queryText}
                  onChange={(e) => setQueryText(e.target.value)}
                  placeholder="Ej. plazo de notificación de incidentes de seguridad o límite de responsabilidad"
                  aria-describedby={
                    validationError ? "rag-search-validation" : undefined
                  }
                />
              </div>

              <div className="sm:w-52">
                <label
                  htmlFor="rag-search-mode"
                  className="mb-1 block text-xs font-medium text-[#545863]"
                >
                  Modalidad
                </label>
                <select
                  id="rag-search-mode"
                  value={initialMode}
                  onChange={(e) =>
                    handleModeChange(e.target.value as SearchMode)
                  }
                  className="h-9 w-full rounded-md border border-[#8F8677] bg-white px-3 text-sm text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
                >
                  <option value="hybrid">Híbrida (RRF)</option>
                  <option value="fts">Texto exacto (FTS)</option>
                  <option value="vector">Semántica (Vector)</option>
                </select>
              </div>

              <div className="flex items-end">
                <Button data-testid="search-submit-button" type="submit" disabled={searching} className="w-full sm:w-auto">
                  <Search className="h-4 w-4" aria-hidden="true" />
                  {searching ? "Buscando…" : "Buscar"}
                </Button>
              </div>
            </div>

            {validationError ? (
              <p
                id="rag-search-validation"
                role="alert"
                className="text-xs font-medium text-[#9B2C2C]"
              >
                {validationError}
              </p>
            ) : null}
          </form>
        </CardContent>
      </Card>

      {searchError ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <AlertTitle>No se pudo completar la búsqueda</AlertTitle>
          <AlertDescription>{searchError}</AlertDescription>
        </Alert>
      ) : null}

      {searching ? (
        <div className="space-y-3" aria-busy="true" aria-label="Buscando cláusulas">
          <Skeleton className="h-28 w-full" />
          <Skeleton className="h-28 w-full" />
        </div>
      ) : output ? (
        <section aria-label="Resultados de búsqueda" className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[#545863]">
            <span>
              <strong className="text-[#1E2028]">{output.total}</strong>{" "}
              coincidencia(s) · Modalidad:{" "}
              <strong className="text-[#1E2028]">
                {searchModeLabel(output.mode)}
              </strong>
            </span>
            <span className="font-mono">
              commit: {shortHash(output.commit_hash, 12)}
            </span>
          </div>

          {results.length === 0 ? (
            <Alert variant="neutral">
              <AlertTitle>Sin coincidencias</AlertTitle>
              <AlertDescription>
                No se encontraron cláusulas para tu consulta en la rama{" "}
                <code className="font-mono text-xs">{branch}</code>. Prueba con
                términos más generales o cambia la modalidad a{" "}
                <strong>Híbrida (RRF)</strong>.
              </AlertDescription>
            </Alert>
          ) : (
            <ul data-testid="search-results-list" className="space-y-3">
              {results.map((hit) => (
                <li key={`${hit.doc_key}-${hit.clause_id}-${hit.clause_hash}`}>
                  <Card>
                    <CardHeader className="pb-2">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div>
                          <div className="flex flex-wrap items-center gap-2 text-xs">
                            <span className="font-mono font-semibold text-[#1E3A5F]">
                              {hit.doc_key}
                            </span>
                            <Badge variant="neutral" className="font-mono">
                              #{hit.clause_id}
                            </Badge>
                          </div>
                          <CardTitle className="mt-1 text-lg">
                            {hit.heading || hit.clause_id}
                          </CardTitle>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge variant="info" className="font-mono">
                            Puntaje {hit.score.toFixed(4)}
                          </Badge>
                          {typeof hit.fts_rank === "number" && hit.fts_rank > 0 ? (
                            <Badge variant="neutral" className="font-mono">
                              FTS #{hit.fts_rank}
                            </Badge>
                          ) : null}
                          {typeof hit.vector_rank === "number" &&
                          hit.vector_rank > 0 ? (
                            <Badge variant="neutral" className="font-mono">
                              Vector #{hit.vector_rank}
                            </Badge>
                          ) : null}
                        </div>
                      </div>
                    </CardHeader>

                    <CardContent className="space-y-3">
                      <p className="clause-prose text-sm text-[#1E2028]">
                        {hit.snippet}
                      </p>
                      <div className="flex justify-end">
                        <Button asChild variant="outline" size="sm">
                          <Link
                            to="/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey"
                            params={{
                              orgId,
                              repoId,
                              branch,
                              docKey: hit.doc_key,
                            }}
                            search={{ clause: hit.clause_id, panel: "reader" }}
                          >
                            Abrir en el documento
                            <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                          </Link>
                        </Button>
                      </div>
                    </CardContent>
                  </Card>
                </li>
              ))}
            </ul>
          )}
        </section>
      ) : null}
    </BranchWorkspaceLayout>
  );
}
