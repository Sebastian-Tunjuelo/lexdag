import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { Scale } from "lucide-react";
import { getBranchRules } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";
import { CopyButton } from "@/components/CopyButton";

interface RulesViewerPageProps {
  orgId: string;
  repoId: string;
  branch: string;
}

export function RulesViewerPage({
  orgId,
  repoId,
  branch,
}: RulesViewerPageProps) {
  const rulesQuery = useQuery({
    queryKey: ["branch-rules", orgId, repoId, branch],
    queryFn: () => getBranchRules(orgId, repoId, branch),
  });

  const data = rulesQuery.data;
  const rules = data?.rules ?? [];

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="rules"
    >
      <Card>
        <CardHeader className="border-b border-[#EFEAE0]">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2 text-2xl">
                <Scale className="h-5 w-5 text-[#1E3A5F]" aria-hidden="true" />
                Reglas interdocumento (.lexdag/rules.yaml)
              </CardTitle>
              <CardDescription className="mt-1">
                Invariantes determinísticas entre términos de portada vigentes en{" "}
                <code className="font-mono text-xs text-[#1E2028]">{branch}</code>.
              </CardDescription>
            </div>
            {data ? (
              <div className="flex items-center gap-1.5 rounded-md border border-[#C8C0B2] bg-[#F3EFE7] px-2.5 py-1 font-mono text-xs text-[#1E2028]">
                <span>rules_hash: {shortHash(data.rules_hash, 12)}</span>
                <CopyButton
                  value={data.rules_hash}
                  label="Copiar rules_hash"
                  className="h-6 w-6"
                />
              </div>
            ) : null}
          </div>
        </CardHeader>

        <CardContent className="pt-5 space-y-5">
          {rulesQuery.isLoading ? (
            <div className="space-y-3" aria-busy="true" aria-label="Cargando reglas">
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-24 w-full" />
            </div>
          ) : rulesQuery.isError ? (
            isApiProblemError(rulesQuery.error) && rulesQuery.error.status === 404 ? (
              <Alert variant="neutral">
                <AlertTitle>Sin reglas definidas en esta rama</AlertTitle>
                <AlertDescription className="space-y-3">
                  <p>
                    La rama{" "}
                    <code className="font-mono text-xs">{branch}</code> no
                    define un archivo{" "}
                    <code className="font-mono text-xs">.lexdag/rules.yaml</code>.
                  </p>
                  <Button asChild variant="outline" size="sm">
                    <Link
                      to="/orgs/$orgId/repos/$repoId/branches/$branch/docs"
                      params={{ orgId, repoId, branch }}
                    >
                      Volver al árbol documental
                    </Link>
                  </Button>
                </AlertDescription>
              </Alert>
            ) : (
              <Alert variant="danger" role="alert" aria-live="assertive">
                <AlertTitle>Error al cargar reglas</AlertTitle>
                <AlertDescription>
                  {isApiProblemError(rulesQuery.error)
                    ? rulesQuery.error.detail
                    : "No fue posible consultar .lexdag/rules.yaml."}
                </AlertDescription>
              </Alert>
            )
          ) : !data ? null : (
            <>
              {rules.length === 0 ? (
                <Alert variant="neutral">
                  <AlertDescription>
                    El archivo de reglas existe pero no declara invariantes activas.
                  </AlertDescription>
                </Alert>
              ) : (
                <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] font-semibold text-[#545863]">
                      <tr>
                        <th className="px-3 py-2.5">ID</th>
                        <th className="px-3 py-2.5">Izquierda</th>
                        <th className="px-3 py-2.5">Operador</th>
                        <th className="px-3 py-2.5">Derecha</th>
                        <th className="px-3 py-2.5">Mensaje</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[#EFEAE0]">
                      {rules.map((rule) => (
                        <tr key={rule.id} className="align-top">
                          <td className="px-3 py-2.5 font-mono font-medium text-[#1E3A5F]">
                            {rule.id}
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[#1E2028]">
                            {rule.left.doc_key} · {rule.left.term}
                          </td>
                          <td className="px-3 py-2.5">
                            <Badge variant="info" className="font-mono">
                              {rule.op}
                            </Badge>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[#1E2028]">
                            {rule.right.doc_key} · {rule.right.term}
                          </td>
                          <td className="px-3 py-2.5 text-[#1E2028]">
                            {rule.message}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}

              <details className="rounded-md border border-[#C8C0B2] bg-[#FAF8F4]">
                <summary className="cursor-pointer px-4 py-2.5 text-sm font-medium text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]">
                  Ver YAML original (solo lectura)
                </summary>
                <pre className="overflow-x-auto border-t border-[#C8C0B2] bg-white p-4 font-mono text-xs leading-relaxed text-[#1E2028]">
                  {data.rules_yaml}
                </pre>
              </details>
            </>
          )}
        </CardContent>
      </Card>
    </BranchWorkspaceLayout>
  );
}
