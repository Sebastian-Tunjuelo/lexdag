package pr

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestRF4_PRMergeMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	prevMP := otel.GetMeterProvider()
	otel.SetMeterProvider(mp)
	defer func() {
		otel.SetMeterProvider(prevMP)
		_ = mp.Shutdown(context.Background())
	}()

	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "gate_blocked", err: &Error{Code: "MERGE_GATE_BLOCKED"}, want: "gate_blocked"},
		{name: "conflict", err: &Error{Code: "MERGE_CONFLICT"}, want: "conflict"},
		{name: "non_fast_forward", err: &Error{Code: "NON_FAST_FORWARD"}, want: "non_fast_forward"},
		{name: "other_pr_error", err: &Error{Code: "NOT_FOUND"}, want: ""},
		{name: "generic_error", err: errors.New("db down"), want: ""},
	}
	for _, tc := range cases {
		if got := classifyPRMergeErr(tc.err); got != tc.want {
			t.Fatalf("%s: esperaba %q, obtuve %q", tc.name, tc.want, got)
		}
	}

	ctx := context.Background()
	recordPRMergeOutcome(ctx, "merged")
	recordPRMergeOutcome(ctx, "gate_blocked")

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("reader.Collect: %v", err)
	}

	found := false
	seenOutcomes := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "lexdag_pr_merges_total" {
				continue
			}
			found = true
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("tipo inesperado para %s: %T", m.Name, m.Data)
			}
			for _, dp := range sum.DataPoints {
				val, ok := dp.Attributes.Value(attribute.Key("outcome"))
				if !ok {
					t.Fatalf("falta etiqueta outcome en %s", m.Name)
				}
				seenOutcomes[val.AsString()] += dp.Value
			}
		}
	}
	if !found {
		t.Fatal("no se encontró métrica lexdag_pr_merges_total")
	}
	if seenOutcomes["merged"] != 1 || seenOutcomes["gate_blocked"] != 1 {
		t.Fatalf("conteos inesperados en lexdag_pr_merges_total: %v", seenOutcomes)
	}
}
