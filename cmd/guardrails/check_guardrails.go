package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	setLocalRe      = regexp.MustCompile(`(?is)\bSET\s+LOCAL\b`)
	selectStarRe    = regexp.MustCompile(`(?is)\b(SELECT|RETURNING)\s+(?:[a-z_][a-z0-9_]*\.)?\*`)
	appOrgIDRe      = regexp.MustCompile(`(?i)app\.org_id`)
	createTableRe   = regexp.MustCompile(`(?is)\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:[a-z_][a-z0-9_]*\.)?([a-z_][a-z0-9_]*)\s*\(`)
	orgIDColRe      = regexp.MustCompile(`(?im)^\s*"?organization_id"?\s+`)
	rlsExprRe       = regexp.MustCompile(`(?is)NULLIF\s*\(\s*current_setting\s*\(\s*'app\.org_id'\s*,\s*true\s*\)\s*,\s*''\s*\)\s*::\s*uuid`)
	revokeAuditRe   = regexp.MustCompile(`(?is)\bREVOKE\b[^;]*\bon\s+(?:TABLE\s+)?(?:[a-z_][a-z0-9_]*\.)?audit_logs\b[^;]*\bfrom\s+[^;]*\blexdag_app\b`)
	auditTriggerRe  = regexp.MustCompile(`(?is)\bCREATE\s+TRIGGER\b[^;]*\bBEFORE\s+UPDATE\s+OR\s+DELETE\s+ON\s+(?:[a-z_][a-z0-9_]*\.)?audit_logs\b`)
	gooseUpSplitRe  = regexp.MustCompile(`(?m)^--\s*\+goose\s+Up\b`)
	gooseDownSplit  = regexp.MustCompile(`(?m)^--\s*\+goose\s+Down\b`)
	sqlcVersionRe   = regexp.MustCompile(`(?m)^\s*version\s*:\s*["']?2["']?\s*$`)
	sqlcPgxRe       = regexp.MustCompile(`(?m)^\s*sql_package\s*:\s*["']?pgx/v5["']?\s*$`)
	sqlcRulesKeyRe  = regexp.MustCompile(`(?m)^rules\s*:`)
	sqlcSQLRulesRe  = regexp.MustCompile(`(?m)^\s+rules\s*:`)
	sqlcRuleItemRe  = regexp.MustCompile(`(?m)^\s+-\s+name\s*:\s*\S+`)
	forbiddenWebDep = regexp.MustCompile(`^(react-markdown|remark|remark-.+|rehype|rehype-.+|marked|markdown-it|showdown|micromark)$`)
	pgvectorApproxRe = regexp.MustCompile(`(?is)\bUSING\s+(hnsw|ivfflat)\b`)

	rlsExceptions = map[string]bool{
		"memberships":            true,
		"personal_access_tokens": true,
		"outbox_jobs":            true,
	}

	forbiddenCLICommands = map[string]bool{
		"approve": true,
		"merge":   true,
		"review":  true,
		"push":    true,
		"pull":    true,
		"clone":   true,
	}

	forbiddenMCPToolSubstrings = []string{
		"approve",
		"merge",
		"review",
		"admin",
	}
)

// CheckGuardrails ejecuta las compuertas estáticas de arquitectura, RLS, inmutabilidad y CLI.
func CheckGuardrails(root string) ([]SpecViolation, error) {
	var violations []SpecViolation

	setLocalViolations, err := checkNoSetLocalAppOrgID(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, setLocalViolations...)

	selectStarViolations, err := checkNoSelectStarQueries(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, selectStarViolations...)

	rlsViolations, err := checkMigrationsRLSAndAudit(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, rlsViolations...)

	cliViolations, err := checkCLIForbiddenCommands(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, cliViolations...)

	sqlcViolations, err := checkSQLCConfig(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, sqlcViolations...)

	webViolations, err := checkWebDependencies(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, webViolations...)

	pgvecViolations, err := checkNoPgvectorApproxIndex(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, pgvecViolations...)

	mcpViolations, err := checkMCPForbiddenTools(root)
	if err != nil {
		return nil, err
	}
	violations = append(violations, mcpViolations...)

	return violations, nil
}

func checkNoSetLocalAppOrgID(root string) ([]SpecViolation, error) {
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rootFS.Close()
	}()

	var violations []SpecViolation
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)

		if d.IsDir() {
			switch relSlash {
			case ".git", "spike", "web/node_modules", "dist", "bin":
				return filepath.SkipDir
			}
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}

		if strings.HasPrefix(relSlash, "cmd/guardrails/") {
			return nil
		}
		if strings.HasSuffix(relSlash, "_test.go") {
			return nil
		}

		var cleaned string
		switch {
		case strings.HasSuffix(relSlash, ".sql"):
			raw, err := rootFS.ReadFile(rel)
			if err != nil {
				return err
			}
			cleaned = stripSQLComments(string(raw))
		case strings.HasSuffix(relSlash, ".go"):
			raw, err := rootFS.ReadFile(rel)
			if err != nil {
				return err
			}
			cleaned = stripGoComments(string(raw))
		default:
			return nil
		}

		if setLocalRe.MatchString(cleaned) && appOrgIDRe.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   relSlash,
				Rule:   "set-local-prohibido",
				Detail: "prohibido combinar SET LOCAL con app.org_id; usar SELECT set_config('app.org_id', $1, true)",
			})
		}
		return nil
	})
	return violations, err
}

func checkNoSelectStarQueries(root string) ([]SpecViolation, error) {
	queriesDir := filepath.Join(root, "internal", "storage", "postgres", "queries")
	entries, err := os.ReadDir(queriesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, filepath.Join(queriesDir, e.Name()))
		}
	}
	sort.Strings(files)

	var violations []SpecViolation
	for _, path := range files {
		raw, readErr := os.ReadFile(path) // #nosec G304 -- ruta controlada bajo queriesDir
		if readErr != nil {
			return nil, readErr
		}
		cleaned := stripSQLComments(string(raw))
		if selectStarRe.MatchString(cleaned) {
			rel, _ := filepath.Rel(root, path)
			violations = append(violations, SpecViolation{
				File:   filepath.ToSlash(rel),
				Rule:   "select-star-prohibido",
				Detail: "prohibido SELECT * o RETURNING * en consultas SQL; enumerar columnas explícitamente",
			})
		}
	}
	return violations, nil
}

func stripSQLComments(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		if i+1 < n && s[i] == '-' && s[i+1] == '-' {
			i += 2
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < n && s[i] == '/' && s[i+1] == '*' {
			i += 2
			for i+1 < n && (s[i] != '*' || s[i+1] != '/') {
				i++
			}
			i += 2
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func stripGoComments(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		if i+1 < n && s[i] == '/' && s[i+1] == '/' {
			i += 2
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < n && s[i] == '/' && s[i+1] == '*' {
			i += 2
			for i+1 < n && (s[i] != '*' || s[i+1] != '/') {
				i++
			}
			i += 2
			continue
		}
		if s[i] == '`' {
			out.WriteByte(s[i])
			i++
			for i < n && s[i] != '`' {
				out.WriteByte(s[i])
				i++
			}
			if i < n {
				out.WriteByte(s[i])
				i++
			}
			continue
		}
		if s[i] == '"' {
			out.WriteByte(s[i])
			i++
			for i < n && s[i] != '"' {
				if s[i] == '\\' && i+1 < n {
					out.WriteByte(s[i])
					i++
				}
				out.WriteByte(s[i])
				i++
			}
			if i < n {
				out.WriteByte(s[i])
				i++
			}
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func extractGooseUp(sqlText string) string {
	upLoc := gooseUpSplitRe.FindStringIndex(sqlText)
	if upLoc != nil {
		sqlText = sqlText[upLoc[1]:]
	}
	if downLoc := gooseDownSplit.FindStringIndex(sqlText); downLoc != nil {
		sqlText = sqlText[:downLoc[0]]
	}
	return sqlText
}

func findMatchingParen(s string, openIdx int) int {
	depth := 0
	for i := openIdx; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func checkMigrationsRLSAndAudit(root string) ([]SpecViolation, error) {
	migDir := filepath.Join(root, "internal", "storage", "postgres", "migrations")
	entries, err := os.ReadDir(migDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, filepath.Join(migDir, e.Name()))
		}
	}
	sort.Strings(files)

	var combined strings.Builder
	orgTables := make(map[string]string) // table -> file rel
	auditLogFile := ""

	for _, path := range files {
		raw, readErr := os.ReadFile(path) // #nosec G304 -- ruta controlada bajo migDir
		if readErr != nil {
			return nil, readErr
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)

		upOnly := stripSQLComments(extractGooseUp(string(raw)))
		combined.WriteString(upOnly)
		combined.WriteByte('\n')

		matches := createTableRe.FindAllStringSubmatchIndex(upOnly, -1)
		for _, m := range matches {
			tableName := strings.ToLower(upOnly[m[2]:m[3]])
			openIdx := m[1] - 1
			closeIdx := findMatchingParen(upOnly, openIdx)
			if closeIdx < 0 {
				continue
			}
			body := upOnly[openIdx+1 : closeIdx]
			if tableName == "audit_logs" {
				auditLogFile = relSlash
			}
			if orgIDColRe.MatchString(body) {
				orgTables[tableName] = relSlash
			}
		}
	}

	allUp := combined.String()
	var violations []SpecViolation

	tableNames := make([]string, 0, len(orgTables))
	for name := range orgTables {
		tableNames = append(tableNames, name)
	}
	sort.Strings(tableNames)

	for _, table := range tableNames {
		if rlsExceptions[table] {
			continue
		}
		file := orgTables[table]
		enableRe := regexp.MustCompile(`(?is)\bALTER\s+TABLE\s+(?:[a-z_][a-z0-9_]*\.)?` + regexp.QuoteMeta(table) + `\s+ENABLE\s+ROW\s+LEVEL\s+SECURITY\b`)
		forceRe := regexp.MustCompile(`(?is)\bALTER\s+TABLE\s+(?:[a-z_][a-z0-9_]*\.)?` + regexp.QuoteMeta(table) + `\s+FORCE\s+ROW\s+LEVEL\s+SECURITY\b`)
		policyRe := regexp.MustCompile(`(?is)\bCREATE\s+POLICY\s+[a-z_][a-z0-9_]*\s+ON\s+(?:[a-z_][a-z0-9_]*\.)?` + regexp.QuoteMeta(table) + `\b([^;]*)`)

		if !enableRe.MatchString(allUp) {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "rls-faltante",
				Detail: fmt.Sprintf("la tabla %q tiene columna organization_id y falta ENABLE ROW LEVEL SECURITY", table),
			})
		}
		if !forceRe.MatchString(allUp) {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "rls-faltante",
				Detail: fmt.Sprintf("la tabla %q tiene columna organization_id y falta FORCE ROW LEVEL SECURITY", table),
			})
		}

		policyMatches := policyRe.FindAllStringSubmatch(allUp, -1)
		hasValidPolicy := false
		for _, pm := range policyMatches {
			if rlsExprRe.MatchString(pm[1]) {
				hasValidPolicy = true
				break
			}
		}
		if !hasValidPolicy {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "rls-faltante",
				Detail: fmt.Sprintf("la tabla %q requiere política RLS con NULLIF(current_setting('app.org_id', true), '')::uuid", table),
			})
		}
	}

	if auditLogFile != "" {
		hasRevoke := false
		for _, stmt := range revokeAuditRe.FindAllString(allUp, -1) {
			upper := strings.ToUpper(stmt)
			if strings.Contains(upper, "UPDATE") && strings.Contains(upper, "DELETE") {
				hasRevoke = true
				break
			}
		}
		if !hasRevoke {
			violations = append(violations, SpecViolation{
				File:   auditLogFile,
				Rule:   "audit-logs-inmutable",
				Detail: "falta REVOKE UPDATE, DELETE ON audit_logs FROM lexdag_app en migraciones",
			})
		}
		if !auditTriggerRe.MatchString(allUp) {
			violations = append(violations, SpecViolation{
				File:   auditLogFile,
				Rule:   "audit-logs-inmutable",
				Detail: "falta trigger BEFORE UPDATE OR DELETE ON audit_logs en migraciones",
			})
		}
	}

	return violations, nil
}

func checkNoPgvectorApproxIndex(root string) ([]SpecViolation, error) {
	migDir := filepath.Join(root, "internal", "storage", "postgres", "migrations")
	entries, err := os.ReadDir(migDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, filepath.Join(migDir, e.Name()))
		}
	}
	sort.Strings(files)

	var violations []SpecViolation
	for _, path := range files {
		raw, readErr := os.ReadFile(path) // #nosec G304 -- ruta controlada bajo migDir
		if readErr != nil {
			return nil, readErr
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		upOnly := stripSQLComments(extractGooseUp(string(raw)))
		if match := pgvectorApproxRe.FindString(upOnly); match != "" {
			violations = append(violations, SpecViolation{
				File:   relSlash,
				Rule:   "pgvector-index-prohibido",
				Detail: fmt.Sprintf("índice aproximado pgvector prohibido en v1 (%q); usar scan exacto filtrado", match),
			})
		}
	}
	return violations, nil
}

func checkCLIForbiddenCommands(root string) ([]SpecViolation, error) {
	var violations []SpecViolation
	dirs := []string{
		filepath.Join(root, "internal", "cli"),
		filepath.Join(root, "cmd", "lexdag"),
	}
	fset := token.NewFileSet()

	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if os.IsNotExist(walkErr) {
					return nil
				}
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			relSlash := filepath.ToSlash(rel)

			fileNode, parseErr := parser.ParseFile(fset, path, nil, 0)
			if parseErr != nil {
				return parseErr
			}

			ast.Inspect(fileNode, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok || !isCobraCommandType(lit.Type) {
					return true
				}
				for _, elt := range lit.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					keyIdent, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					switch keyIdent.Name {
					case "Use":
						if val, ok := stringLiteralValue(kv.Value); ok {
							cmdName := strings.Fields(val)
							if len(cmdName) > 0 && forbiddenCLICommands[strings.ToLower(cmdName[0])] {
								violations = append(violations, SpecViolation{
									File:   relSlash,
									Rule:   "cli-comando-prohibido",
									Detail: fmt.Sprintf("subcomando CLI prohibido %q registrado en cobra.Command", cmdName[0]),
								})
							}
						}
					case "Aliases":
						arr, ok := kv.Value.(*ast.CompositeLit)
						if !ok {
							continue
						}
						for _, aliasElt := range arr.Elts {
							if val, ok := stringLiteralValue(aliasElt); ok && forbiddenCLICommands[strings.ToLower(val)] {
								violations = append(violations, SpecViolation{
									File:   relSlash,
									Rule:   "cli-comando-prohibido",
									Detail: fmt.Sprintf("alias CLI prohibido %q registrado en cobra.Command", val),
								})
							}
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return violations, nil
}

func isCobraCommandType(expr ast.Expr) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	return ok && pkgIdent.Name == "cobra" && sel.Sel.Name == "Command"
}

func isMCPToolType(expr ast.Expr) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	return ok && pkgIdent.Name == "mcp" && sel.Sel.Name == "Tool"
}

func checkMCPForbiddenTools(root string) ([]SpecViolation, error) {
	dir := filepath.Join(root, "internal", "mcpserver")
	var violations []SpecViolation
	fset := token.NewFileSet()

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)

		fileNode, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}

		ast.Inspect(fileNode, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isMCPToolType(lit.Type) {
				return true
			}
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				keyIdent, ok := kv.Key.(*ast.Ident)
				if !ok || keyIdent.Name != "Name" {
					continue
				}
				val, ok := stringLiteralValue(kv.Value)
				if !ok {
					continue
				}
				lower := strings.ToLower(val)
				for _, sub := range forbiddenMCPToolSubstrings {
					if strings.Contains(lower, sub) {
						violations = append(violations, SpecViolation{
							File:   relSlash,
							Rule:   "mcp-tool-prohibida",
							Detail: fmt.Sprintf("herramienta MCP prohibida %q (contiene %q); ADR-0003 prohíbe herramientas HITL/admin en MCP", val, sub),
						})
						break
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return violations, nil
}

func stringLiteralValue(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return s, true
}

func checkSQLCConfig(root string) ([]SpecViolation, error) {
	sqlcPath := filepath.Join(root, "sqlc.yaml")
	raw, err := os.ReadFile(sqlcPath) // #nosec G304 -- ruta fija bajo root
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	text := string(raw)
	var violations []SpecViolation

	if !sqlcVersionRe.MatchString(text) {
		violations = append(violations, SpecViolation{
			File:   "sqlc.yaml",
			Rule:   "sqlc-config-invalida",
			Detail: "sqlc.yaml debe declarar version: \"2\"",
		})
	}
	if !sqlcPgxRe.MatchString(text) {
		violations = append(violations, SpecViolation{
			File:   "sqlc.yaml",
			Rule:   "sqlc-config-invalida",
			Detail: "sqlc.yaml debe configurar sql_package: \"pgx/v5\"",
		})
	}
	if !sqlcRulesKeyRe.MatchString(text) || !sqlcRuleItemRe.MatchString(text) || !sqlcSQLRulesRe.MatchString(text) {
		violations = append(violations, SpecViolation{
			File:   "sqlc.yaml",
			Rule:   "sqlc-config-invalida",
			Detail: "sqlc.yaml debe declarar y activar reglas vet en rules:",
		})
	}
	return violations, nil
}

func checkWebDependencies(root string) ([]SpecViolation, error) {
	pkgPath := filepath.Join(root, "web", "package.json")
	raw, err := os.ReadFile(pkgPath) // #nosec G304 -- ruta fija bajo root
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return []SpecViolation{{
			File:   "web/package.json",
			Rule:   "web-dependencia-prohibida",
			Detail: fmt.Sprintf("no se pudo parsear web/package.json: %v", err),
		}}, nil
	}

	var violations []SpecViolation
	checkMap := func(deps map[string]string) {
		names := make([]string, 0, len(deps))
		for k := range deps {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			if forbiddenWebDep.MatchString(strings.ToLower(name)) {
				violations = append(violations, SpecViolation{
					File:   "web/package.json",
					Rule:   "web-dependencia-prohibida",
					Detail: fmt.Sprintf("dependencia prohibida %q (web/ debe usar POST /parse y POST /format de Go)", name),
				})
			}
		}
	}
	checkMap(pkg.Dependencies)
	checkMap(pkg.DevDependencies)
	return violations, nil
}
