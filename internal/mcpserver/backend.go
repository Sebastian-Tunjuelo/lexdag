package mcpserver

import "context"

// Backend abstrae el acceso a lexdag (DirectBackend en /mcp y RemoteBackend en stdio).
type Backend interface {
	ListRepos(ctx context.Context) ([]RepoInfo, error)
	ResolveRepoID(ctx context.Context, repoRef string) (string, error)
	GetBranchTree(ctx context.Context, repoID, branch string) (TreeManifest, error)
	GetBranchDocument(ctx context.Context, repoID, branch, docKey string) (DocumentSnapshot, error)
	GetBranchRules(ctx context.Context, repoID, branch string) (RulesSnapshot, error)
	GetDocumentBlame(ctx context.Context, repoID, branch, docKey, clauseID string, limit int) (BlameReport, error)
	SearchClauses(ctx context.Context, repoID string, in SearchInput) (SearchOutput, error)
	CreateBranch(ctx context.Context, repoID, name, fromBranch string) (BranchInfo, error)
	CreateCommit(ctx context.Context, repoID, branch string, in CommitInput) (CommitResult, error)
	OpenPR(ctx context.Context, repoID string, in OpenPRInput) (PRDetail, error)
	GetPRStatus(ctx context.Context, repoID, prID string) (PRStatusBundle, error)
	CreateClauseRefEvidence(ctx context.Context, repoID string, in ClauseRefEvidenceInput) (EvidenceInfo, error)
	AddPRCitation(ctx context.Context, repoID, prID string, in AddCitationInput) (CitationInfo, error)
}
