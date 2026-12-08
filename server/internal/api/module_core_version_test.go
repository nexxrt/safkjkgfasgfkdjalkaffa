package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/modules"
)

func TestModuleMinimumProductVersion(t *testing.T) {
	raw, err := os.ReadFile("../../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := strings.TrimSpace(string(raw))
	if modules.CoreProductVersion != version {
		t.Errorf("compiled product version=%q, source VERSION=%q", modules.CoreProductVersion, version)
	}
	srv, handler := newTestServer(t, 4)
	token := createTestSession(t, srv, "minimum-version-admin", "admin")
	// Changing the display version must not grant compatibility to unavailable code.
	srv.cfg.AppVersion = "999.0.0"
	if got := srv.serverVersion(); got != "999.0.0" {
		t.Fatalf("display-version control = %s", got)
	}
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
	for _, tc := range []struct {
		name, minimum string
		want          int
	}{
		{"current", version, http.StatusCreated},
		{"older", "1.0.0", http.StatusCreated},
		{"unspecified", "", http.StatusCreated},
		{"future", "999.0.0", http.StatusBadRequest},
		{"range-expression", "1.0.0 <=999.0.0", http.StatusBadRequest},
		{"malformed", "not-a-version", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modules.Manifest{
				ID: "community.minimum-" + tc.name, Name: "Minimum version fixture",
				Version: "1.0.0", Kind: modules.KindClient, APIVersion: modules.CoreAPIVersion,
				MinCoreVersion: tc.minimum,
				Entrypoints:    modules.Entrypoints{Client: &modules.ClientEntrypoint{Slot: "modal", ViewType: "declarative"}},
			}
			if got := request(t, http.MethodPost, "/api/modules", m); got != tc.want {
				t.Fatalf("install status=%d want=%d", got, tc.want)
			}
			before, err := srv.store.GetModule(m.ID)
			if tc.want == http.StatusBadRequest {
				if !errors.Is(err, modules.ErrModuleNotFound) {
					t.Fatalf("rejected manifest lookup: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var saved modules.Manifest
			if err := json.Unmarshal([]byte(before.ManifestJSON), &saved); err != nil || saved.MinCoreVersion != tc.minimum {
				t.Fatalf("minimum not retained: %v", err)
			}
			m.MinCoreVersion = "999.0.0"
			if got := request(t, http.MethodPut, "/api/modules/"+m.ID, m); got != http.StatusBadRequest {
				t.Fatalf("future update status=%d", got)
			}
			after, err := srv.store.GetModule(m.ID)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("rejected update modified persisted record")
			}
		})
	}
}

func TestBundledModuleVersionsRemainIndependent(t *testing.T) {
	for _, m := range append(modules.BuiltinManifests(), modules.SoundpadManifest()) {
		if m.Version != "2.0.0" || m.MinCoreVersion != "2.0.0" {
			t.Errorf("%s unexpectedly changed package metadata: %s / %s", m.ID, m.Version, m.MinCoreVersion)
		}
	}
}
