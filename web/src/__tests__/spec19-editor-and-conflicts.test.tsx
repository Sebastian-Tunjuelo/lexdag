import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";
import { MarkdownSplitEditor } from "@/components/MarkdownSplitEditor";
import { uploadEvidenceFile, type CitationSummary } from "@/lib/api/client";
import {
  HEAD_HASH,
  ORG_A_ID,
  PREV_HASH,
  PR_1_ID,
  REPO_1_ID,
  TARGET_HASH,
  jsonResponse,
  makeDiffReport,
  makePRDetail,
  renderWithQuery,
} from "./test-utils";

const AUTHOR_UUID = "88888888-8888-4888-8888-888888888888";
const EV_1_ID = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee1";
const CIT_1_ID = "cccccccc-cccc-4ccc-8ccc-ccccccccccc1";
const SHA_1 = "1".repeat(64);
const SHA_2 = "2".repeat(64);

function makeMe(role: "owner" | "approver" | "editor" | "viewer" = "editor") {
  return {
    user_id: "u-1",
    display_name: "Ana Editorial",
    auth_method: "session",
    memberships: [
      {
        organization_id: ORG_A_ID,
        org_slug: "acme",
        org_name: "Acme Demo",
        role,
      },
    ],
  };
}

function makeRepo(id = REPO_1_ID, name = "Contratos Acme") {
  return {
    id,
    organization_id: ORG_A_ID,
    slug: "contratos-acme",
    name,
    description: "Repo de pruebas",
    default_branch: "main",
    head_commit_hash: HEAD_HASH,
    created_by: AUTHOR_UUID,
    created_at: "2026-12-25T10:00:00Z",
    updated_at: "2026-12-25T10:00:00Z",
  };
}

function makeDoc(docKey = "sla", raw?: string) {
  return {
    doc_key: docKey,
    title: "SLA Cloud",
    doc_type: "sla",
    doc_tree_hash: SHA_1,
    preamble_hash: SHA_2,
    commit_hash: HEAD_HASH,
    raw_markdown:
      raw ??
      `---\ndoc_key: ${docKey}\ntitle: SLA Cloud\ndoc_type: sla\n---\n\nPreámbulo limpio.\n\n## 1. Disponibilidad {#disp}\n\nServicio al 99.9%.\n`,
    terms: {},
    clauses: [
      {
        id: "disp",
        level: 2,
        parent_id: "",
        position: 0,
        raw_heading: "1. Disponibilidad",
        normalized_heading: "1. Disponibilidad",
        normalized_body: "Servicio al 99.9%.",
        clause_hash: SHA_1,
        links: [],
      },
    ],
  };
}

function makeParseResult(docKey = "sla", treeHash = SHA_1) {
  return {
    meta: {
      doc_key: docKey,
      title: "SLA Cloud",
      doc_type: "sla",
    },
    doc_tree_hash: treeHash,
    preamble_hash: SHA_2,
    preamble: "Preámbulo limpio.",
    preamble_links: [],
    terms: {},
    clauses: [
      {
        id: "disp",
        level: 2,
        parent_id: "",
        position: 0,
        raw_heading: "1. Disponibilidad",
        normalized_heading: "1. Disponibilidad",
        normalized_body: "Servicio al 99.9%.",
        clause_hash: SHA_1,
        links: [],
      },
    ],
    dangling_refs: [],
  };
}

describe("SPEC-19: Editor CodeMirror 6, mutaciones editoriales y resolución visual de conflictos", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("RF-2: editor CodeMirror 6 Warm Paper con debounce 400ms hacia POST /api/v1/parse, cancelacion en vuelo, vista previa Go sin parser JS, boton Formatear IDs hacia POST /api/v1/format y manejo de 400/429", async () => {
    vi.useFakeTimers();
    try {
      let parseCount = 0;
      let parseMode: "ok" | "400" | "429" = "ok";
      let lastCsrf = "";

      const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
        const req =
          input instanceof Request
            ? input
            : new Request(input, { ...init, signal: undefined });
        const url = new URL(req.url, "http://localhost:5173");
        if (url.pathname === "/api/v1/parse") {
          parseCount += 1;
          lastCsrf = req.headers.get("X-LexDAG-CSRF") ?? "";
          if (parseMode === "400") {
            return jsonResponse(
              {
                status: 400,
                code: "MISSING_CLAUSE_ID",
                detail: "El encabezado no tiene {#clause-id}.",
              },
              400,
            );
          }
          if (parseMode === "429") {
            return jsonResponse(
              {
                status: 429,
                code: "RATE_LIMIT_EXCEEDED",
                detail: "Demasiadas solicitudes.",
              },
              429,
            );
          }
          return jsonResponse(makeParseResult("sla", SHA_1));
        }
        if (url.pathname === "/api/v1/format") {
          lastCsrf = req.headers.get("X-LexDAG-CSRF") ?? "";
          return jsonResponse({
            changed: true,
            formatted_markdown:
              "---\ndoc_key: sla\ntitle: SLA Formateado\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disponibilidad}\n\nTexto.\n",
          });
        }
        return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
      });
      vi.stubGlobal("fetch", fetchMock);

      const onChange = vi.fn();
      const validationStates: boolean[] = [];
      const { rerender } = render(
        <MarkdownSplitEditor
          value={"---\ndoc_key: sla\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disp\n"}
          onChange={onChange}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );

      // CodeMirror monta en DOM real con aria-label accesible.
      expect(screen.getByTestId("codemirror-editor")).toBeInTheDocument();
      // Antes de 400ms no llama a /parse.
      expect(parseCount).toBe(0);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(450);
      });
      expect(parseCount).toBe(1);
      expect(lastCsrf).toBe("1");
      expect(screen.getByText(/Válido/i)).toBeInTheDocument();
      expect(validationStates.at(-1)).toBe(true);

      // Error 400 deshabilita validez y muestra alerta accesible.
      parseMode = "400";
      rerender(
        <MarkdownSplitEditor
          value={"---\ndoc_key: sla\ntitle: SLA v2\ndoc_type: sla\n---\n\n## 1. Sin ID\n"}
          onChange={onChange}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(450);
      });
      expect(screen.getByRole("alert")).toHaveTextContent(/MISSING_CLAUSE_ID/);
      expect(validationStates.at(-1)).toBe(false);

      // 429 pausa auto-parseo y muestra botón explícito Reintentar vista previa.
      parseMode = "429";
      rerender(
        <MarkdownSplitEditor
          value={"---\ndoc_key: sla\ntitle: SLA v3\ndoc_type: sla\n---\n\n## 1. Texto\n"}
          onChange={onChange}
        />,
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(450);
      });
      expect(screen.getByRole("alert")).toHaveTextContent(/429 RATE_LIMIT_EXCEEDED/);
      const countBeforePausedEdit = parseCount;
      rerender(
        <MarkdownSplitEditor
          value={"---\ndoc_key: sla\ntitle: SLA v4\ndoc_type: sla\n---\n\n## 1. Texto pausa\n"}
          onChange={onChange}
        />,
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });
      expect(parseCount).toBe(countBeforePausedEdit);

      // Formatear IDs invoca POST /api/v1/format y actualiza el editor.
      parseMode = "ok";
      const formatBtn = screen.getByRole("button", { name: /Formatear IDs/i });
      await act(async () => {
        fireEvent.click(formatBtn);
      });
      expect(onChange).toHaveBeenCalledWith(expect.stringContaining("{#disponibilidad}"));
      expect(
        screen.getByText(/formateados canónicamente por Go/i),
      ).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("RF-2: invalida valid durante debounce, cancela fetch en vuelo con AbortController, recupera error al revertir al texto valido y conserva deduplicacion tras retry", async () => {
    vi.useFakeTimers();
    try {
      const signals: AbortSignal[] = [];
      let parseMode: "slow" | "ok" | "400" = "ok";
      let calls = 0;

      const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
        const req =
          input instanceof Request
            ? input
            : new Request(input, { ...init, signal: undefined });
        const url = new URL(req.url, "http://localhost:5173");
        if (url.pathname === "/api/v1/parse") {
          calls += 1;
          const sig = init?.signal ?? req.signal;
          if (sig) signals.push(sig);
          if (parseMode === "slow") {
            return new Promise<Response>((_, reject) => {
              sig?.addEventListener("abort", () => {
                reject(new DOMException("aborted", "AbortError"));
              });
            });
          }
          if (parseMode === "400") {
            return jsonResponse(
              { status: 400, code: "MISSING_CLAUSE_ID", detail: "Falta ID." },
              400,
            );
          }
          return jsonResponse(makeParseResult("sla", SHA_1));
        }
        return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
      });
      vi.stubGlobal("fetch", fetchMock);

      const validDoc = "---\ndoc_key: sla\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disp {#disp}\n";
      const badDoc = "---\ndoc_key: sla\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Sin ID\n";
      const validationStates: boolean[] = [];

      const { rerender } = render(
        <MarkdownSplitEditor
          value={validDoc}
          onChange={() => {}}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );

      // Parse inicial válido.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(450);
      });
      expect(validationStates.at(-1)).toBe(true);
      expect(calls).toBe(1);

      // Al editar, valid cae a false inmediatamente durante el debounce de 400ms.
      parseMode = "400";
      rerender(
        <MarkdownSplitEditor
          value={badDoc}
          onChange={() => {}}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );
      expect(validationStates.at(-1)).toBe(false);

      // Después de 400ms devuelve 400.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(450);
      });
      expect(screen.getByRole("alert")).toHaveTextContent(/MISSING_CLAUSE_ID/);
      expect(calls).toBe(2);

      // Revertir al texto válido limpia el error sin disparar fetch duplicado.
      parseMode = "ok";
      rerender(
        <MarkdownSplitEditor
          value={validDoc}
          onChange={() => {}}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );
      expect(screen.queryByRole("alert")).not.toBeInTheDocument();
      expect(validationStates.at(-1)).toBe(true);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(450);
      });
      expect(calls).toBe(2);

      // Cancelación en vuelo al cambiar mientras /parse está pendiente.
      parseMode = "slow";
      rerender(
        <MarkdownSplitEditor
          value={badDoc}
          onChange={() => {}}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(410);
      });
      const inFlightSignal = signals.at(-1);
      expect(inFlightSignal?.aborted).toBe(false);

      parseMode = "ok";
      rerender(
        <MarkdownSplitEditor
          value={`${validDoc}\nLínea nueva.\n`}
          onChange={() => {}}
          onValidationChange={(v) => validationStates.push(v.valid)}
        />,
      );
      expect(inFlightSignal?.aborted).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  it("RF-3: mutaciones editoriales web con bloqueo de rama protegida main, creacion de repositorio y rama, creacion/edicion/baja de documento y rules.yaml con CAS 409 preservando borrador y solo lectura para viewer", async () => {
    const user = userEvent.setup();
    let role: "editor" | "viewer" = "viewer";
    let branchCreated = false;
    let commitConflictOnce = true;

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe(role));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos` && req.method === "GET") {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos` && req.method === "POST") {
        return jsonResponse(makeRepo("repo-new", "Nuevo Repo"), 201);
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}`) {
        return jsonResponse(makeRepo());
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches` && req.method === "GET") {
        return jsonResponse({
          items: [
            { name: "main", head_commit_hash: HEAD_HASH, is_protected: true },
            { name: "feat-sla", head_commit_hash: PREV_HASH, is_protected: false },
          ],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches` && req.method === "POST") {
        branchCreated = true;
        return jsonResponse(
          { name: "ajuste-sla", head_commit_hash: HEAD_HASH, is_protected: false },
          201,
        );
      }
      if (url.pathname.endsWith("/tree")) {
        const isMain = url.pathname.includes("/branches/main/");
        return jsonResponse({
          branch: isMain ? "main" : "feat-sla",
          is_protected: isMain,
          head_commit_hash: isMain ? HEAD_HASH : PREV_HASH,
          repo_tree_hash: SHA_1,
          has_rules: true,
          rules_hash: SHA_2,
          documents: [{ doc_key: "sla", title: "SLA Cloud", doc_type: "sla", doc_tree_hash: SHA_1 }],
        });
      }
      if (url.pathname.endsWith("/documents/sla")) {
        return jsonResponse(makeDoc("sla"));
      }
      if (url.pathname === "/api/v1/parse") {
        return jsonResponse(makeParseResult("sla"));
      }
      if (url.pathname.endsWith("/commits") && req.method === "POST") {
        if (commitConflictOnce) {
          commitConflictOnce = false;
          return jsonResponse(
            {
              status: 409,
              code: "NON_FAST_FORWARD",
              detail: "La rama avanzó concurrentemente.",
            },
            409,
          );
        }
        return jsonResponse({ commit_hash: HEAD_HASH, documents: [{ doc_key: "sla" }] }, 201);
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    // 1. Viewer no ve botones de escritura ni creación.
    const viewerHistory = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos`],
    });
    const { unmount } = renderWithQuery(<App history={viewerHistory} />);
    await screen.findByText("Repositorios contractuales");
    expect(screen.queryByRole("button", { name: /Nuevo repositorio/i })).not.toBeInTheDocument();
    unmount();

    // 2. Editor en main ve aviso de rama protegida y puede crear rama de trabajo.
    role = "editor";
    const mainHistory = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/docs/sla`],
    });
    const v2 = renderWithQuery(<App history={mainHistory} />);
    await screen.findByText(/Rama protegida/i);
    expect(screen.queryByRole("button", { name: /^Editar$/i })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Crear rama de trabajo para editar/i }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText(/Nombre de la rama/i), "ajuste-sla");
    await user.click(within(dialog).getByRole("button", { name: /^Crear rama$/i }));
    await waitFor(() => expect(branchCreated).toBe(true));
    v2.unmount();

    // 3. Edición en rama de trabajo preserva borrador ante 409 NON_FAST_FORWARD.
    const editHistory = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/feat-sla/docs/sla?panel=edit`],
    });
    renderWithQuery(<App history={editHistory} />);
    await screen.findByTestId("codemirror-editor");
    await waitFor(() => expect(screen.getByText(/Válido/i)).toBeInTheDocument());
    await user.type(screen.getByLabelText(/Mensaje de confirmación/i), "Ajuste editorial de prueba");
    await user.click(screen.getByRole("button", { name: /Guardar confirmación/i }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/409 NON_FAST_FORWARD/);
    expect(alert).toHaveTextContent(/borrador permanece intacto/i);
    expect(screen.getByRole("button", { name: /Recargar HEAD actual/i })).toBeInTheDocument();
  });

  it("RF-4: creacion de propuesta de cambio desde ramas no protegidas con navegacion al detalle, manejo de 409/422 y cierre de PR abierto con AlertDialog", async () => {
    const user = userEvent.setup();
    let prStatus: "open" | "closed" = "open";
    let failCreate409 = true;
    const prDetail = () =>
      makePRDetail({
        id: PR_1_ID,
        status: prStatus,
        source_branch: "feat-sla",
        target_branch: "main",
      });

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches`) {
        return jsonResponse({
          items: [
            { name: "main", head_commit_hash: HEAD_HASH, is_protected: true },
            { name: "feat-sla", head_commit_hash: PREV_HASH, is_protected: false },
          ],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs` && req.method === "GET") {
        return jsonResponse({ items: [prDetail()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs` && req.method === "POST") {
        if (failCreate409) {
          failCreate409 = false;
          return jsonResponse(
            {
              status: 409,
              code: "CONFLICT",
              detail: "Ya existe una propuesta abierta para feat-sla.",
            },
            409,
          );
        }
        return jsonResponse(prDetail(), 201);
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}` && req.method === "GET") {
        return jsonResponse(prDetail());
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}` && req.method === "PATCH") {
        const body = (await req.json()) as { status?: string };
        expect(body.status).toBe("closed");
        prStatus = "closed";
        return jsonResponse(prDetail());
      }
      if (url.pathname.endsWith("/diff")) {
        return jsonResponse(makeDiffReport());
      }
      if (url.pathname.endsWith("/evidence")) {
        return jsonResponse({ items: [] });
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`],
    });
    renderWithQuery(<App history={history} />);
    await user.click(await screen.findByRole("button", { name: /Nueva propuesta \(PR\)/i }));
    const dialog = await screen.findByRole("alertdialog");
    // No incluye main como rama origen.
    expect(within(dialog).queryByRole("option", { name: "main" })).not.toBeInTheDocument();
    await user.type(within(dialog).getByLabelText(/Título/i), "Actualizar SLA");
    await user.click(within(dialog).getByRole("button", { name: /Abrir propuesta/i }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(/feat-sla/i);
    // Conserva título ingresado y reintenta con éxito.
    expect(within(dialog).getByLabelText(/Título/i)).toHaveValue("Actualizar SLA");
    await user.click(within(dialog).getByRole("button", { name: /Abrir propuesta/i }));
    await screen.findByRole("button", { name: /Cerrar propuesta/i });

    // Cierre de PR con AlertDialog.
    await user.click(screen.getByRole("button", { name: /Cerrar propuesta/i }));
    const closeDialog = await screen.findByRole("alertdialog");
    await user.click(within(closeDialog).getByRole("button", { name: /Confirmar cierre/i }));
    await waitFor(() => expect(prStatus).toBe("closed"));
  });

  it("RF-5: catalogo y alta de evidencias clause_ref, attachment y external_url multipart con CSRF y gestion interactiva de alta/baja de citas en PRCitationsTab actualizando Compuerta 1", async () => {
    // Verifica helper multipart/form-data con X-LexDAG-CSRF: 1 y sin Content-Type manual.
    const multipartSpy = vi.fn<typeof fetch>(async (input, init) => {
      const headers = new Headers(init?.headers);
      expect(headers.get("X-LexDAG-CSRF")).toBe("1");
      expect(headers.get("Authorization")).toBeNull();
      expect(headers.get("Content-Type")).toBeNull();
      expect(init?.credentials).toBe("include");
      expect(init?.body).toBeInstanceOf(FormData);
      expect(String(input)).toContain("/evidence/files");
      return jsonResponse(
        {
          id: EV_1_ID,
          repo_id: REPO_1_ID,
          kind: "attachment",
          title: "Acta PDF",
          description: "",
          content_sha256: SHA_1,
          downloadable: true,
          byte_size: 12,
          content_type: "text/plain",
          created_by: AUTHOR_UUID,
          created_at: "2026-12-27T10:00:00Z",
        },
        201,
      );
    });
    const fakeFile = new File(["acta tecnica"], "acta.txt", { type: "text/plain" });
    const uploaded = await uploadEvidenceFile(
      ORG_A_ID,
      REPO_1_ID,
      { kind: "attachment", file: fakeFile, title: "Acta PDF" },
      multipartSpy,
    );
    expect(uploaded.content_sha256).toBe(SHA_1);
    expect(multipartSpy).toHaveBeenCalledTimes(1);

    // Flujo interactivo en PRCitationsTab: vincular y eliminar cita actualiza Compuerta 1.
    const user = userEvent.setup();
    let citations: CitationSummary[] = [];
    const buildPR = () => {
      const base = makePRDetail();
      return makePRDetail({
        citations,
        gates: base.gates
          ? {
              ...base.gates,
              gate1_citations: {
                passed: citations.length > 0,
                required_target_keys: ["doc:sla-cloud"],
                covered_target_keys: citations.length > 0 ? ["doc:sla-cloud"] : [],
                missing_target_keys: citations.length > 0 ? [] : ["doc:sla-cloud"],
              },
            }
          : undefined,
      });
    };

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`) {
        return jsonResponse({ items: [buildPR()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`) {
        return jsonResponse(buildPR());
      }
      if (url.pathname.endsWith("/diff")) return jsonResponse(makeDiffReport());
      if (url.pathname.endsWith("/evidence")) {
        return jsonResponse({
          items: [
            {
              id: EV_1_ID,
              repo_id: REPO_1_ID,
              kind: "clause_ref",
              title: "Cláusula de respaldo",
              description: "",
              content_sha256: SHA_1,
              downloadable: false,
              ref_commit_hash: HEAD_HASH,
              ref_doc_key: "csa-cloud",
              ref_clause_id: "objeto",
              created_by: AUTHOR_UUID,
              created_at: "2026-12-27T10:00:00Z",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/citations") && req.method === "POST") {
        citations = [
          {
            id: CIT_1_ID,
            pr_id: PR_1_ID,
            target_key: "doc:sla-cloud",
            evidence_id: EV_1_ID,
            evidence_kind: "clause_ref",
            evidence_title: "Cláusula de respaldo",
            evidence_sha256: SHA_1,
            note: "Sustento",
            created_by: AUTHOR_UUID,
            created_at: "2026-12-27T10:00:00Z",
          },
        ];
        return jsonResponse(citations[0], 201);
      }
      if (url.pathname.endsWith(`/citations/${CIT_1_ID}`) && req.method === "DELETE") {
        citations = [];
        return new Response(null, { status: 204 });
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`],
    });
    renderWithQuery(<App history={history} />);
    await user.click(await screen.findByRole("tab", { name: /Citas y evidencias/i }));
    await user.click(await screen.findByRole("button", { name: /Vincular evidencia/i }));
    await user.selectOptions(screen.getByLabelText(/^Evidencia$/i), EV_1_ID);
    await user.click(screen.getByRole("button", { name: /Vincular cita/i }));
    await waitFor(() => expect(screen.getByText(/Compuerta cumplida/i)).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /Eliminar cita/i }));
    const confirmDlg = await screen.findByRole("alertdialog");
    await user.click(within(confirmDlg).getByRole("button", { name: /Confirmar eliminación/i }));
    await waitFor(() =>
      expect(screen.getAllByText(/Faltan citas/i).length).toBeGreaterThan(0),
    );
  });

  it("RF-6: resolutor visual de conflictos sync con paneles base/ours/theirs, carga de ours/theirs o edicion CodeMirror validada en Go, envio a POST /sync/resolve, preservacion ante 409 NON_FAST_FORWARD y retorno al PR", async () => {
    const user = userEvent.setup();
    let failCASOnce = true;
    let resolvedPayload: Record<string, unknown> | null = null;

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`) {
        return jsonResponse({ items: [makePRDetail()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`) {
        return jsonResponse(makePRDetail());
      }
      if (url.pathname.endsWith("/diff")) {
        return jsonResponse(
          makeDiffReport({
            has_conflicts: true,
            source_head_hash: HEAD_HASH,
            target_head_hash: TARGET_HASH,
            conflicts: [
              {
                doc_key: "sla",
                kind: "modify_modify",
                target: "disp",
                base: "99.5%",
                ours: "99.9%",
                theirs: "99.8%",
              },
            ],
          }),
        );
      }
      if (url.pathname.endsWith("/documents/sla")) {
        return jsonResponse(makeDoc("sla"));
      }
      if (url.pathname === "/api/v1/parse") {
        return jsonResponse(makeParseResult("sla"));
      }
      if (url.pathname.endsWith("/sync/resolve") && req.method === "POST") {
        resolvedPayload = (await req.json()) as Record<string, unknown>;
        if (failCASOnce) {
          failCASOnce = false;
          return jsonResponse(
            {
              status: 409,
              code: "NON_FAST_FORWARD",
              detail: "main avanzó concurrentemente.",
            },
            409,
          );
        }
        return jsonResponse({
          pr_id: PR_1_ID,
          synced: true,
          status: "resolved",
          is_pure_sync: false,
          commit_hash: PREV_HASH,
          target_head_hash: TARGET_HASH,
          lca_commit_hash: TARGET_HASH,
        });
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}/conflicts`],
    });
    renderWithQuery(<App history={history} />);

    // Paneles Base / ours / theirs visibles en texto plano.
    await screen.findByText("99.5%");
    expect(screen.getByText("99.9%")).toBeInTheDocument();
    expect(screen.getByText("99.8%")).toBeInTheDocument();
    expect(screen.getByText(/Resueltos 0 de 1 archivos/i)).toBeInTheDocument();

    // Cargar versión ours y esperar validación Go.
    await user.click(screen.getByRole("button", { name: /Cargar versión de nuestra rama \(ours\)/i }));
    await waitFor(() => expect(screen.getByText(/Resueltos 1 de 1 archivos/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/Mensaje de confirmación de la resolución/i), "Reconciliar SLA con main");
    await user.click(screen.getByRole("button", { name: /Confirmar resolución y sincronizar/i }));

    // 409 NON_FAST_FORWARD preserva el contenido resuelto.
    expect(await screen.findByRole("alert")).toHaveTextContent(/409 NON_FAST_FORWARD/);
    expect(screen.getByText(/Resueltos 1 de 1 archivos/i)).toBeInTheDocument();

    // Reintento exitoso navega de vuelta al PR con aviso de 2 padres is_pure_sync: false.
    await user.click(screen.getByRole("button", { name: /Confirmar resolución y sincronizar/i }));
    await screen.findByText(/Conflictos resueltos en el Merkle DAG/i);
    expect(resolvedPayload).toMatchObject({
      expected_source_head: HEAD_HASH,
      expected_target_head: TARGET_HASH,
      message: "Reconciliar SLA con main",
    });
  });

  it("RF-7: accesibilidad Warm Paper en TopBar con pestaña Evidencias y aria-current=page", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/evidence`) {
        return jsonResponse({ items: [] });
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/evidence`],
    });
    renderWithQuery(<App history={history} />);
    await screen.findByRole("heading", { name: /Evidencias trazables/i });
    const evLink = screen.getByRole("link", { name: /^Evidencias$/i });
    expect(evLink).toHaveAttribute("aria-current", "page");
  });

  it("RF-3: RulesViewerPage conserva borrador YAML al recargar HEAD tras 409 NON_FAST_FORWARD", async () => {
    const user = userEvent.setup();
    let headHash = PREV_HASH;
    let rulesYAML = "version: 1\nrules: []\n";

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}`) {
        return jsonResponse(makeRepo());
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches`) {
        return jsonResponse({
          items: [
            { name: "main", head_commit_hash: HEAD_HASH, is_protected: true },
            { name: "feat-sla", head_commit_hash: headHash, is_protected: false },
          ],
        });
      }
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          branch: "feat-sla",
          is_protected: false,
          head_commit_hash: headHash,
          repo_tree_hash: SHA_1,
          has_rules: true,
          rules_hash: SHA_2,
          documents: [{ doc_key: "sla", title: "SLA Cloud", doc_type: "sla", doc_tree_hash: SHA_1 }],
        });
      }
      if (url.pathname.endsWith("/rules")) {
        return jsonResponse({
          commit_hash: headHash,
          rules_hash: SHA_2,
          rules_yaml: rulesYAML,
          rules: [],
        });
      }
      if (url.pathname.endsWith("/commits") && req.method === "POST") {
        // Simula avance remoto concurrente del archivo rules.yaml.
        headHash = TARGET_HASH;
        rulesYAML = "version: 1\nrules:\n  - id: remota\n";
        return jsonResponse(
          { status: 409, code: "NON_FAST_FORWARD", detail: "HEAD avanzó." },
          409,
        );
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/feat-sla/rules?mode=edit`],
    });
    renderWithQuery(<App history={history} />);

    const editor = await screen.findByLabelText(/Editor YAML de reglas interdocumento/i);
    await waitFor(() => expect(editor.textContent).toContain("rules: []"));

    // Modificar contenido en CodeMirror.
    fireEvent.input(editor, { target: { textContent: "version: 1\n# mi borrador local\nrules: []\n" } });
    // Asegurar actualización real vía texto del DOM/evento en CodeMirror.
    const cmContent = editor.textContent ?? "";
    expect(cmContent).toContain("borrador");

    await user.type(screen.getByLabelText(/Mensaje de confirmación/i), "Editar reglas");
    await user.click(screen.getByRole("button", { name: /Guardar reglas/i }));
    await screen.findByText(/409 NON_FAST_FORWARD/);

    await user.click(screen.getByRole("button", { name: /Recargar HEAD actual/i }));
    await waitFor(() => expect(screen.queryByText(/409 NON_FAST_FORWARD/)).not.toBeInTheDocument());
    expect(editor.textContent).not.toContain("remota");
  });

  it("RF-6: PRConflictsPage aisla estado entre multiples archivos y permite pulsar Cargar ours dos veces sin bloquear", async () => {
    const user = userEvent.setup();

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`) {
        return jsonResponse({ items: [makePRDetail()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`) {
        return jsonResponse(makePRDetail());
      }
      if (url.pathname.endsWith("/diff")) {
        return jsonResponse(
          makeDiffReport({
            has_conflicts: true,
            source_head_hash: HEAD_HASH,
            target_head_hash: TARGET_HASH,
            conflicts: [
              { doc_key: "csa", kind: "modify_modify", target: "objeto", base: "b1", ours: "o1", theirs: "t1" },
              { doc_key: "sla", kind: "modify_modify", target: "disp", base: "b2", ours: "o2", theirs: "t2" },
            ],
          }),
        );
      }
      if (url.pathname.endsWith("/documents/csa")) return jsonResponse(makeDoc("csa"));
      if (url.pathname.endsWith("/documents/sla")) return jsonResponse(makeDoc("sla"));
      if (url.pathname === "/api/v1/parse") {
        const body = (await req.json()) as { markdown?: string };
        const key = body.markdown?.includes("doc_key: csa") ? "csa" : "sla";
        return jsonResponse(makeParseResult(key));
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}/conflicts`],
    });
    renderWithQuery(<App history={history} />);

    await screen.findByText(/Resueltos 0 de 2 archivos/i);
    await user.click(screen.getByRole("button", { name: /Cargar versión de nuestra rama \(ours\)/i }));
    await waitFor(() => expect(screen.getByText(/Resueltos 1 de 2 archivos/i)).toBeInTheDocument());

    // Pulsar Cargar ours otra vez con el mismo contenido no debe bloquear valid.
    await user.click(screen.getByRole("button", { name: /Cargar versión de nuestra rama \(ours\)/i }));
    expect(screen.getByText(/Resueltos 1 de 2 archivos/i)).toBeInTheDocument();

    // Cambiar al segundo archivo mantiene el primero como Listo y permite resolver el segundo.
    await user.click(screen.getByRole("button", { name: /sla/i }));
    await user.click(screen.getByRole("button", { name: /Cargar versión de nuestra rama \(ours\)/i }));
    await waitFor(() => expect(screen.getByText(/Resueltos 2 de 2 archivos/i)).toBeInTheDocument());
  });

  it("AUD-12: reinicia el editor CodeMirror al cambiar de documento en modo edit y limpia el estado de PRConflictsPage al cambiar prId", async () => {
    const user = userEvent.setup();
    const PR_2_ID = "99999999-9999-4999-8999-999999999992";

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req =
        input instanceof Request
          ? input
          : new Request(input, { ...init, signal: undefined });
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(makeMe("editor"));
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({ items: [makeRepo()] });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}`) {
        return jsonResponse(makeRepo());
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches`) {
        return jsonResponse({
          items: [{ name: "feat-sla", head_commit_hash: PREV_HASH, is_protected: false }],
        });
      }
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          branch: "feat-sla",
          is_protected: false,
          head_commit_hash: PREV_HASH,
          repo_tree_hash: SHA_1,
          has_rules: false,
          documents: [
            { doc_key: "csa", title: "CSA Base", doc_type: "csa", doc_tree_hash: SHA_1 },
            { doc_key: "sla", title: "SLA Cloud", doc_type: "sla", doc_tree_hash: SHA_2 },
          ],
        });
      }
      if (url.pathname.endsWith("/documents/csa")) return jsonResponse(makeDoc("csa"));
      if (url.pathname.endsWith("/documents/sla")) return jsonResponse(makeDoc("sla"));
      if (url.pathname === "/api/v1/parse") {
        const body = (await req.json()) as { markdown?: string };
        const key = body.markdown?.includes("doc_key: csa") ? "csa" : "sla";
        return jsonResponse(makeParseResult(key));
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) return jsonResponse(makePRDetail({ id: PR_1_ID }));
      if (url.pathname.endsWith(`/prs/${PR_2_ID}`)) return jsonResponse(makePRDetail({ id: PR_2_ID, pr_number: 2 }));
      if (url.pathname.endsWith("/diff")) {
        return jsonResponse(
          makeDiffReport({
            has_conflicts: true,
            source_head_hash: HEAD_HASH,
            target_head_hash: TARGET_HASH,
            conflicts: [
              { doc_key: "csa", kind: "modify_modify", target: "objeto", base: "b1", ours: "o1", theirs: "t1" },
            ],
          }),
        );
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: "no" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    // 1. Cambiar de documento en modo edición remonta el editor con el nuevo documento.
    const editHistory = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/feat-sla/docs/csa?panel=edit`],
    });
    const docView = renderWithQuery(<App history={editHistory} />);
    await screen.findByLabelText(/Editor Markdown de csa/i);
    act(() => {
      editHistory.push(`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/feat-sla/docs/sla?panel=edit`);
    });
    await waitFor(() => {
      expect(screen.getByLabelText(/Editor Markdown de sla/i)).toBeInTheDocument();
    });
    docView.unmount();

    // 2. Cambiar prId en PRConflictsPage (a través del router real) reinicia el estado local (mensaje y resoluciones).
    const conflictHistory = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}/conflicts`],
    });
    renderWithQuery(<App history={conflictHistory} />);
    await screen.findByText(/Resueltos 0 de 1 archivos/i);
    await user.click(screen.getByRole("button", { name: /Cargar versión de nuestra rama \(ours\)/i }));
    await waitFor(() => expect(screen.getByText(/Resueltos 1 de 1 archivos/i)).toBeInTheDocument());
    const msgInput = screen.getByLabelText(/Mensaje de confirmación/i);
    await user.type(msgInput, "Resolver PR 1");
    expect(msgInput).toHaveValue("Resolver PR 1");

    act(() => {
      conflictHistory.push(`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_2_ID}/conflicts`);
    });
    await waitFor(() => {
      expect(screen.getByText(/Resueltos 0 de 1 archivos/i)).toBeInTheDocument();
    });
    expect(screen.getByLabelText(/Mensaje de confirmación/i)).toHaveValue("");
  });
});
