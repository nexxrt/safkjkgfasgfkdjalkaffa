package api

import (
	"bytes"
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

func TestSharedSDKClientJSONShapes(t *testing.T) {
	raw, err := os.ReadFile("../../../plugins/sdk/fixtures/client-json-shapes.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name     string         `json:"name"`
			Manifest map[string]any `json:"manifest"`
			Accepted bool           `json:"accepted"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	srv, handler := newTestServer(t, 4)
	token := createTestSession(t, srv, "shape-admin", "admin")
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
	// Keep a valid installed module as an update-denial control.
	const control = "community.shape-control"
	valid := modules.Manifest{
		ID: control, Name: "Shape control", Version: "1.0.0",
		Kind: modules.KindClient, APIVersion: modules.CoreAPIVersion,
		Entrypoints: modules.Entrypoints{Client: &modules.ClientEntrypoint{Slot: "modal", ViewType: "declarative"}},
	}
	if got := request(t, http.MethodPost, "/api/modules", valid); got != http.StatusCreated {
		t.Fatalf("control install = %d", got)
	}
	before, err := srv.store.GetModule(control)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range corpus.Cases {
		t.Run(c.Name, func(t *testing.T) {
			id := fmt.Sprintf("community.shape-probe-%d", i)
			c.Manifest["id"] = id
			want := http.StatusBadRequest
			if c.Accepted {
				want = http.StatusCreated
			}
			if got := request(t, http.MethodPost, "/api/modules", c.Manifest); got != want {
				t.Fatalf("install status=%d want=%d", got, want)
			}
			_, err := srv.store.GetModule(id)
			if c.Accepted {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, modules.ErrModuleNotFound) {
				t.Fatalf("rejected manifest lookup: %v", err)
			}
			c.Manifest["id"] = control
			if got := request(t, http.MethodPut, "/api/modules/"+control, c.Manifest); got != http.StatusBadRequest {
				t.Fatalf("invalid update status=%d", got)
			}
			after, err := srv.store.GetModule(control)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("rejected update modified stored module")
			}
		})
	}
}
