package mcpserver

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	uriRepos         = "lexdag://repos"
	tmplBranchTree   = "lexdag://repos/{repoRef}/branches/{branch}/tree"
	tmplBranchDoc    = "lexdag://repos/{repoRef}/branches/{branch}/documents/{docKey}"
	tmplBranchRules  = "lexdag://repos/{repoRef}/branches/{branch}/rules"
)

func registerResources(srv *mcp.Server, backend Backend) {
	srv.AddResource(&mcp.Resource{
		URI:         uriRepos,
		Name:        "repos",
		Title:       "Repositorios activos",
		Description: "Lista en JSON de repositorios activos de la organización autenticada.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return instrumentResourceRead(ctx, uriRepos, func(ctx context.Context) (*mcp.ReadResourceResult, error) {
			uri := req.Params.URI
			if uri != uriRepos {
				return nil, mcp.ResourceNotFoundError(uri)
			}
			repos, err := backend.ListRepos(ctx)
			if err != nil {
				if isNotFoundToolError(err) {
					return nil, mcp.ResourceNotFoundError(uri)
				}
				return nil, err
			}
			raw, err := json.MarshalIndent(map[string]any{"items": repos}, "", "  ")
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      uri,
					MIMEType: "application/json",
					Text:     string(raw),
				}},
			}, nil
		})
	})

	handler := func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return readTemplateResource(ctx, backend, req.Params.URI)
	}

	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: tmplBranchTree,
		Name:        "branch_tree",
		Title:       "Tree manifest de rama",
		Description: "Manifiesto JSON del árbol de documentos en HEAD de una rama.",
		MIMEType:    "application/json",
	}, handler)

	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: tmplBranchDoc,
		Name:        "branch_document",
		Title:       "Documento contractual canónico",
		Description: "Contenido Markdown canónico completo delimitado como dato no confiable.",
		MIMEType:    "text/markdown",
	}, handler)

	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: tmplBranchRules,
		Name:        "branch_rules",
		Title:       "Reglas interdocumento (.lexdag/rules.yaml)",
		Description: "Archivo .lexdag/rules.yaml vigente en HEAD delimitado como dato no confiable.",
		MIMEType:    "text/yaml",
	}, handler)
}

func readTemplateResource(ctx context.Context, backend Backend, rawURI string) (*mcp.ReadResourceResult, error) {
	u, err := url.Parse(rawURI)
	if err != nil || u.Scheme != "lexdag" || u.Host != "repos" || u.RawQuery != "" || u.Fragment != "" {
		return nil, mcp.ResourceNotFoundError(rawURI)
	}
	trimmed := strings.TrimPrefix(u.EscapedPath(), "/")
	if trimmed == "" || strings.Contains(trimmed, `\`) {
		return nil, mcp.ResourceNotFoundError(rawURI)
	}
	parts := strings.Split(trimmed, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, mcp.ResourceNotFoundError(rawURI)
		}
	}

	// Esperado:
	//   {repoRef}/branches/{branch}/tree                  (len 4)
	//   {repoRef}/branches/{branch}/rules                 (len 4)
	//   {repoRef}/branches/{branch}/documents/{docKey}    (len 5)
	if len(parts) < 4 || parts[1] != "branches" {
		return nil, mcp.ResourceNotFoundError(rawURI)
	}
	repoRef, err := url.PathUnescape(parts[0])
	if err != nil || repoRef == "" || repoRef == "." || repoRef == ".." || strings.Contains(repoRef, "..") || strings.ContainsAny(repoRef, `/\`) {
		return nil, mcp.ResourceNotFoundError(rawURI)
	}
	branch, err := url.PathUnescape(parts[2])
	if err != nil || !isValidBranchSegment(branch) {
		return nil, mcp.ResourceNotFoundError(rawURI)
	}

	repoID, err := backend.ResolveRepoID(ctx, repoRef)
	if err != nil {
		if isNotFoundToolError(err) || isInvalidArgsToolError(err) {
			return nil, mcp.ResourceNotFoundError(rawURI)
		}
		return nil, err
	}

	switch {
	case len(parts) == 4 && parts[3] == "tree":
		return instrumentResourceRead(ctx, tmplBranchTree, func(ctx context.Context) (*mcp.ReadResourceResult, error) {
			tree, err := backend.GetBranchTree(ctx, repoID, branch)
			if err != nil {
				if isNotFoundToolError(err) {
					return nil, mcp.ResourceNotFoundError(rawURI)
				}
				return nil, err
			}
			docs := make([]TreeDocumentMeta, len(tree.Documents))
			for i, d := range tree.Documents {
				d.Title = WrapUntrustedContractData("doc_title", d.DocKey, "", d.Title)
				docs[i] = d
			}
			tree.Documents = docs
			raw, err := json.MarshalIndent(tree, "", "  ")
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      rawURI,
					MIMEType: "application/json",
					Text:     string(raw),
				}},
			}, nil
		})

	case len(parts) == 4 && parts[3] == "rules":
		return instrumentResourceRead(ctx, tmplBranchRules, func(ctx context.Context) (*mcp.ReadResourceResult, error) {
			rules, err := backend.GetBranchRules(ctx, repoID, branch)
			if err != nil {
				if isNotFoundToolError(err) {
					return nil, mcp.ResourceNotFoundError(rawURI)
				}
				return nil, err
			}
			wrapped := WrapUntrustedContractData("rules", ".lexdag/rules.yaml", "", rules.RulesYAML)
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      rawURI,
					MIMEType: "text/yaml",
					Text:     wrapped,
				}},
			}, nil
		})

	case len(parts) == 5 && parts[3] == "documents":
		return instrumentResourceRead(ctx, tmplBranchDoc, func(ctx context.Context) (*mcp.ReadResourceResult, error) {
			docKey, err := url.PathUnescape(parts[4])
			if err != nil || !docKeyRe.MatchString(docKey) {
				return nil, mcp.ResourceNotFoundError(rawURI)
			}
			doc, err := backend.GetBranchDocument(ctx, repoID, branch, docKey)
			if err != nil {
				if isNotFoundToolError(err) {
					return nil, mcp.ResourceNotFoundError(rawURI)
				}
				return nil, err
			}
			wrapped := WrapUntrustedContractData("document", doc.DocKey, "", doc.RawMarkdown)
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      rawURI,
					MIMEType: "text/markdown",
					Text:     wrapped,
				}},
			}, nil
		})

	default:
		return nil, mcp.ResourceNotFoundError(rawURI)
	}
}
