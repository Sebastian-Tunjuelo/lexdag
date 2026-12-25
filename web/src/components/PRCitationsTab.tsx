import { CheckCircle2, Download, FileCheck2, Terminal } from "lucide-react";
import { evidenceDownloadUrl, type PRDetail } from "@/lib/api/client";
import { evidenceKindLabel, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { CopyButton } from "@/components/CopyButton";

interface PRCitationsTabProps {
  orgId: string;
  repoId: string;
  pr: PRDetail;
}

export function PRCitationsTab({ orgId, repoId, pr }: PRCitationsTabProps) {
  const citations = pr.citations ?? [];
  const g1 = pr.gates?.gate1_citations;
  const requiredKeys = g1?.required_target_keys ?? [];
  const coveredKeys = g1?.covered_target_keys ?? [];
  const missingKeys = g1?.missing_target_keys ?? [];

  return (
    <div className="space-y-4">
      {g1 ? (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-lg">
              <FileCheck2 className="h-4 w-4 text-[#1E3A5F]" aria-hidden="true" />
              Cobertura de Compuerta 1 (Citas verificables)
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap gap-3 text-sm">
              <Badge variant={g1.passed ? "success" : "danger"}>
                {g1.passed ? "Compuerta cumplida" : "Faltan citas"}
              </Badge>
              <span className="text-[#545863]">
                Requeridos: <strong>{requiredKeys.length}</strong>
              </span>
              <span className="text-[#165435]">
                Cubiertos: <strong>{coveredKeys.length}</strong>
              </span>
              <span className={missingKeys.length > 0 ? "text-[#7D1F1F]" : "text-[#545863]"}>
                Pendientes: <strong>{missingKeys.length}</strong>
              </span>
            </div>

            {coveredKeys.length > 0 ? (
              <div className="space-y-1.5">
                <h3 className="text-xs font-semibold tracking-wide text-[#165435] uppercase">
                  Cambios cubiertos
                </h3>
                <ul className="flex flex-wrap gap-1.5">
                  {coveredKeys.map((key) => (
                    <li key={key}>
                      <Badge variant="success" className="font-mono text-[11px]">
                        <CheckCircle2 className="h-3 w-3" aria-hidden="true" />
                        {key}
                      </Badge>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            {missingKeys.length > 0 ? (
              <Alert variant="warning">
                <div className="flex items-start gap-2">
                  <Terminal className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                  <div className="space-y-2">
                    <AlertTitle>
                      Cambios sustantivos sin cita ({missingKeys.length})
                    </AlertTitle>
                    <AlertDescription className="space-y-2">
                      <ul className="flex flex-wrap gap-1.5">
                        {missingKeys.map((key) => (
                          <li key={key}>
                            <Badge variant="danger" className="font-mono text-[11px]">
                              {key}
                            </Badge>
                          </li>
                        ))}
                      </ul>
                      <p className="text-xs">
                        Vincula evidencia desde la CLI ejecutando:
                      </p>
                      <pre className="overflow-x-auto rounded-md border border-[#D6B06D] bg-white px-3 py-2 font-mono text-xs text-[#1E2028]">
                        {`lexdag pr citation add ${pr.id} --target "${missingKeys[0]}" --evidence <evidence-id>`}
                      </pre>
                    </AlertDescription>
                  </div>
                </div>
              </Alert>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-lg">
            Citas registradas ({citations.length})
          </CardTitle>
        </CardHeader>
        <CardContent>
          {citations.length === 0 ? (
            <p className="text-sm text-[#545863]">
              Aún no hay citas registradas en esta propuesta de cambio.
            </p>
          ) : (
            <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] text-xs font-semibold text-[#545863]">
                  <tr>
                    <th className="px-3 py-2">Cambio (target_key)</th>
                    <th className="px-3 py-2">Evidencia</th>
                    <th className="px-3 py-2">Tipo</th>
                    <th className="px-3 py-2">SHA-256</th>
                    <th className="px-3 py-2">Nota</th>
                    <th className="px-3 py-2">Descarga</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[#EFEAE0]">
                  {citations.map((cit) => {
                    const downloadable =
                      cit.evidence_kind === "attachment" ||
                      cit.evidence_kind === "external_url";
                    const href = evidenceDownloadUrl(orgId, repoId, cit.evidence_id);
                    return (
                      <tr key={cit.id}>
                        <td className="px-3 py-2.5 font-mono text-xs text-[#1E2028]">
                          {cit.target_key}
                        </td>
                        <td className="px-3 py-2.5 font-medium text-[#1E2028]">
                          {cit.evidence_title}
                        </td>
                        <td className="px-3 py-2.5">
                          <Badge variant="neutral">
                            {evidenceKindLabel(cit.evidence_kind)}
                          </Badge>
                        </td>
                        <td className="px-3 py-2.5">
                          <div className="flex items-center gap-1">
                            <code
                              className="font-mono text-xs text-[#545863]"
                              title={cit.evidence_sha256}
                            >
                              {shortHash(cit.evidence_sha256, 12)}
                            </code>
                            <CopyButton
                              value={cit.evidence_sha256}
                              label={`Copiar SHA-256 de ${cit.evidence_title}`}
                            />
                          </div>
                        </td>
                        <td className="max-w-[240px] px-3 py-2.5 text-xs text-[#545863]">
                          {cit.note || "—"}
                        </td>
                        <td className="px-3 py-2.5">
                          {downloadable ? (
                            <a
                              href={href}
                              download
                              rel="noopener noreferrer"
                              className="inline-flex items-center gap-1 text-xs font-medium text-[#1E3A5F] underline underline-offset-2 hover:text-[#162B47]"
                            >
                              <Download className="h-3.5 w-3.5" aria-hidden="true" />
                              Descargar
                            </a>
                          ) : (
                            <span className="text-xs text-[#545863]">Interna</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
