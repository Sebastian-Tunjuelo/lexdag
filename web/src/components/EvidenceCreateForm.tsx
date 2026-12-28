import { useState, type FormEvent } from "react";
import { CheckCircle2, Upload } from "lucide-react";
import {
  createClauseRefEvidence,
  uploadEvidenceFile,
  type EvidenceKind,
  type EvidenceSummary,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { CopyButton } from "@/components/CopyButton";

interface EvidenceCreateFormProps {
  orgId: string;
  repoId: string;
  defaultCommitHash?: string;
  onCreated?: (ev: EvidenceSummary) => void;
}

export function EvidenceCreateForm({
  orgId,
  repoId,
  defaultCommitHash = "",
  onCreated,
}: EvidenceCreateFormProps) {
  const [kind, setKind] = useState<EvidenceKind>("clause_ref");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");

  // clause_ref
  const [refCommitHash, setRefCommitHash] = useState(defaultCommitHash);
  const [refDocKey, setRefDocKey] = useState("");
  const [refClauseId, setRefClauseId] = useState("");

  // attachment / external_url
  const [sourceURL, setSourceURL] = useState("");
  const [file, setFile] = useState<File | null>(null);

  const [validationError, setValidationError] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [created, setCreated] = useState<EvidenceSummary | null>(null);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setValidationError(null);
    setSubmitError(null);
    setCreated(null);

    if (!title.trim()) {
      setValidationError("Ingresa un título descriptivo para la evidencia.");
      return;
    }

    if (kind === "clause_ref") {
      if (!refCommitHash.trim() || !refDocKey.trim() || !refClauseId.trim()) {
        setValidationError(
          "Completa ref_commit_hash, ref_doc_key y ref_clause_id.",
        );
        return;
      }
    } else {
      if (!file) {
        setValidationError("Selecciona un archivo para respaldar la evidencia.");
        return;
      }
      if (kind === "external_url" && !sourceURL.trim()) {
        setValidationError("Ingresa la URL externa de origen (source_url).");
        return;
      }
    }

    setSubmitting(true);
    try {
      let ev: EvidenceSummary;
      if (kind === "clause_ref") {
        ev = await createClauseRefEvidence(orgId, repoId, {
          title,
          description,
          ref_commit_hash: refCommitHash,
          ref_doc_key: refDocKey,
          ref_clause_id: refClauseId,
        });
      } else {
        ev = await uploadEvidenceFile(orgId, repoId, {
          kind,
          file: file as File,
          title,
          description,
          source_url: kind === "external_url" ? sourceURL : undefined,
        });
      }
      setCreated(ev);
      setTitle("");
      setDescription("");
      setRefDocKey("");
      setRefClauseId("");
      setSourceURL("");
      setFile(null);
      onCreated?.(ev);
    } catch (err) {
      if (isApiProblemError(err)) {
        if (err.status === 413) {
          setSubmitError(
            `El archivo excede el tamaño máximo permitido (413 INVALID_REQUEST): ${err.detail}`,
          );
        } else {
          setSubmitError(err.detail);
        }
      } else {
        setSubmitError("No fue posible registrar la evidencia.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="space-y-4">
      <Tabs
        value={kind}
        onValueChange={(v) => {
          setKind(v as EvidenceKind);
          setValidationError(null);
          setSubmitError(null);
        }}
      >
        <TabsList data-testid="evidence-kind-select">
          <TabsTrigger data-testid="evidence-kind-clause-ref" value="clause_ref">Cláusula interna</TabsTrigger>
          <TabsTrigger data-testid="evidence-kind-attachment" value="attachment">Adjunto</TabsTrigger>
          <TabsTrigger data-testid="evidence-kind-external-url" value="external_url">URL externa</TabsTrigger>
        </TabsList>

        <form data-testid="evidence-create-form" onSubmit={(e) => void handleSubmit(e)} className="mt-4 space-y-4">
          {submitError ? (
            <Alert variant="danger" role="alert" aria-live="assertive">
              <AlertTitle>No se pudo registrar la evidencia</AlertTitle>
              <AlertDescription>{submitError}</AlertDescription>
            </Alert>
          ) : null}

          {created ? (
            <Alert variant="success" aria-live="polite">
              <CheckCircle2 className="h-4 w-4" aria-hidden="true" />
              <AlertTitle>Evidencia registrada</AlertTitle>
              <AlertDescription className="flex flex-wrap items-center gap-2 text-xs">
                <span>{created.title}</span>
                <code className="font-mono">{created.content_sha256}</code>
                <CopyButton
                  value={created.content_sha256}
                  label="Copiar content_sha256"
                  className="h-6 w-6"
                />
              </AlertDescription>
            </Alert>
          ) : null}

          <div className="grid gap-3 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="ev-title">Título</FieldLabel>
              <Input
                id="ev-title"
                data-testid="evidence-title-input"
                placeholder="Ejemplo: Acta de aprobación técnica"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                maxLength={200}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="ev-desc">
                Descripción (opcional, sin PII)
              </FieldLabel>
              <Textarea
                id="ev-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                rows={1}
                className="min-h-[36px]"
              />
            </Field>
          </div>

          <TabsContent value="clause_ref" className="mt-0 space-y-3">
            <div className="grid gap-3 sm:grid-cols-3">
              <Field>
                <FieldLabel htmlFor="ev-ref-commit">
                  Commit hash (64 hex)
                </FieldLabel>
                <Input
                  id="ev-ref-commit"
                  placeholder="Hash SHA-256 inmutable"
                  value={refCommitHash}
                  onChange={(e) => setRefCommitHash(e.target.value)}
                  className="font-mono text-xs"
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="ev-ref-dockey">doc_key</FieldLabel>
                <Input
                  id="ev-ref-dockey"
                  placeholder="csa-cloud"
                  value={refDocKey}
                  onChange={(e) => setRefDocKey(e.target.value)}
                  className="font-mono text-xs"
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="ev-ref-clause">clause_id</FieldLabel>
                <Input
                  id="ev-ref-clause"
                  placeholder="objeto"
                  value={refClauseId}
                  onChange={(e) => setRefClauseId(e.target.value)}
                  className="font-mono text-xs"
                />
              </Field>
            </div>
          </TabsContent>

          <TabsContent value="attachment" className="mt-0 space-y-3">
            <Field>
              <FieldLabel htmlFor="ev-file-attachment">
                Archivo adjunto (el servidor calcula SHA-256)
              </FieldLabel>
              <Input
                id="ev-file-attachment"
                data-testid="evidence-file-input"
                type="file"
                onChange={(e) => setFile(e.target.files?.[0] ?? null)}
              />
            </Field>
          </TabsContent>

          <TabsContent value="external_url" className="mt-0 space-y-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="ev-source-url">URL externa</FieldLabel>
                <Input
                  id="ev-source-url"
                  type="url"
                  placeholder="https://normativa.ejemplo.org/documento"
                  value={sourceURL}
                  onChange={(e) => setSourceURL(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="ev-file-snapshot">
                  Copia de respaldo (archivo)
                </FieldLabel>
                <Input
                  id="ev-file-snapshot"
                  type="file"
                  onChange={(e) => setFile(e.target.files?.[0] ?? null)}
                />
              </Field>
            </div>
          </TabsContent>

          {validationError ? <FieldError>{validationError}</FieldError> : null}

          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-[#545863]">
              No subas datos personales (PII) en títulos, descripciones ni
              archivos.
            </p>
            <Button data-testid="evidence-submit-button" type="submit" size="sm" disabled={submitting}>
              <Upload className="h-3.5 w-3.5" aria-hidden="true" />
              {submitting ? "Registrando…" : "Registrar evidencia"}
            </Button>
          </div>
        </form>
      </Tabs>
    </div>
  );
}
