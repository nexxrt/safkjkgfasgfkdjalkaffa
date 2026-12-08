package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"hypercord/server/internal/modules"
)

type apiVersionCorpusCase struct {
	Name     string          `json:"name"`
	Version  json.RawMessage `json:"api_version"`
	Accepted bool            `json:"accepted"`
}

func TestSharedSDKAPIVersionContract(t *testing.T) {
	raw, err := os.ReadFile("../../../plugins/sdk/fixtures/api-version.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Manifest map[string]any         `json:"manifest"`
		Cases    []apiVersionCorpusCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	srv, handler := newTestServer(t, 4)
	token := createTestSession(t, srv, "api-contract-admin", "admin")
	server := httptest.NewServer(handler)
	defer server.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	request := func(t *testing.T, method, path string, body any) int {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	for i, c := range corpus.Cases {
		t.Run(c.Name, func(t *testing.T) {
			id := fmt.Sprintf("community.api-contract-%d", i)
			m := make(map[string]any)
			for k, v := range corpus.Manifest {
				m[k] = v
			}
			m["id"] = id
			if c.Version != nil {
				m["api_version"] = c.Version
			}
			want := http.StatusBadRequest
			if c.Accepted {
				want = http.StatusCreated
			}
			if got := request(t, http.MethodPost, "/api/modules", m); got != want {
				t.Fatalf("install status=%d want=%d", got, want)
			}
			rec, err := srv.store.GetModule(id)
			if !c.Accepted {
				if !errors.Is(err, modules.ErrModuleNotFound) {
					t.Fatalf("rejected manifest lookup: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			m["api_version"] = "2.01"
			if got := request(t, http.MethodPut, "/api/modules/"+id, m); got != http.StatusBadRequest {
				t.Fatalf("invalid update status=%d", got)
			}
			after, err := srv.store.GetModule(id)
			if err != nil || !reflect.DeepEqual(rec, after) {
				t.Fatal("rejected update modified persisted module")
			}
		})
	}
	// Previously accepted malformed versions must retain their persisted record.
	t.Run("restore-incompatible-retained", func(t *testing.T) {
		m := modules.Manifest{
			ID: "community.api-legacy", Name: "Legacy fixture", Version: "1.0.0",
			Kind: modules.KindClient, APIVersion: "2.0+build",
			Entrypoints: modules.Entrypoints{Client: &modules.ClientEntrypoint{Slot: "modal", ViewType: "declarative"}},
		}
		manifest, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		row := modules.PersistedModule{
			ModuleID: m.ID, Kind: string(m.Kind), Version: m.Version, Enabled: true,
			ManifestJSON: string(manifest), SettingsJSON: "{}", InstalledBy: "synthetic", InstalledAt: 1, UpdatedAt: 1,
		}
		if err := srv.store.UpsertModule(row); err != nil {
			t.Fatal(err)
		}
		before, err := srv.store.GetModule(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		reg := modules.NewRegistry(srv.store, nil)
		if err := reg.Bootstrap(context.Background()); err != nil {
			t.Fatal(err)
		}
		state, err := reg.Get(m.ID)
		if err != nil || state.Status != "error" || state.Enabled {
			t.Fatalf("incompatible restored state: status=%q enabled=%v err=%v", state.Status, state.Enabled, err)
		}
		after, err := srv.store.GetModule(m.ID)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal("restore changed original incompatible record")
		}
	})
}
