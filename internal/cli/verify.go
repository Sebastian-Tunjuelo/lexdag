package cli

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

type verifyDocJSON struct {
	File        string `json:"file"`
	DocKey      string `json:"doc_key"`
	DocTreeHash string `json:"doc_tree_hash"`
}

type verifyTreeResultJSON struct {
	OK           bool            `json:"ok"`
	Mode         string          `json:"mode"`
	DocTreeHash  string          `json:"doc_tree_hash,omitempty"`
	RulesFile    string          `json:"rules_file,omitempty"`
	RulesHash    string          `json:"rules_hash,omitempty"`
	RepoTreeHash string          `json:"repo_tree_hash"`
	Documents    []verifyDocJSON `json:"documents"`
}

type verifyCommitResultJSON struct {
	OK           bool   `json:"ok"`
	Mode         string `json:"mode"`
	VerifyPolicy string `json:"verify_policy"`
	CommitHash   string `json:"commit_hash"`
	KeyID        string `json:"key_id"`
	RepoTreeHash string `json:"repo_tree_hash"`
	TreeVerified bool   `json:"tree_verified"`
}

type verifyRemoteCommitResultJSON struct {
	OK                      bool      `json:"ok"`
	Mode                    string    `json:"mode"`
	Valid                   bool      `json:"valid"`
	CommitHash              string    `json:"commit_hash"`
	RepoTreeHash            string    `json:"repo_tree_hash"`
	SignerType              string    `json:"signer_type"`
	SignerKeyID             string    `json:"signer_key_id"`
	KeyRevoked              bool      `json:"key_revoked"`
	ServerVerified          bool      `json:"server_verified"`
	ClientSignatureVerified bool      `json:"client_signature_verified"`
	ServerReceivedAt        time.Time `json:"server_received_at"`
	DocumentsVerified       int       `json:"documents_verified"`
}

func newVerifyCmd(rootOpts *rootOptions) *cobra.Command {
	var rulesPath string
	var expectedHash string
	var commitPath string
	var remoteCommitHash string
	var publicKeyPath string
	var treePath string
	var mode string
	var revokedAtStr string
	var serverReceivedAtStr string

	cmd := &cobra.Command{
		Use:   "verify [rutas...]",
		Short: "Recomputa hashes canónicos v1 y verifica firmas Ed25519 anti-backdating",
		Long: "En modo árbol/documento recomputa doc_tree_hash y repo_tree_hash.\n" +
			"En modo confirmación (--commit) verifica la firma Ed25519 (despacho v*),\n" +
			"la política anti-backdating y opcionalmente la coincidencia con --tree en disco.\n" +
			"En modo remoto (--remote-commit) ejecuta doble verificación: servidor + firma Ed25519 independiente en cliente.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if remoteCommitHash != "" {
				return runVerifyRemoteCommit(cmd, rootOpts, args, remoteCommitHash, commitPath, publicKeyPath, treePath, rulesPath, expectedHash, mode, revokedAtStr, serverReceivedAtStr)
			}
			if commitPath != "" {
				return runVerifyCommit(cmd, rootOpts, args, commitPath, publicKeyPath, treePath, rulesPath, expectedHash, mode, revokedAtStr, serverReceivedAtStr)
			}
			return runVerifyTree(cmd, rootOpts, args, rulesPath, publicKeyPath, expectedHash)
		},
	}

	cmd.Flags().StringVar(&rulesPath, "rules", "", "Ruta explícita al archivo .lexdag/rules.yaml")
	cmd.Flags().StringVar(&expectedHash, "expected-hash", "", "Hash SHA-256 esperado (doc_tree_hash, repo_tree_hash o commit_hash)")
	cmd.Flags().StringVar(&commitPath, "commit", "", "Ruta al manifiesto JSON SignedCommit")
	cmd.Flags().StringVar(&remoteCommitHash, "remote-commit", "", "Hash SHA-256 de confirmación remota para doble verificación servidor + cliente")
	cmd.Flags().StringVar(&publicKeyPath, "public-key", "", "Ruta a la clave pública Ed25519 en PEM PKIX")
	cmd.Flags().StringVar(&treePath, "tree", "", "Directorio o archivo para verificar coincidencia con commit.Payload.RepoTreeHash")
	cmd.Flags().StringVar(&mode, "mode", "live", "Política de verificación de claves revocadas: live o historical")
	cmd.Flags().StringVar(&revokedAtStr, "revoked-at", "", "Marca de revocación de la clave en RFC 3339")
	cmd.Flags().StringVar(&serverReceivedAtStr, "server-received-at", "", "Marca de recepción del servidor en RFC 3339 (modo historical)")

	return cmd
}

func computeTreeHashes(paths []string, explicitRules string) (repoTreeHash, rulesHash, rulesDisplay string, docs []verifyDocJSON, err error) {
	files, discErr := discoverMarkdownFiles(paths)
	if discErr != nil {
		return "", "", "", nil, newExitError(2, "IO_ERROR", discErr.Error(), discErr)
	}
	if len(files) == 0 {
		return "", "", "", nil, newExitError(2, "IO_ERROR", "No se encontraron archivos Markdown en las rutas indicadas", nil)
	}

	rulesFile, rErr := resolveRulesPath(explicitRules, paths)
	if rErr != nil {
		return "", "", "", nil, newExitError(2, "IO_ERROR", rErr.Error(), rErr)
	}

	entries := make([]dag.TreeEntry, 0, len(files))
	docs = make([]verifyDocJSON, 0, len(files))
	seenKeys := make(map[string]string, len(files))

	for _, path := range files {
		displayPath := filepath.ToSlash(path)
		doc, _, parseErr := readAndParseDocument(path)
		if parseErr != nil {
			return "", "", "", nil, parseErr
		}
		if prev, dup := seenKeys[doc.Meta.DocKey]; dup {
			return "", "", "", nil, newExitError(1, "DUPLICATE_DOC_KEY",
				fmt.Sprintf("%s: doc_key %q duplicado (ya declarado en %s)", displayPath, doc.Meta.DocKey, prev), nil)
		}
		seenKeys[doc.Meta.DocKey] = displayPath

		res, hashErr := dag.HashDocV1(doc)
		if hashErr != nil {
			code, msg := extractDomainError(hashErr)
			return "", "", "", nil, newExitError(1, code, fmt.Sprintf("%s: %s", displayPath, msg), hashErr)
		}
		entries = append(entries, dag.TreeEntry{
			DocKey:      doc.Meta.DocKey,
			DocTreeHash: res.DocTreeHash,
		})
		docs = append(docs, verifyDocJSON{
			File:        displayPath,
			DocKey:      doc.Meta.DocKey,
			DocTreeHash: res.DocTreeHash,
		})
	}

	if rulesFile != "" {
		rulesDisplay = filepath.ToSlash(rulesFile)
		_, rHash, ruleErr := readAndParseRules(rulesFile)
		if ruleErr != nil {
			return "", "", "", nil, ruleErr
		}
		rulesHash = rHash
	}

	repoTreeHash, err = dag.HashTreeV1(entries, rulesHash)
	if err != nil {
		code, msg := extractDomainError(err)
		return "", "", "", nil, newExitError(1, code, msg, err)
	}
	return repoTreeHash, rulesHash, rulesDisplay, docs, nil
}

func runVerifyTree(cmd *cobra.Command, rootOpts *rootOptions, args []string, explicitRules, publicKeyPath, expectedHash string) error {
	if publicKeyPath != "" {
		return newExitError(2, "INVALID_ARGUMENTS", "El flag --public-key requiere --commit", nil)
	}
	if len(args) == 0 {
		return newExitError(2, "INVALID_ARGUMENTS", "Indique al menos una ruta de documento/directorio o use --commit", nil)
	}

	repoTreeHash, rulesHash, rulesDisplay, docs, err := computeTreeHashes(args, explicitRules)
	if err != nil {
		return err
	}

	singleDocMode := false
	if len(args) == 1 && len(docs) == 1 && rulesDisplay == "" {
		if info, statErr := os.Stat(args[0]); statErr == nil && !info.IsDir() {
			singleDocMode = true
		}
	}

	result := verifyTreeResultJSON{
		OK:           true,
		Mode:         "tree",
		RulesFile:    rulesDisplay,
		RulesHash:    rulesHash,
		RepoTreeHash: repoTreeHash,
		Documents:    docs,
	}
	if singleDocMode {
		result.Mode = "document"
		result.DocTreeHash = docs[0].DocTreeHash
	}

	if expectedHash != "" {
		actual := repoTreeHash
		hashLabel := "repo_tree_hash"
		if singleDocMode {
			actual = docs[0].DocTreeHash
			hashLabel = "doc_tree_hash"
		}
		if !strings.EqualFold(actual, strings.TrimSpace(expectedHash)) {
			return newExitError(1, "HASH_MISMATCH",
				fmt.Sprintf("%s no coincide: esperado %s, calculado %s", hashLabel, strings.TrimSpace(expectedHash), actual), nil)
		}
	}

	if rootOpts.jsonOutput {
		if err := writeJSON(cmd.OutOrStdout(), result); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
		}
		return nil
	}

	w := cmd.OutOrStdout()
	if singleDocMode {
		_, _ = fmt.Fprintf(w, "Verificación correcta (%s).\n", docs[0].DocKey)
		_, _ = fmt.Fprintf(w, "doc_tree_hash:  %s\n", docs[0].DocTreeHash)
		_, _ = fmt.Fprintf(w, "repo_tree_hash: %s\n", repoTreeHash)
		return nil
	}
	_, _ = fmt.Fprintf(w, "Verificación correcta: %d documento(s).\n", len(docs))
	if rulesDisplay != "" {
		_, _ = fmt.Fprintf(w, "rules_hash:     %s (%s)\n", rulesHash, rulesDisplay)
	}
	_, _ = fmt.Fprintf(w, "repo_tree_hash: %s\n", repoTreeHash)
	return nil
}

func loadPublicKeyPEM(path string) (ed25519.PublicKey, string, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- ruta explícita de --public-key
	if err != nil {
		return nil, "", newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer la clave pública %q: %v", path, err), err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, "", newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("La clave pública %q no contiene un bloque PEM válido", path), nil)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, "", newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("No se pudo parsear la clave pública PKIX %q: %v", path, err), err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, "", newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("La clave pública %q no es de tipo Ed25519", path), nil)
	}
	keyID, err := dag.KeyID(pub)
	if err != nil {
		code, msg := extractDomainError(err)
		return nil, "", newExitError(1, code, msg, err)
	}
	return pub, keyID, nil
}

// decodeSignedCommit acepta tanto JSON snake_case como la serialización estándar Go (PascalCase)
// producida por json.Marshal(dag.SignedCommit).
func decodeSignedCommit(raw []byte) (dag.SignedCommit, error) {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return dag.SignedCommit{}, err
	}

	if _, isSnake := rawMap["commit_hash"]; isSnake {
		var snake struct {
			Payload struct {
				Version             string   `json:"version"`
				RepoTreeHash        string   `json:"repo_tree_hash"`
				ParentHashes        []string `json:"parent_hashes"`
				AuthorID            string   `json:"author_id"`
				TimestampRFC3339UTC string   `json:"timestamp_rfc3339_utc"`
				Message             string   `json:"message"`
				GateAttestationHash string   `json:"gate_attestation_hash"`
			} `json:"payload"`
			CommitHash   string `json:"commit_hash"`
			KeyID        string `json:"key_id"`
			SignatureHex string `json:"signature_hex"`
		}
		if err := json.Unmarshal(raw, &snake); err != nil {
			return dag.SignedCommit{}, err
		}
		return dag.SignedCommit{
			Payload: dag.CommitPayload{
				Version:             snake.Payload.Version,
				RepoTreeHash:        snake.Payload.RepoTreeHash,
				ParentHashes:        snake.Payload.ParentHashes,
				AuthorID:            snake.Payload.AuthorID,
				TimestampRFC3339UTC: snake.Payload.TimestampRFC3339UTC,
				Message:             snake.Payload.Message,
				GateAttestationHash: snake.Payload.GateAttestationHash,
			},
			CommitHash:   snake.CommitHash,
			KeyID:        snake.KeyID,
			SignatureHex: snake.SignatureHex,
		}, nil
	}

	var sc dag.SignedCommit
	if err := json.Unmarshal(raw, &sc); err != nil {
		return dag.SignedCommit{}, err
	}
	return sc, nil
}

func runVerifyCommit(
	cmd *cobra.Command,
	rootOpts *rootOptions,
	args []string,
	commitPath, publicKeyPath, treePath, explicitRules, expectedHash, modeStr, revokedAtStr, serverReceivedAtStr string,
) error {
	if len(args) > 0 {
		return newExitError(2, "INVALID_ARGUMENTS", "No se permiten argumentos posicionales junto a --commit (use --tree)", nil)
	}
	if publicKeyPath == "" {
		return newExitError(2, "INVALID_ARGUMENTS", "El modo --commit requiere --public-key <pub.pem>", nil)
	}

	var verifyMode dag.VerifyMode
	switch strings.ToLower(strings.TrimSpace(modeStr)) {
	case "live":
		verifyMode = dag.VerifyModeLive
	case "historical":
		verifyMode = dag.VerifyModeHistorical
	default:
		return newExitError(2, "INVALID_ARGUMENTS", fmt.Sprintf("Valor inválido para --mode %q (use 'live' o 'historical')", modeStr), nil)
	}

	var revokedAt *time.Time
	if revokedAtStr != "" {
		t, err := time.Parse(time.RFC3339Nano, revokedAtStr)
		if err != nil {
			return newExitError(2, "INVALID_ARGUMENTS", fmt.Sprintf("Formato RFC 3339 inválido para --revoked-at: %q", revokedAtStr), err)
		}
		revokedAt = &t
	}
	var serverReceivedAt *time.Time
	if serverReceivedAtStr != "" {
		t, err := time.Parse(time.RFC3339Nano, serverReceivedAtStr)
		if err != nil {
			return newExitError(2, "INVALID_ARGUMENTS", fmt.Sprintf("Formato RFC 3339 inválido para --server-received-at: %q", serverReceivedAtStr), err)
		}
		serverReceivedAt = &t
	}

	commitRaw, err := os.ReadFile(commitPath) // #nosec G304 -- ruta explícita de --commit
	if err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer la confirmación %q: %v", commitPath, err), err)
	}
	sc, err := decodeSignedCommit(commitRaw)
	if err != nil {
		return newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("Manifiesto de confirmación JSON inválido: %v", err), err)
	}

	pub, keyID, err := loadPublicKeyPEM(publicKeyPath)
	if err != nil {
		return err
	}

	if err := dag.VerifyCommit(sc, dag.KeyRecord{
		KeyID:     keyID,
		PublicKey: pub,
		RevokedAt: revokedAt,
	}, dag.VerifyOptions{
		Mode:             verifyMode,
		ServerReceivedAt: serverReceivedAt,
	}); err != nil {
		code, msg := extractDomainError(err)
		if code == "" {
			code = dag.ErrCodeInvalidSignature
		}
		return newExitError(1, code, msg, err)
	}

	if expectedHash != "" && !strings.EqualFold(sc.CommitHash, strings.TrimSpace(expectedHash)) {
		return newExitError(1, "HASH_MISMATCH",
			fmt.Sprintf("commit_hash no coincide: esperado %s, obtenido %s", strings.TrimSpace(expectedHash), sc.CommitHash), nil)
	}

	treeVerified := false
	if treePath != "" {
		computedTreeHash, _, _, _, treeErr := computeTreeHashes([]string{treePath}, explicitRules)
		if treeErr != nil {
			return treeErr
		}
		if !strings.EqualFold(computedTreeHash, sc.Payload.RepoTreeHash) {
			return newExitError(1, "HASH_MISMATCH",
				fmt.Sprintf("repo_tree_hash en disco no coincide con la confirmación: esperado %s, calculado %s", sc.Payload.RepoTreeHash, computedTreeHash), nil)
		}
		treeVerified = true
	}

	if rootOpts.jsonOutput {
		if err := writeJSON(cmd.OutOrStdout(), verifyCommitResultJSON{
			OK:           true,
			Mode:         "commit",
			VerifyPolicy: strings.ToLower(strings.TrimSpace(modeStr)),
			CommitHash:   sc.CommitHash,
			KeyID:        sc.KeyID,
			RepoTreeHash: sc.Payload.RepoTreeHash,
			TreeVerified: treeVerified,
		}); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
		}
		return nil
	}

	w := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(w, "Firma Ed25519 válida (modo %s).\n", strings.ToLower(strings.TrimSpace(modeStr)))
	_, _ = fmt.Fprintf(w, "commit_hash:    %s\n", sc.CommitHash)
	_, _ = fmt.Fprintf(w, "key_id:         %s\n", sc.KeyID)
	_, _ = fmt.Fprintf(w, "repo_tree_hash: %s\n", sc.Payload.RepoTreeHash)
	if treeVerified {
		_, _ = fmt.Fprintf(w, "Árbol local verificado: coincide exactamente.\n")
	}
	return nil
}

func parsePublicKeyPEMBytes(raw []byte, source string) (ed25519.PublicKey, string, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, "", newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("La clave pública %q no contiene un bloque PEM válido", source), nil)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, "", newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("No se pudo parsear la clave pública PKIX %q: %v", source, err), err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, "", newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("La clave pública %q no es de tipo Ed25519", source), nil)
	}
	keyID, err := dag.KeyID(pub)
	if err != nil {
		code, msg := extractDomainError(err)
		return nil, "", newExitError(1, code, msg, err)
	}
	return pub, keyID, nil
}

func runVerifyRemoteCommit(
	cmd *cobra.Command,
	rootOpts *rootOptions,
	args []string,
	remoteCommitHash, commitPath, publicKeyPath, treePath, rulesPath, expectedHash, modeStr, revokedAtStr, serverReceivedAtStr string,
) error {
	if len(args) > 0 {
		return newExitError(2, "INVALID_ARGUMENTS", "No se permiten argumentos posicionales junto a --remote-commit", nil)
	}
	if commitPath != "" || publicKeyPath != "" || treePath != "" || rulesPath != "" || revokedAtStr != "" || serverReceivedAtStr != "" || cmd.Flags().Changed("mode") {
		return newExitError(2, "INVALID_ARGUMENTS", "--remote-commit no puede combinarse con flags locales (--commit, --public-key, --tree, --rules, --mode, --revoked-at, --server-received-at)", nil)
	}

	commitHash := strings.ToLower(strings.TrimSpace(remoteCommitHash))
	if expectedHash != "" && !strings.EqualFold(commitHash, strings.TrimSpace(expectedHash)) {
		return newExitError(1, "HASH_MISMATCH",
			fmt.Sprintf("commit_hash no coincide: esperado %s, indicado %s", strings.TrimSpace(expectedHash), commitHash), nil)
	}

	rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
	if err != nil {
		return err
	}

	serverReport, err := rc.client.VerifyCommit(cmd.Context(), rc.orgID, repoID, commitHash)
	if err != nil {
		return mapClientError(err)
	}
	if !serverReport.Valid {
		code := serverReport.FailureCode
		if code == "" {
			code = dag.ErrCodeInvalidSignature
		}
		detail := serverReport.FailureDetail
		if detail == "" {
			detail = "la verificación remota en el servidor falló"
		}
		return newExitError(1, code, detail, nil)
	}

	commitDetail, err := rc.client.GetCommit(cmd.Context(), rc.orgID, repoID, commitHash)
	if err != nil {
		return mapClientError(err)
	}
	if !strings.EqualFold(commitDetail.CommitHash, commitHash) {
		return newExitError(1, dag.ErrCodeInvalidSignature, "el commit_hash devuelto por el servidor no coincide con el solicitado", nil)
	}
	if !strings.EqualFold(serverReport.CommitHash, commitDetail.CommitHash) ||
		!strings.EqualFold(serverReport.RepoTreeHash, commitDetail.RepoTreeHash) ||
		serverReport.SignerType != commitDetail.SignerType ||
		!strings.EqualFold(serverReport.SignerKeyID, commitDetail.SignerKeyID) ||
		!serverReport.ServerReceivedAt.Equal(commitDetail.ServerReceivedAt) {
		return newExitError(1, dag.ErrCodeInvalidSignature, "el reporte de verificación del servidor no coincide con los metadatos de la confirmación", nil)
	}

	var (
		pubPEM    string
		revokedAt *time.Time
		keyFound  bool
	)
	switch commitDetail.SignerType {
	case "user":
		keys, listErr := rc.client.ListUserKeys(cmd.Context(), rc.orgID, true, false)
		if listErr != nil {
			return mapClientError(listErr)
		}
		for _, k := range keys {
			if strings.EqualFold(k.KeyID, commitDetail.SignerKeyID) {
				pubPEM = k.PublicKeyPEM
				revokedAt = k.RevokedAt
				keyFound = true
				break
			}
		}
	case "server":
		keys, listErr := rc.client.ListServerKeys(cmd.Context())
		if listErr != nil {
			return mapClientError(listErr)
		}
		for _, k := range keys {
			if strings.EqualFold(k.KeyID, commitDetail.SignerKeyID) {
				pubPEM = k.PublicKeyPEM
				revokedAt = k.RevokedAt
				keyFound = true
				break
			}
		}
	default:
		return newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("signer_type remoto desconocido: %q", commitDetail.SignerType), nil)
	}
	if !keyFound {
		return newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("no se encontró la clave pública %s (%s) para verificación independiente", commitDetail.SignerKeyID, commitDetail.SignerType), nil)
	}

	pub, derivedKeyID, err := parsePublicKeyPEMBytes([]byte(pubPEM), commitDetail.SignerKeyID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(derivedKeyID, commitDetail.SignerKeyID) {
		return newExitError(1, dag.ErrCodeInvalidSignature, "el key_id derivado localmente no coincide con signer_key_id", nil)
	}

	receivedAt := commitDetail.ServerReceivedAt.UTC()
	parents := commitDetail.ParentHashes
	if parents == nil {
		parents = []string{}
	}
	sc := dag.SignedCommit{
		Payload: dag.CommitPayload{
			Version:             commitDetail.Version,
			RepoTreeHash:        commitDetail.RepoTreeHash,
			ParentHashes:        parents,
			AuthorID:            commitDetail.AuthorID,
			TimestampRFC3339UTC: commitDetail.AuthoredAtRFC3339,
			Message:             commitDetail.Message,
			GateAttestationHash: commitDetail.GateAttestationHash,
		},
		CommitHash:   commitDetail.CommitHash,
		KeyID:        commitDetail.SignerKeyID,
		SignatureHex: commitDetail.SignatureHex,
	}

	if verifyErr := dag.VerifyCommit(sc, dag.KeyRecord{
		KeyID:     derivedKeyID,
		PublicKey: pub,
		RevokedAt: revokedAt,
	}, dag.VerifyOptions{
		Mode:             dag.VerifyModeHistorical,
		ServerReceivedAt: &receivedAt,
	}); verifyErr != nil {
		code, msg := extractDomainError(verifyErr)
		if code == "" {
			code = dag.ErrCodeInvalidSignature
		}
		return newExitError(1, code, fmt.Sprintf("verificación criptográfica local falló: %s", msg), verifyErr)
	}

	keyRevoked := serverReport.KeyRevoked || revokedAt != nil
	res := verifyRemoteCommitResultJSON{
		OK:                      true,
		Mode:                    "remote_commit",
		Valid:                   true,
		CommitHash:              commitDetail.CommitHash,
		RepoTreeHash:            commitDetail.RepoTreeHash,
		SignerType:              commitDetail.SignerType,
		SignerKeyID:             commitDetail.SignerKeyID,
		KeyRevoked:              keyRevoked,
		ServerVerified:          true,
		ClientSignatureVerified: true,
		ServerReceivedAt:        receivedAt,
		DocumentsVerified:       serverReport.DocumentsVerified,
	}
	if rootOpts.jsonOutput {
		return writeJSONOrErr(cmd, res)
	}
	w := cmd.OutOrStdout()
	_, _ = fmt.Fprintln(w, "[OK] Doble verificación remota exitosa (servidor + Ed25519 independiente en cliente).")
	_, _ = fmt.Fprintf(w, "commit_hash:      %s\n", res.CommitHash)
	_, _ = fmt.Fprintf(w, "repo_tree_hash:   %s\n", res.RepoTreeHash)
	_, _ = fmt.Fprintf(w, "Firmante:         %s (%s)\n", res.SignerType, res.SignerKeyID)
	_, _ = fmt.Fprintf(w, "Clave revocada:   %v\n", res.KeyRevoked)
	_, _ = fmt.Fprintf(w, "Documentos verif: %d\n", res.DocumentsVerified)
	return nil
}
