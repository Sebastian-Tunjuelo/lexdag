package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRF7_SeedCommandGuard(t *testing.T) {
	t.Run("RF-7: lexdagd seed aborta sin LEXDAG_ALLOW_DEMO_SEED=true antes de tocar BD o S3", func(t *testing.T) {
		getenv := func(k string) string {
			if k == "LEXDAG_ALLOW_DEMO_SEED" {
				return "false"
			}
			return ""
		}
		var out bytes.Buffer
		err := RunSeedCommand(context.Background(), nil, getenv, &out)
		if err == nil || !strings.Contains(err.Error(), "LEXDAG_ALLOW_DEMO_SEED") {
			t.Fatalf("esperaba error por guardia LEXDAG_ALLOW_DEMO_SEED, obtuve: %v", err)
		}
	})

	t.Run("RF-7: lexdagd seed rechaza LEXDAG_SEED_PASSWORD menor a 12 caracteres", func(t *testing.T) {
		getenv := func(k string) string {
			switch k {
			case "LEXDAG_ALLOW_DEMO_SEED":
				return "true"
			case "LEXDAG_SEED_PASSWORD":
				return "corta123"
			default:
				return ""
			}
		}
		var out bytes.Buffer
		err := RunSeedCommand(context.Background(), nil, getenv, &out)
		if err == nil || !strings.Contains(err.Error(), "LEXDAG_SEED_PASSWORD") {
			t.Fatalf("esperaba error por longitud de contraseña seed, obtuve: %v", err)
		}
	})
}
