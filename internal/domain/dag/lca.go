package dag

import (
	"fmt"
	"sort"
	"strings"
)

// CommitGraph expone los padres directos de cada confirmación para recorridos LCA en Go puro.
type CommitGraph interface {
	Parents(commitHash string) ([]string, bool)
}

// MemoryCommitGraph es una implementación en memoria de CommitGraph.
type MemoryCommitGraph map[string][]string

// Parents devuelve los padres directos de commitHash y si el commit existe en el grafo.
func (g MemoryCommitGraph) Parents(commitHash string) ([]string, bool) {
	parents, ok := g[commitHash]
	return parents, ok
}

const (
	colorUnvisited uint8 = 0
	colorVisiting  uint8 = 1
	colorVisited   uint8 = 2
)

// collectAncestors ejecuta un DFS iterativo de 3 colores sobre el grafo de confirmaciones
// para validar aciclicidad y existencia de padres en O(V + E) sin riesgo de stack overflow.
func collectAncestors(graph CommitGraph, start string) (map[string][]string, error) {
	if start == "" {
		return nil, newDomainError(ErrCodeInvalidCommitGraph, "hash de confirmación vacío", nil)
	}

	type frame struct {
		node    string
		parents []string
		nextIdx int
	}

	colors := make(map[string]uint8)
	adj := make(map[string][]string)

	startParents, ok := graph.Parents(start)
	if !ok {
		return nil, newDomainError(ErrCodeInvalidCommitGraph, fmt.Sprintf("confirmación ausente en el grafo: %q", start), nil)
	}
	colors[start] = colorVisiting
	adj[start] = startParents
	stack := []frame{{node: start, parents: startParents}}

	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.nextIdx >= len(top.parents) {
			colors[top.node] = colorVisited
			stack = stack[:len(stack)-1]
			continue
		}

		p := top.parents[top.nextIdx]
		top.nextIdx++

		if p == "" {
			return nil, newDomainError(ErrCodeInvalidCommitGraph, fmt.Sprintf("padre vacío en confirmación %q", top.node), nil)
		}

		switch colors[p] {
		case colorVisiting:
			return nil, newDomainError(ErrCodeInvalidCommitGraph, fmt.Sprintf("ciclo detectado en el grafo de confirmaciones (%q -> %q)", top.node, p), nil)
		case colorVisited:
			continue
		default:
			pParents, pOK := graph.Parents(p)
			if !pOK {
				return nil, newDomainError(ErrCodeInvalidCommitGraph, fmt.Sprintf("confirmación padre ausente en el grafo: %q (referenciada por %q)", p, top.node), nil)
			}
			colors[p] = colorVisiting
			adj[p] = pParents
			stack = append(stack, frame{node: p, parents: pParents})
		}
	}

	return adj, nil
}

// FindLCA determina el único ancestro común más bajo entre hashA y hashB en O(V + E).
// Rechaza grafos inválidos o con ciclos (INVALID_COMMIT_GRAPH), historias desconectadas
// (NO_COMMON_ANCESTOR) y casos criss-cross con múltiples ancestros maximales (MULTIPLE_LCA_DETECTED).
func FindLCA(graph CommitGraph, hashA, hashB string) (string, error) {
	if graph == nil {
		return "", newDomainError(ErrCodeInvalidCommitGraph, "grafo de confirmaciones nulo", nil)
	}
	if hashA == "" || hashB == "" {
		return "", newDomainError(ErrCodeInvalidCommitGraph, "hash de confirmación vacío", nil)
	}

	ancA, err := collectAncestors(graph, hashA)
	if err != nil {
		return "", err
	}
	if hashA == hashB {
		return hashA, nil
	}

	ancB, err := collectAncestors(graph, hashB)
	if err != nil {
		return "", err
	}

	common := make(map[string]struct{})
	for h := range ancA {
		if _, inB := ancB[h]; inB {
			common[h] = struct{}{}
		}
	}
	if len(common) == 0 {
		return "", newDomainError(
			ErrCodeNoCommonAncestor,
			fmt.Sprintf("las confirmaciones %q y %q no comparten ningún ancestro común", hashA, hashB),
			nil,
		)
	}

	// En un DAG, un ancestro común no es maximal si y solo si existe otro ancestro común
	// que lo alcanza en un paso (es decir, es padre directo de algún nodo en common).
	dominated := make(map[string]struct{})
	for h := range common {
		for _, p := range ancA[h] {
			if _, isCommon := common[p]; isCommon {
				dominated[p] = struct{}{}
			}
		}
	}

	lcas := make([]string, 0, len(common)-len(dominated))
	for h := range common {
		if _, isDom := dominated[h]; !isDom {
			lcas = append(lcas, h)
		}
	}
	sort.Strings(lcas)

	if len(lcas) == 1 {
		return lcas[0], nil
	}
	return "", newDomainError(
		ErrCodeMultipleLCADetected,
		fmt.Sprintf("múltiples ancestros comunes detectados entre %q y %q: %s", hashA, hashB, strings.Join(lcas, ", ")),
		nil,
	)
}
