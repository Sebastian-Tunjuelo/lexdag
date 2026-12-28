import { CheckCircle2, Clock, RefreshCw, ShieldAlert, XCircle } from "lucide-react";
import type { PRDetail } from "@/lib/api/client";
import { canWriteRole, checkStatusLabel, checkTypeLabel } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

interface PRChecksTabProps {
  pr: PRDetail;
  activeRole?: string;
  retrying: boolean;
  retryError: string | null;
  retrySuccess: string | null;
  onRetryChecks: () => void;
}

function checkVariant(status: string) {
  switch (status) {
    case "passed":
      return "success" as const;
    case "failed":
    case "error":
      return "danger" as const;
    case "pending":
    case "running":
      return "warning" as const;
    default:
      return "neutral" as const;
  }
}

export function PRChecksTab({
  pr,
  activeRole,
  retrying,
  retryError,
  retrySuccess,
  onRetryChecks,
}: PRChecksTabProps) {
  const checks = pr.checks ?? [];
  const canRetry = pr.status === "open" && canWriteRole(activeRole);

  return (
    <div data-testid="pr-checks-tab" className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="font-serif text-lg font-semibold text-[#1E2028]">
            Verificaciones de la propuesta
          </h3>
          <p className="text-xs text-[#545863]">
            Las verificaciones se ejecutan solo bajo demanda explícita; nunca al
            abrir esta vista.
          </p>
        </div>
        {canRetry ? (
          <Button
            data-testid="pr-retry-checks-button"
            variant="outline"
            size="sm"
            onClick={onRetryChecks}
            disabled={retrying}
          >
            <RefreshCw
              className={`h-3.5 w-3.5 ${retrying ? "animate-spin" : ""}`}
              aria-hidden="true"
            />
            {retrying ? "Re-ejecutando…" : "Re-ejecutar verificaciones"}
          </Button>
        ) : null}
      </div>

      {retrySuccess ? (
        <Alert variant="success" aria-live="polite">
          <AlertDescription>{retrySuccess}</AlertDescription>
        </Alert>
      ) : null}

      {retryError ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <AlertTitle>No se pudieron re-ejecutar las verificaciones</AlertTitle>
          <AlertDescription>{retryError}</AlertDescription>
        </Alert>
      ) : null}

      {checks.length === 0 ? (
        <Alert variant="neutral">
          <AlertDescription>
            No hay verificaciones registradas para el par vigente.
          </AlertDescription>
        </Alert>
      ) : (
        <div className="space-y-3">
          {checks.map((ch) => {
            const findings = ch.findings ?? [];
            return (
              <Card key={`${ch.check_type}-${ch.head_commit_hash}-${ch.target_commit_hash}`}>
                <CardHeader className="pb-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <CardTitle className="flex items-center gap-2 text-base">
                      {ch.status === "passed" ? (
                        <CheckCircle2
                          className="h-4 w-4 text-[#1D6B44]"
                          aria-hidden="true"
                        />
                      ) : ch.status === "failed" || ch.status === "error" ? (
                        <XCircle
                          className="h-4 w-4 text-[#9B2C2C]"
                          aria-hidden="true"
                        />
                      ) : (
                        <Clock
                          className="h-4 w-4 text-[#8A5008]"
                          aria-hidden="true"
                        />
                      )}
                      <span>{checkTypeLabel(ch.check_type)}</span>
                    </CardTitle>
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant={checkVariant(ch.status)}>
                        {checkStatusLabel(ch.status)}
                      </Badge>
                      <Badge
                        variant={ch.critical_count > 0 ? "danger" : "neutral"}
                      >
                        {ch.critical_count} crítico(s)
                      </Badge>
                      <Badge
                        variant={ch.warning_count > 0 ? "warning" : "neutral"}
                      >
                        {ch.warning_count} advertencia(s)
                      </Badge>
                    </div>
                  </div>
                </CardHeader>
                <CardContent className="space-y-3">
                  {ch.summary ? (
                    <p className="text-sm text-[#545863]">{ch.summary}</p>
                  ) : null}

                  {findings.length > 0 ? (
                    <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
                      <table className="w-full text-left text-xs">
                        <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] font-semibold text-[#545863]">
                          <tr>
                            <th className="px-3 py-2">Severidad</th>
                            <th className="px-3 py-2">Código</th>
                            <th className="px-3 py-2">Documento</th>
                            <th className="px-3 py-2">Cláusula / Regla</th>
                            <th className="px-3 py-2">Detalle</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[#EFEAE0]">
                          {findings.map((f, idx) => (
                            <tr key={`${f.code}-${idx}`}>
                              <td className="px-3 py-2">
                                <Badge
                                  variant={
                                    f.severity === "critical" ? "danger" : "warning"
                                  }
                                >
                                  <ShieldAlert
                                    className="h-3 w-3"
                                    aria-hidden="true"
                                  />
                                  {f.severity === "critical"
                                    ? "Crítico"
                                    : "Advertencia"}
                                </Badge>
                              </td>
                              <td className="px-3 py-2 font-mono">{f.code}</td>
                              <td className="px-3 py-2 font-mono">
                                {f.doc_key || "—"}
                              </td>
                              <td className="px-3 py-2 font-mono">
                                {f.clause_id || f.rule_id || f.target_id || "—"}
                              </td>
                              <td className="px-3 py-2 text-[#1E2028]">
                                {f.message}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : null}
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}
    </div>
  );
}
