import { test, expect, type Page } from "@playwright/test";

const SEED_PASSWORD = process.env.LEXDAG_SEED_PASSWORD ?? "LexdagDemo2026!";
const EDITOR_EMAIL = "editor@demo.lexdag.local";
const APPROVER_EMAIL = "approver@demo.lexdag.local";

async function loginAs(page: Page, email: string, password: string) {
  await page.goto("/");
  await expect(page.getByTestId("login-form")).toBeVisible();
  await page.getByTestId("login-email-input").fill(email);
  await page.getByTestId("login-password-input").fill(password);
  await page.getByTestId("login-submit-button").click();
  await expect(page.getByTestId("top-bar")).toBeVisible();
}

async function logout(page: Page) {
  await page.getByTestId("logout-button").click();
  await expect(page.getByTestId("login-form")).toBeVisible();
}

async function replaceMonitoringClauseInEditor(page: Page, replacement: string) {
  const cmContent = page
    .getByTestId("codemirror-editor")
    .getByRole("textbox");
  await cmContent.click();
  await page.keyboard.press("Control+f");
  const searchInput = page.locator(".cm-search input[name='search']");
  await expect(searchInput).toBeVisible();
  await searchInput.fill("A solicitud del Cliente, el Proveedor entregará reportes");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Escape");
  await page.keyboard.press("End");
  await page.keyboard.type(` ${replacement}`);
}

test.describe.serial("SPEC-20: Suite E2E real v1.0", () => {
  const runId = Date.now().toString(36);
  const workBranch = `rama-e2e-${runId}`;
  const conflictBranch = `rama-conflicto-${runId}`;
  const prTitle = `PR E2E SLA ${runId}`;
  const conflictPRTitle = `PR Conflicto SLA ${runId}`;
  const evidenceTitle = `Evidencia E2E ${runId}`;

  test("Escenario 1: lectura editorial Warm Paper, Grafo Merkle DAG y verificacion Ed25519", async ({
    page,
  }) => {
    await loginAs(page, EDITOR_EMAIL, SEED_PASSWORD);

    // Verifica lectura editorial del documento canónico y términos tipados.
    await expect(page.getByTestId("document-viewer-page")).toBeVisible();
    await expect(page.getByTestId("doc-reader-panel")).toBeVisible();
    await expect(page.getByTestId("doc-clauses-list")).toBeVisible();

    // Selecciona sla-cloud para validar la tabla terms:.
    await page.getByTestId("sidebar-doc-list").getByText("sla-cloud").click();
    await expect(page.getByTestId("doc-terms-table")).toBeVisible();

    // Navega al Grafo Merkle DAG y verifica C0, main y propuesta-sla-2026 en el lienzo.
    await page.getByTestId("nav-graph").click();
    await expect(page.getByTestId("dag-graph-page")).toBeVisible();
    const canvas = page.getByTestId("dag-graph-canvas");
    await expect(canvas).toBeVisible();
    await expect(canvas.getByText("Génesis C0").first()).toBeVisible();
    await expect(canvas.getByText("main", { exact: true }).first()).toBeVisible();
    await expect(canvas.getByText("propuesta-sla-2026", { exact: true }).first()).toBeVisible();

    // Verifica firma Ed25519 bajo demanda en el nodo activo.
    await page.getByTestId("verify-commit-button").click();
    await expect(page.getByTestId("verify-result")).toContainText("Válida");
  });

  test("Escenario 2: bloqueo en main, autoria CodeMirror 6 con Go parse/format y evidencia multipart", async ({
    page,
  }) => {
    await loginAs(page, EDITOR_EMAIL, SEED_PASSWORD);

    // Selecciona sla-cloud en main y verifica bloqueo de edición directa.
    await page.getByTestId("sidebar-doc-list").getByText("sla-cloud").click();
    await expect(page.getByTestId("doc-create-branch-button")).toBeVisible();
    await expect(page.getByTestId("doc-edit-tab")).toHaveCount(0);

    // Crea rama de trabajo desde main -> abre directamente panel=edit en sla-cloud.
    await page.getByTestId("doc-create-branch-button").click();
    await expect(page.getByTestId("create-branch-dialog")).toBeVisible();
    await page.getByTestId("create-branch-name-input").fill(workBranch);
    await page.getByTestId("create-branch-submit").click();

    await expect(page.getByTestId("markdown-split-editor")).toBeVisible();
    await expect(page.getByTestId("editor-preview-panel")).toBeVisible();
    await expect(page.getByText(/Válido/)).toBeVisible();

    // Formatear IDs vía POST /api/v1/format.
    await page.getByTestId("editor-format-ids-button").click();
    await expect(
      page.getByText(/encabezados \{#clause-id\}/i),
    ).toBeVisible();

    // Modifica la cláusula #monitoreo y confirma el commit en workBranch.
    await replaceMonitoringClauseInEditor(
      page,
      `Actualización E2E ${runId} con métricas trimestrales.`,
    );
    await expect(page.getByTestId("doc-commit-submit")).toBeEnabled();
    await page
      .getByTestId("doc-commit-message-input")
      .fill(`Ajuste monitoreo E2E ${runId}`);
    await page.getByTestId("doc-commit-submit").click();
    await expect(page.getByTestId("doc-reader-panel")).toBeVisible();
    await expect(page.getByText(`Actualización E2E ${runId}`)).toBeVisible();

    // Crea segunda rama conflictiva desde el mismo ancestro main (para Escenario 4).
    await page.getByTestId("sidebar-branch-selector").selectOption("main");
    await expect(page.getByTestId("doc-create-branch-button")).toBeVisible();
    await page.getByTestId("doc-create-branch-button").click();
    await page.getByTestId("create-branch-name-input").fill(conflictBranch);
    await page.getByTestId("create-branch-submit").click();
    await expect(page.getByTestId("markdown-split-editor")).toBeVisible();
    await expect(page.getByText(/Válido/)).toBeVisible();
    await replaceMonitoringClauseInEditor(
      page,
      `Cambio concurrente conflicto ${runId} con reportes semanales.`,
    );
    await expect(page.getByTestId("doc-commit-submit")).toBeEnabled();
    await page
      .getByTestId("doc-commit-message-input")
      .fill(`Ajuste conflictivo monitoreo ${runId}`);
    await page.getByTestId("doc-commit-submit").click();
    await expect(page.getByTestId("doc-reader-panel")).toBeVisible();

    // Sube una evidencia attachment (multipart + CSRF) en /evidence.
    await page.getByTestId("nav-evidence").click();
    await expect(page.getByTestId("evidence-page")).toBeVisible();
    await page.getByTestId("evidence-kind-attachment").click();
    await page.getByTestId("evidence-title-input").fill(evidenceTitle);
    await page.getByTestId("evidence-file-input").setInputFiles({
      name: `evidencia-e2e-${runId}.txt`,
      mimeType: "text/plain",
      buffer: Buffer.from(`Sustento técnico sintético E2E ${runId} sin PII.\n`),
    });
    await page.getByTestId("evidence-submit-button").click();
    await expect(page.getByText("Evidencia registrada")).toBeVisible();
    await expect(page.getByTestId("evidence-list")).toContainText(evidenceTitle);
  });

  test("Escenario 3: ciclo HITL completo editor-approver con fusion y nodo Fusion en Grafo DAG", async ({
    page,
  }) => {
    await loginAs(page, EDITOR_EMAIL, SEED_PASSWORD);

    // Editor abre PR desde workBranch hacia main.
    await page.getByTestId("nav-prs").click();
    await expect(page.getByTestId("pr-workspace-page")).toBeVisible();
    await page.getByTestId("new-pr-toggle").click();
    await expect(page.getByTestId("new-pr-form")).toBeVisible();
    await page.getByLabel("Rama origen").selectOption(workBranch);
    await page.getByLabel("Título").fill(prTitle);
    await page
      .getByLabel(/Descripción/)
      .fill(`Propuesta automatizada E2E ${runId} sin PII.`);
    await page.getByTestId("new-pr-submit").click();

    await expect(page.getByTestId("pr-detail-view")).toBeVisible();
    await expect(page.getByTestId("gate1")).toHaveAttribute("data-state", "failed");
    await expect(page.getByTestId("gate2")).toHaveAttribute("data-state", "failed");

    // Esperar a que las verificaciones asíncronas (si las hay) estén listas antes de aprobar/fusionar.
    await page.getByTestId("pr-tab-citations").click();
    await expect(page.getByTestId("pr-citations-tab")).toBeVisible();
    const bindButtons = page.getByRole("button", { name: "Vincular evidencia" });
    while ((await bindButtons.count()) > 0) {
      await bindButtons.first().click();
      const evSelect = page.getByTestId("pr-citation-evidence-select");
      const optionValue = await evSelect
        .locator("option")
        .filter({ hasText: evidenceTitle })
        .first()
        .getAttribute("value");
      expect(optionValue).toBeTruthy();
      await evSelect.selectOption(optionValue as string);
      await page.getByTestId("pr-citation-submit").click();
      await expect(page.getByTestId("pr-citations-tab")).toBeVisible();
      await expect(page.getByTestId("pr-citation-submit")).toBeEnabled();
    }
    await expect(page.getByTestId("gate1")).toHaveAttribute("data-state", "passed");

    // Editor verifica que no puede aprobar ni fusionar.
    await page.getByTestId("pr-tab-governance").click();
    await expect(page.getByText("Acciones HITL restringidas")).toBeVisible();
    await logout(page);

    // Approver aprueba y fusiona vía AlertDialog.
    await loginAs(page, APPROVER_EMAIL, SEED_PASSWORD);
    await page.getByTestId("nav-prs").click();
    await page.getByTestId("pr-list-panel").getByText(prTitle).click();
    await expect(page.getByTestId("pr-detail-view")).toBeVisible();

    await page.getByTestId("pr-tab-governance").click();
    await page.getByTestId("pr-approve-button").click();
    await expect(page.getByTestId("gate2")).toHaveAttribute("data-state", "passed");
    await expect(page.getByTestId("pr-merge-button")).toBeEnabled();
    await page.getByTestId("pr-merge-button").click();
    await expect(page.getByTestId("pr-merge-confirm-dialog")).toBeVisible();
    await page.getByTestId("pr-merge-confirm-button").click();

    await expect(page.getByTestId("pr-status-badge")).toHaveText("Fusionada");
    await expect(page.getByTestId("pr-merged-summary")).toBeVisible();
    await expect(page.getByTestId("pr-merged-summary")).toContainText(
      "gate_attestation_hash",
    );

    // Verifica el nodo Fusión con Compuerta atestada en Grafo DAG y su firma Ed25519.
    await page.getByTestId("nav-graph").click();
    await expect(page.getByTestId("dag-graph-page")).toBeVisible();
    await page.getByTestId("dag-branch-filter").selectOption("main");
    const mainCanvas = page.getByTestId("dag-graph-canvas");
    await expect(mainCanvas.getByText("Fusión", { exact: true }).first()).toBeVisible();
    await expect(mainCanvas.getByText("Compuerta atestada", { exact: true }).first()).toBeVisible();
    await page.getByTestId("verify-commit-button").click();
    await expect(page.getByTestId("verify-result")).toContainText("Válida");
  });

  test("Escenario 4: conflicto 3-way merge, resolucion visual y bloqueo de autoaprobacion D-10", async ({
    page,
  }) => {
    await loginAs(page, APPROVER_EMAIL, SEED_PASSWORD);

    // Approver abre PR para conflictBranch (creada sobre el ancestro previo al merge).
    await page.getByTestId("nav-prs").click();
    await page.getByTestId("new-pr-toggle").click();
    await page.getByLabel("Rama origen").selectOption(conflictBranch);
    await page.getByLabel("Título").fill(conflictPRTitle);
    await page
      .getByLabel(/Descripción/)
      .fill(`Propuesta de conflicto E2E ${runId} sin PII.`);
    await page.getByTestId("new-pr-submit").click();
    await expect(page.getByTestId("pr-detail-view")).toBeVisible();

    // Dispara sync y recibe conflicto 409 MERGE_CONFLICT.
    await page.getByTestId("pr-sync-button").click();
    await expect(
      page.getByText(/Conflicto al sincronizar con main/i),
    ).toBeVisible();
    await page.getByTestId("pr-open-conflicts-button").click();

    // Resuelve visualmente el conflicto en PRConflictsPage.
    await expect(page.getByTestId("pr-conflicts-page")).toBeVisible();
    await expect(page.getByTestId("conflict-card").first()).toBeVisible();
    await expect(page.getByText("Base (LCA)").first()).toBeVisible();
    await expect(page.getByText("Nuestra rama (ours)").first()).toBeVisible();
    await expect(page.getByText("Rama main (theirs)").first()).toBeVisible();

    await page
      .getByRole("button", { name: "Cargar versión de nuestra rama (ours)" })
      .click();
    await expect(page.getByText(/Válido/)).toBeVisible();
    await page
      .getByLabel(/Mensaje de confirmación de la resolución/)
      .fill(`Resolución visual conflicto E2E ${runId}`);
    await expect(page.getByTestId("conflict-resolve-submit")).toBeEnabled();
    await page.getByTestId("conflict-resolve-submit").click();

    // Verifica Compuerta 3 en verde y bloqueo de autoaprobación del autor de la resolución (D-10).
    await expect(page.getByTestId("pr-detail-view")).toBeVisible();
    await expect(
      page.getByText("Conflictos resueltos en el Merkle DAG"),
    ).toBeVisible();
    await expect(page.getByTestId("gate3")).toHaveAttribute("data-state", "passed");

    await page.getByTestId("pr-tab-governance").click();
    await page.getByTestId("pr-approve-button").click();
    await expect(
      page.getByText(/no puede aprobar su propia propuesta/i),
    ).toBeVisible();
    await expect(page.getByTestId("gate2")).toHaveAttribute("data-state", "failed");
  });
});
