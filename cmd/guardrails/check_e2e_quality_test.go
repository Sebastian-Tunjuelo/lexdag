package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTempE2EFile(t *testing.T, root, relPath, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func hasRule(violations []SpecViolation, rule string) bool {
	for _, v := range violations {
		if v.Rule == rule {
			return true
		}
	}
	return false
}

func TestRF5_CheckE2EQuality(t *testing.T) {
	t.Run("aprueba suite valida e ignora comentarios", func(t *testing.T) {
		root := t.TempDir()
		writeTempE2EFile(t, root, "web/e2e/flow.spec.ts", `
import { test, expect } from "@playwright/test";

// Prohibido usar waitForTimeout(500), force: true, test.only( o 'networkidle'
/*
 * Tampoco usar xpath=//div, :nth-child(2) ni page.evaluate(() => 1)
 */
test("flujo valido", async ({ page }) => {
  await page.goto("http://127.0.0.1:5173/");
  await expect(page.getByRole("heading", { name: "lexdag" })).toBeVisible();
});
`)
		violations, err := CheckE2EQuality(root)
		if err != nil {
			t.Fatalf("CheckE2EQuality err: %v", err)
		}
		if len(violations) != 0 {
			t.Fatalf("esperaba 0 violaciones, obtuvo: %+v", violations)
		}
	})

	t.Run("detecta e2e-sin-pruebas cuando falta directorio o spec", func(t *testing.T) {
		root := t.TempDir()
		violations, err := CheckE2EQuality(root)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if !hasRule(violations, "e2e-sin-pruebas") {
			t.Fatalf("esperaba e2e-sin-pruebas, obtuvo %+v", violations)
		}

		writeTempE2EFile(t, root, "web/e2e/helper.ts", "export const ok = true;\n")
		violations, err = CheckE2EQuality(root)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if !hasRule(violations, "e2e-sin-pruebas") {
			t.Fatalf("esperaba e2e-sin-pruebas sin *.spec.ts, obtuvo %+v", violations)
		}
	})

	cases := []struct {
		name    string
		content string
		rule    string
	}{
		{
			name:    "waitForTimeout prohibido",
			content: `await page.waitForTimeout(250); await expect(page).toHaveURL(/x/);`,
			rule:    "e2e-wait-for-timeout-prohibido",
		},
		{
			name:    "force true prohibido",
			content: `await page.getByRole("button").click({ force: true }); await expect(page).toHaveURL(/x/);`,
			rule:    "e2e-force-true-prohibido",
		},
		{
			name:    "test.only prohibido",
			content: `test.only("a", async () => { expect(1).toBe(1); });`,
			rule:    "e2e-only-o-skip-prohibido",
		},
		{
			name:    "test.describe.only prohibido",
			content: `test.describe.only("a", () => { expect(1).toBe(1); });`,
			rule:    "e2e-only-o-skip-prohibido",
		},
		{
			name:    "test.skip prohibido",
			content: `test.skip("a", async () => { expect(1).toBe(1); });`,
			rule:    "e2e-only-o-skip-prohibido",
		},
		{
			name:    "test.fixme prohibido",
			content: `test.fixme("a", async () => { expect(1).toBe(1); });`,
			rule:    "e2e-only-o-skip-prohibido",
		},
		{
			name:    "networkidle prohibido",
			content: `await page.waitForLoadState('networkidle'); await expect(page).toHaveURL(/x/);`,
			rule:    "e2e-networkidle-prohibido",
		},
		{
			name:    "xpath prohibido",
			content: `await page.locator("xpath=//button").click(); await expect(page).toHaveURL(/x/);`,
			rule:    "e2e-selector-fragil-prohibido",
		},
		{
			name:    "nth-child prohibido",
			content: `await page.locator("li:nth-child(2)").click(); await expect(page).toHaveURL(/x/);`,
			rule:    "e2e-selector-fragil-prohibido",
		},
		{
			name:    "page.evaluate prohibido",
			content: `await page.evaluate(() => document.title); await expect(page).toHaveURL(/x/);`,
			rule:    "e2e-selector-fragil-prohibido",
		},
		{
			name:    "archivo spec sin expect",
			content: `import { test } from "@playwright/test"; test("sin assert", async ({ page }) => { await page.goto("/"); });`,
			rule:    "e2e-sin-asercion",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTempE2EFile(t, root, "web/e2e/bad.spec.ts", tc.content)
			violations, err := CheckE2EQuality(root)
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if !hasRule(violations, tc.rule) {
				var got []string
				for _, v := range violations {
					got = append(got, v.String())
				}
				t.Fatalf("esperaba regla %s, obtuvo: %s", tc.rule, strings.Join(got, "; "))
			}
		})
	}
}
