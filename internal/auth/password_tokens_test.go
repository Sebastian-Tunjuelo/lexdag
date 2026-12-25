package auth

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
)

func TestRF2_PasswordHasherAndTokens(t *testing.T) {
	t.Run("RF-2: Argon2id formato PHC, sal aleatoria y verificacion en tiempo constante", func(t *testing.T) {
		h, err := NewPasswordHasher(Argon2Config{
			MemoryKiB:     32768,
			Time:          2,
			Threads:       1,
			SaltLength:    16,
			KeyLength:     32,
			MaxConcurrent: 2,
			AcquireWait:   2 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewPasswordHasher: %v", err)
		}

		ctx := context.Background()
		hash1, err := h.Hash(ctx, "clave-segura-123")
		if err != nil {
			t.Fatalf("Hash 1: %v", err)
		}
		hash2, err := h.Hash(ctx, "clave-segura-123")
		if err != nil {
			t.Fatalf("Hash 2: %v", err)
		}

		if !strings.HasPrefix(hash1, "$argon2id$v=19$m=32768,t=2,p=1$") {
			t.Fatalf("formato PHC inesperado: %s", hash1)
		}
		if hash1 == hash2 {
			t.Fatal("dos hashes de la misma contraseña deben diferir por sal aleatoria")
		}

		ok, err := h.Verify(ctx, "clave-segura-123", hash1)
		if err != nil || !ok {
			t.Fatalf("Verify válida falló: ok=%v err=%v", ok, err)
		}
		ok, err = h.Verify(ctx, "otra-clave", hash1)
		if err != nil || ok {
			t.Fatalf("Verify inválida debía devolver (false, nil), obtuve ok=%v err=%v", ok, err)
		}

		for _, bad := range []string{"", "plaintext", "$argon2i$v=19$m=32768,t=2,p=1$aaa$bbb", "$argon2id$v=19$m=999999999,t=2,p=1$aaaaaaaaaaaaaaaa$bbbbbbbbbbbbbbbb"} {
			ok, err = h.Verify(ctx, "clave-segura-123", bad)
			if err != nil || ok {
				t.Fatalf("Verify debía rechazar PHC corrupto %q: ok=%v err=%v", bad, ok, err)
			}
		}

		if err := h.VerifyDummy(ctx, "cualquiera"); err != nil {
			t.Fatalf("VerifyDummy falló: %v", err)
		}
	})

	t.Run("RF-2: Semaforo limita concurrencia de Argon2id y devuelve ErrHasherBusy al expirar", func(t *testing.T) {
		h, err := NewPasswordHasher(Argon2Config{
			MemoryKiB:     8192,
			Time:          1,
			Threads:       1,
			MaxConcurrent: 2,
			AcquireWait:   40 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewPasswordHasher: %v", err)
		}

		// Ocupar las 2 ranuras del semáforo manualmente para verificar rechazo determinístico (503).
		h.sem <- struct{}{}
		h.sem <- struct{}{}

		start := time.Now()
		_, busyErr := h.Hash(context.Background(), "pass")
		if !errors.Is(busyErr, ErrHasherBusy) {
			t.Fatalf("esperaba ErrHasherBusy cuando el semáforo está lleno, obtuve %v", busyErr)
		}
		var ae *Error
		if !errors.As(busyErr, &ae) || ae.Status != 503 {
			t.Fatalf("ErrHasherBusy debe mapear a 503, obtuve %v", busyErr)
		}
		if time.Since(start) < 30*time.Millisecond {
			t.Fatal("AcquireWait no se respetó")
		}

		// Contexto cancelado también retorna ErrHasherBusy inmediatamente.
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := h.Hash(canceledCtx, "pass"); !errors.Is(err, ErrHasherBusy) {
			t.Fatalf("contexto cancelado debía devolver ErrHasherBusy, obtuve %v", err)
		}

		// Liberar y comprobar carga concurrente real.
		<-h.sem
		<-h.sem

		var running, maxSeen atomic.Int32
		var wg sync.WaitGroup
		hReal, err := NewPasswordHasher(Argon2Config{
			MemoryKiB:     8192,
			Time:          1,
			Threads:       1,
			MaxConcurrent: 2,
			AcquireWait:   10 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewPasswordHasher real: %v", err)
		}
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := hReal.acquire(context.Background()); err != nil {
					t.Errorf("acquire falló: %v", err)
					return
				}
				cur := running.Add(1)
				for {
					prev := maxSeen.Load()
					if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(15 * time.Millisecond)
				running.Add(-1)
				hReal.release()
			}()
		}
		wg.Wait()
		if maxSeen.Load() > 2 {
			t.Fatalf("se superó MaxConcurrent=2: maxSeen=%d", maxSeen.Load())
		}
	})

	t.Run("RF-2: Generacion de tokens opacos y PATs lxd_pat_ / lxd_agt_ con SHA-256 de 32 bytes", func(t *testing.T) {
		raw1, hash1, err := GenerateOpaqueToken()
		if err != nil {
			t.Fatalf("GenerateOpaqueToken 1: %v", err)
		}
		raw2, hash2, err := GenerateOpaqueToken()
		if err != nil {
			t.Fatalf("GenerateOpaqueToken 2: %v", err)
		}
		if raw1 == raw2 || len(hash1) != 32 || !bytes.Equal(hash1, HashToken(raw1)) || bytes.Equal(hash1, hash2) {
			t.Fatal("tokens opacos o hashes SHA-256 inválidos")
		}

		patRaw, patPrefix, patHash, err := GeneratePAT(governance.TokenKindPersonal)
		if err != nil {
			t.Fatalf("GeneratePAT personal: %v", err)
		}
		if !strings.HasPrefix(patRaw, PATPrefixPersonal) || len(patPrefix) != 12 || patPrefix != patRaw[:12] || len(patHash) != 32 {
			t.Fatalf("PAT personal inválido: prefix=%q rawLen=%d hashLen=%d", patPrefix, len(patRaw), len(patHash))
		}
		if !bytes.Equal(patHash, HashToken(patRaw)) {
			t.Fatal("patHash no coincide con HashToken(patRaw)")
		}

		agtRaw, agtPrefix, agtHash, err := GeneratePAT(governance.TokenKindAgent)
		if err != nil {
			t.Fatalf("GeneratePAT agent: %v", err)
		}
		if !strings.HasPrefix(agtRaw, PATPrefixAgent) || len(agtPrefix) != 12 || agtPrefix != agtRaw[:12] || len(agtHash) != 32 {
			t.Fatalf("PAT agent inválido: prefix=%q rawLen=%d hashLen=%d", agtPrefix, len(agtRaw), len(agtHash))
		}

		if _, _, _, err := GeneratePAT("unknown"); err == nil {
			t.Fatal("GeneratePAT debía rechazar tipo desconocido")
		}
	})
}
