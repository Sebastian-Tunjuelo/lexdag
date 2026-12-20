package dag

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

func buildSyntheticContract(n, mutateIdx int, moveFirstToEnd bool) []byte {
	var b strings.Builder
	b.WriteString("---\ndoc_key: bench-doc\ntitle: Benchmark\ndoc_type: sla\nterms:\n  uptime_pct:\n    value: \"99.9\"\n    unit: percent\n---\n")

	order := make([]int, n)
	for i := range n {
		order[i] = i
	}
	if moveFirstToEnd && n > 1 {
		first := order[0]
		copy(order, order[1:])
		order[n-1] = first
	}

	for pos, idx := range order {
		fmt.Fprintf(&b, "## %d. Cláusula %d {#clausula-%d}\n\n", pos+1, idx+1, idx+1)
		if idx == mutateIdx {
			fmt.Fprintf(&b, "Contenido modificado de la cláusula %d con obligaciones verificables.\n\n", idx+1)
		} else {
			fmt.Fprintf(&b, "Contenido estándar de la cláusula %d con obligaciones verificables.\n\n", idx+1)
		}
	}
	return []byte(b.String())
}

func runParseHashDiffBench(b *testing.B, n int) {
	rawA := buildSyntheticContract(n, -1, false)
	rawB := buildSyntheticContract(n, n/2, true)
	b.ReportAllocs()
	b.ResetTimer()

	for b.Loop() {
		docA, err := clause.ParseDocument(rawA)
		if err != nil {
			b.Fatal(err)
		}
		docB, err := clause.ParseDocument(rawB)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := DiffDocuments(docA, docB); err != nil {
			b.Fatal(err)
		}
	}
}

func runThreeWayMergeBench(b *testing.B, n int) {
	base, err := clause.ParseDocument(buildSyntheticContract(n, -1, false))
	if err != nil {
		b.Fatal(err)
	}
	ours, err := clause.ParseDocument(buildSyntheticContract(n, -1, true))
	if err != nil {
		b.Fatal(err)
	}
	theirs, err := clause.ParseDocument(buildSyntheticContract(n, n/2, false))
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()

	for b.Loop() {
		res, err := ThreeWayMerge(base, ours, theirs)
		if err != nil {
			b.Fatal(err)
		}
		if res.HasConflicts() {
			b.Fatalf("merge de benchmark no debía producir conflictos: %+v", res.Conflicts)
		}
	}
}

func BenchmarkParseHashDiff1000Clauses(b *testing.B) {
	runParseHashDiffBench(b, 1000)
}

func BenchmarkParseHashDiff10000Clauses(b *testing.B) {
	runParseHashDiffBench(b, 10000)
}

func BenchmarkThreeWayMerge1000Clauses(b *testing.B) {
	runThreeWayMergeBench(b, 1000)
}

func BenchmarkThreeWayMerge10000Clauses(b *testing.B) {
	runThreeWayMergeBench(b, 10000)
}
