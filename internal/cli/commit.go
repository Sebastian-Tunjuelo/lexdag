package cli

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

func newCommitCmd(rootOpts *rootOptions) *cobra.Command {
	var branch string
	var message string
	var sign bool
	var keyPath string
	var deletedKeys []string
	var rulesPath string
	var deleteRules bool

	cmd := &cobra.Command{
		Use:   "commit --branch <rama> -m <msg> [--sign] [--key <priv.pem>] [--delete <doc_key>...] [--rules <path> | --delete-rules] [rutas...]",
		Short: "Confirma cambios remotos sobre una rama no protegida (CAS, sin push/pull)",
		Long: "Valida localmente los documentos y reglas, consulta GET .../tree para obtener\n" +
			"el estado de hermanos remotos y envía POST .../commits con expected_parent_hash.\n" +
			"Con --sign firma localmente con Ed25519 PKCS#8 PEM; sin --sign firma el servidor.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			branch = strings.TrimSpace(branch)
			if branch == "" {
				return newExitError(2, "INVALID_ARGUMENTS", "Debe indicar la rama destino con --branch <rama>", nil)
			}
			msg := strings.TrimSpace(message)
			if msg == "" {
				return newExitError(2, "INVALID_ARGUMENTS", "Debe indicar un mensaje de confirmación con -m/--message", nil)
			}
			if len(args) == 0 && len(deletedKeys) == 0 && rulesPath == "" && !deleteRules {
				return newExitError(2, "INVALID_ARGUMENTS", "Indique al menos un archivo Markdown, --delete, --rules o --delete-rules", nil)
			}

			// Paso 1: Validar localmente los documentos y reglas antes de llamar al servidor.
			var files []string
			if len(args) > 0 {
				var discErr error
				files, discErr = discoverMarkdownFiles(args)
				if discErr != nil {
					return newExitError(2, "IO_ERROR", discErr.Error(), discErr)
				}
				if len(files) == 0 {
					return newExitError(2, "IO_ERROR", "No se encontraron archivos Markdown en las rutas indicadas", nil)
				}
			}

			docInputs := make([]apiclient.CommitDocumentInput, 0, len(files))
			localHashes := make(map[string]string, len(files))
			seenKeys := make(map[string]string, len(files))
			for _, p := range files {
				display := filepath.ToSlash(p)
				doc, raw, parseErr := readAndParseDocument(p)
				if parseErr != nil {
					return parseErr
				}
				if prev, dup := seenKeys[doc.Meta.DocKey]; dup {
					return newExitError(1, "DUPLICATE_DOC_KEY",
						fmt.Sprintf("%s: doc_key %q duplicado (ya declarado en %s)", display, doc.Meta.DocKey, prev), nil)
				}
				seenKeys[doc.Meta.DocKey] = display
				res, hashErr := dag.HashDocV1(doc)
				if hashErr != nil {
					code, emsg := extractDomainError(hashErr)
					return newExitError(1, code, fmt.Sprintf("%s: %s", display, emsg), hashErr)
				}
				localHashes[doc.Meta.DocKey] = res.DocTreeHash
				docInputs = append(docInputs, apiclient.CommitDocumentInput{
					Markdown: string(clause.Normalize(raw)),
				})
			}

			cleanDeletes := make([]string, 0, len(deletedKeys))
			for _, dk := range deletedKeys {
				trimmed := strings.TrimSpace(dk)
				if trimmed == "" {
					return newExitError(2, "INVALID_ARGUMENTS", "El valor de --delete no puede estar vacío", nil)
				}
				cleanDeletes = append(cleanDeletes, trimmed)
			}

			var rulesYAMLPtr *string
			localRulesHash := ""
			if rulesPath != "" {
				rawRules, readErr := os.ReadFile(rulesPath) // #nosec G304 -- ruta explícita de --rules
				if readErr != nil {
					return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer el archivo de reglas %q: %v", rulesPath, readErr), readErr)
				}
				rs, rErr := dag.ParseRules(rawRules)
				if rErr != nil {
					code, emsg := extractDomainError(rErr)
					if code == "" {
						code = dag.ErrCodeInvalidRulesFile
					}
					return newExitError(1, code, fmt.Sprintf("%s: %s", filepath.ToSlash(rulesPath), emsg), rErr)
				}
				normRules := string(clause.Normalize(rawRules))
				rulesYAMLPtr = &normRules
				localRulesHash = dag.HashRulesV1(rs)
			}

			// Paso 2: Resolver contexto remoto y obtener el tree manifest vigente.
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}

			var privKey ed25519.PrivateKey
			if sign {
				resolvedKeyPath := firstNonEmpty(keyPath, rootOpts.deps.Getenv("LEXDAG_SIGNING_KEY_FILE"), rc.defaultKeyPath)
				if resolvedKeyPath == "" {
					return newExitError(2, "INVALID_ARGUMENTS", "Con --sign debe indicar --key <priv.pem>, LEXDAG_SIGNING_KEY_FILE o default_key_path en el perfil", nil)
				}
				privKey, err = loadPrivateKeyPKCS8PEM(resolvedKeyPath)
				if err != nil {
					return err
				}
			}

			manifest, err := rc.client.GetBranchTree(cmd.Context(), rc.orgID, repoID, branch)
			if err != nil {
				return mapClientError(err)
			}

			req := apiclient.CreateCommitRequest{
				ExpectedParentHash: manifest.HeadCommitHash,
				Message:            msg,
				Documents:          docInputs,
				DeletedDocKeys:     cleanDeletes,
				RulesYAML:          rulesYAMLPtr,
				DeleteRules:        deleteRules,
			}

			// Paso 3: Si --sign, combinar tree manifest remoto + cambios locales y firmar Ed25519.
			if sign {
				authorID := rc.userID
				if authorID == "" || rc.credentialSource == credSourceEnv {
					me, meErr := rc.client.GetMe(cmd.Context())
					if meErr != nil {
						return mapClientError(meErr)
					}
					authorID = me.UserID
				}

				treeMap := make(map[string]string, len(manifest.Documents)+len(localHashes))
				for _, d := range manifest.Documents {
					treeMap[d.DocKey] = d.DocTreeHash
				}
				for _, dk := range cleanDeletes {
					delete(treeMap, dk)
				}
				for dk, hash := range localHashes {
					treeMap[dk] = hash
				}

				sortedKeys := make([]string, 0, len(treeMap))
				for dk := range treeMap {
					sortedKeys = append(sortedKeys, dk)
				}
				sort.Strings(sortedKeys)

				entries := make([]dag.TreeEntry, 0, len(sortedKeys))
				for _, dk := range sortedKeys {
					entries = append(entries, dag.TreeEntry{
						DocKey:      dk,
						DocTreeHash: treeMap[dk],
					})
				}

				resultingRulesHash := manifest.RulesHash
				switch {
				case deleteRules:
					resultingRulesHash = ""
				case rulesYAMLPtr != nil:
					resultingRulesHash = localRulesHash
				}

				repoTreeHash, hashErr := dag.HashTreeV1(entries, resultingRulesHash)
				if hashErr != nil {
					code, emsg := extractDomainError(hashErr)
					return newExitError(1, code, emsg, hashErr)
				}

				ts := rootOpts.deps.Clock().UTC().Format(time.RFC3339Nano)
				signed, signErr := dag.SignCommit(dag.CommitPayload{
					Version:             dag.HashVersionV1,
					RepoTreeHash:        repoTreeHash,
					ParentHashes:        []string{manifest.HeadCommitHash},
					AuthorID:            authorID,
					TimestampRFC3339UTC: ts,
					Message:             msg,
				}, privKey)
				if signErr != nil {
					code, emsg := extractDomainError(signErr)
					return newExitError(1, code, emsg, signErr)
				}

				req.Signature = &apiclient.CommitSignatureInput{
					Version:             signed.Payload.Version,
					RepoTreeHash:        signed.Payload.RepoTreeHash,
					CommitHash:          signed.CommitHash,
					TimestampRFC3339UTC: signed.Payload.TimestampRFC3339UTC,
					KeyID:               signed.KeyID,
					SignatureHex:        signed.SignatureHex,
				}
			}

			detail, err := rc.client.CreateCommit(cmd.Context(), rc.orgID, repoID, branch, req)
			if err != nil {
				return mapClientError(err)
			}

			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "commit": detail})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Confirmación creada en rama %q.\n", branch)
			_, _ = fmt.Fprintf(w, "commit_hash:    %s\n", detail.CommitHash)
			_, _ = fmt.Fprintf(w, "repo_tree_hash: %s\n", detail.RepoTreeHash)
			_, _ = fmt.Fprintf(w, "Firmante:       %s (%s)\n", detail.SignerType, detail.SignerKeyID)
			_, _ = fmt.Fprintf(w, "Documentos:     %d\n", len(detail.Documents))
			return nil
		},
	}

	cmd.Flags().StringVar(&branch, "branch", "", "Rama destino no protegida")
	cmd.Flags().StringVarP(&message, "message", "m", "", "Mensaje de la confirmación (sin PII)")
	cmd.Flags().BoolVar(&sign, "sign", false, "Firmar localmente la confirmación con Ed25519")
	cmd.Flags().StringVar(&keyPath, "key", "", "Ruta a la clave privada Ed25519 PKCS#8 PEM")
	cmd.Flags().StringArrayVar(&deletedKeys, "delete", nil, "doc_key a eliminar explícitamente (repetible)")
	cmd.Flags().StringVar(&rulesPath, "rules", "", "Ruta al archivo .lexdag/rules.yaml a publicar")
	cmd.Flags().BoolVar(&deleteRules, "delete-rules", false, "Eliminar .lexdag/rules.yaml del árbol remoto")
	cmd.MarkFlagsMutuallyExclusive("rules", "delete-rules")
	_ = cmd.MarkFlagRequired("branch")
	_ = cmd.MarkFlagRequired("message")
	return cmd
}

func loadPrivateKeyPKCS8PEM(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- ruta explícita de --key / LEXDAG_SIGNING_KEY_FILE
	if err != nil {
		return nil, newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer la clave privada %q: %v", path, err), err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("El archivo de clave privada %q no contiene un bloque PEM válido", path), nil)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("No se pudo parsear la clave privada PKCS#8 %q", path), err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, newExitError(1, dag.ErrCodeInvalidSignature, fmt.Sprintf("La clave privada %q no es de tipo Ed25519", path), nil)
	}
	return priv, nil
}
