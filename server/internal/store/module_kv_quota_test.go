package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hypercord/server/internal/modules"
)

func TestAtomicModuleKVQuotaKeysBytesAndConcurrency(t *testing.T) {
	// HC-24 / ARCH-11: verify atomic SQLite enforcement of key cap (256), aggregate 1 MiB byte budget,
	// update-delta accounting, concurrent insert safety, and fail-closed on DB error.
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	seedMod := func(id string) {
		if err := st.UpsertModule(modules.PersistedModule{
			ModuleID:     id,
			Kind:         "server",
			Version:      "1.0.0",
			Enabled:      true,
			ManifestJSON: `{}`,
			SettingsJSON: `{}`,
			InstalledAt:  time.Now().Unix(),
			UpdatedAt:    time.Now().Unix(),
		}); err != nil {
			t.Fatalf("seed module %s: %v", id, err)
		}
	}

	// 1. Concurrent 280 inserts into one module: strictly capped at MaxModuleKVKeys (256).
	seedMod("mod.keycap")
	var wg sync.WaitGroup
	var okCount, quotaCount atomic.Int32
	start := make(chan struct{})
	for i := 0; i < 280; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			err := st.SetModuleKVWithQuota(modules.KVEntry{
				ModuleID:  "mod.keycap",
				Scope:     "global",
				Key:       fmt.Sprintf("k-%03d", idx),
				Value:     json.RawMessage(`"v"`),
				UpdatedBy: "u-admin",
				UpdatedAt: time.Now().Unix(),
			}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes)
			if err == nil {
				okCount.Add(1)
			} else if errors.Is(err, modules.ErrKVQuotaExceeded) {
				quotaCount.Add(1)
			} else {
				t.Errorf("unexpected error on concurrent insert %d: %v", idx, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if okCount.Load() != modules.MaxModuleKVKeys || quotaCount.Load() != 280-modules.MaxModuleKVKeys {
		t.Fatalf("expected exactly %d successes and %d quota rejections, got ok=%d quota=%d",
			modules.MaxModuleKVKeys, 280-modules.MaxModuleKVKeys, okCount.Load(), quotaCount.Load())
	}
	cnt, err := st.CountModuleKV("mod.keycap")
	if err != nil || cnt != modules.MaxModuleKVKeys {
		t.Fatalf("stored key count = %d (err=%v), want %d", cnt, err, modules.MaxModuleKVKeys)
	}

	// 2. Aggregate 1 MiB byte budget across keys + update-delta accounting.
	seedMod("mod.bytecap")
	chunk64K := json.RawMessage(`"` + strings.Repeat("x", 64*1024-2) + `"`) // exactly 65536 bytes
	for i := 0; i < 16; i++ {
		if err := st.SetModuleKVWithQuota(modules.KVEntry{
			ModuleID: "mod.bytecap", Scope: "global", Key: fmt.Sprintf("b-%02d", i),
			Value: chunk64K, UpdatedBy: "u-admin", UpdatedAt: 1,
		}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes); err != nil {
			t.Fatalf("insert 64 KiB chunk %d failed: %v", i, err)
		}
	}
	// 17th 1-byte key exceeds 1 MiB -> must fail!
	if err := st.SetModuleKVWithQuota(modules.KVEntry{
		ModuleID: "mod.bytecap", Scope: "global", Key: "overflow",
		Value: json.RawMessage(`1`), UpdatedBy: "u-admin", UpdatedAt: 1,
	}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes); !errors.Is(err, modules.ErrKVQuotaExceeded) {
		t.Fatalf("expected ErrKVQuotaExceeded past 1 MiB, got %v", err)
	}
	// Updating an existing 64 KiB key in-place with another 64 KiB value has delta=0 -> MUST succeed!
	chunk64KAlt := json.RawMessage(`"` + strings.Repeat("y", 64*1024-2) + `"`)
	if err := st.SetModuleKVWithQuota(modules.KVEntry{
		ModuleID: "mod.bytecap", Scope: "global", Key: "b-00",
		Value: chunk64KAlt, UpdatedBy: "u-admin", UpdatedAt: 2,
	}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes); err != nil {
		t.Fatalf("in-place equal-size update at quota boundary failed: %v", err)
	}
	// Shrinking b-00 to 10 bytes frees room, then growing it beyond remaining budget fails.
	if err := st.SetModuleKVWithQuota(modules.KVEntry{
		ModuleID: "mod.bytecap", Scope: "global", Key: "b-00",
		Value: json.RawMessage(`"12345678"`), UpdatedBy: "u-admin", UpdatedAt: 3,
	}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes); err != nil {
		t.Fatalf("shrinking update failed: %v", err)
	}
	oversizedUpdate := json.RawMessage(`"` + strings.Repeat("z", 64*1024) + `"`) // 65538 bytes -> 2 bytes over 1 MiB
	if err := st.SetModuleKVWithQuota(modules.KVEntry{
		ModuleID: "mod.bytecap", Scope: "global", Key: "b-00",
		Value: oversizedUpdate, UpdatedBy: "u-admin", UpdatedAt: 4,
	}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes); !errors.Is(err, modules.ErrKVQuotaExceeded) {
		t.Fatalf("expected ErrKVQuotaExceeded growing key over 1 MiB, got %v", err)
	}

	// 3. Fail-closed on DB error: closing DB must return an error, never silently accept.
	_ = st.Close()
	if err := st.SetModuleKVWithQuota(modules.KVEntry{
		ModuleID: "mod.bytecap", Scope: "global", Key: "closed",
		Value: json.RawMessage(`1`), UpdatedBy: "u-admin", UpdatedAt: 5,
	}, modules.MaxModuleKVKeys, modules.MaxModuleKVBytes); err == nil {
		t.Fatal("expected error on closed DB (must fail closed)")
	}
}
