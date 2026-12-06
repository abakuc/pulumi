package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testID = "00000000-0000-4000-8000-000000000001"

func testProject() Project {
	return Project{ID: testID, OrganisationID: "org_a", Name: "Payments", ResourceVersion: "1", Phase: "Ready"}
}
func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := New("org_a", "synthetic-token", s.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestExactRetries(t *testing.T) {
	var calls int
	var first string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/capabilities/project_config.create/invoke" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Error("incorrect public request")
		}
		if calls == 1 {
			first = string(b)
		} else if string(b) != first {
			t.Error("retry changed request")
		}
		if calls < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(503)
			return
		}
		json.NewEncoder(w).Encode(testProject())
	})
	p, err := c.Create(context.Background(), "Payments", false, "stable-operation-key")
	if err != nil || p.ID != testID || calls != 3 {
		t.Fatalf("retry failed: %v (%d)", err, calls)
	}
}
func TestDenialAndMissingRemainDistinct(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		missing bool
	}{{401, `{"error":"not_found"}`, false}, {403, `{"error":"not_found"}`, false}, {404, `{"error":"unknown_route"}`, false}, {404, `{"error":"not_found"}`, true}, {409, `{"error":"revision_conflict"}`, false}, {202, `{}`, false}} {
		t.Run(tc.body+http.StatusText(tc.status), func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			_, err := c.Get(context.Background(), testID)
			if err == nil || Missing(err) != tc.missing || calls != 1 {
				t.Fatalf("incorrect refusal classification: %v", err)
			}
		})
	}
}
func TestRedirectAndSecretIsolation(t *testing.T) {
	var received atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received.Add(1) }))
	defer target.Close()
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL+"/synthetic-token")
		w.WriteHeader(307)
		io.WriteString(w, "synthetic-token")
	})
	_, err := c.Get(context.Background(), testID)
	if err == nil || strings.Contains(err.Error(), "synthetic-token") || received.Load() != 0 {
		t.Fatal("redirect followed or diagnostic leaked")
	}
	for _, endpoint := range []string{"http://abakuc.com", "https://attacker.invalid", "http://localhost:8080", "https://abakuc.com@attacker.invalid", "https://abakuc.com?token=synthetic-token"} {
		if _, err := New("org_a", "synthetic-token", endpoint, true); err == nil {
			t.Fatal("untrusted endpoint accepted")
		}
	}
}
func TestMalformedAndForeignResults(t *testing.T) {
	p := testProject()
	p.OrganisationID = "org_b"
	foreign, _ := json.Marshal(p)
	for _, body := range []string{string(foreign), `{}`, `null`, `{"id":null}`, strings.Repeat("x", 65537), `{"id":"` + testID + `","organisationId":"org_a","name":"Payments","phase":"Ready","resourceVersion":"1"}`} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
		if _, err := c.Get(context.Background(), testID); err == nil {
			t.Fatal("invalid response accepted")
		}
	}
}
func TestCancellationAndRetryBudget(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Retry-After", "10"); w.WriteHeader(429) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Get(ctx, testID); err == nil || time.Since(start) > time.Second {
		t.Fatal("cancellation ignored")
	}
}
func TestResolutionShapes(t *testing.T) {
	for _, body := range []string{`{"organisationId":"org_a","state":"absent","id":"` + testID + `"}`, `{"organisationId":"org_a","state":"ready"}`, `{"organisationId":"org_b","state":"absent"}`, `{"organisationId":"org_a","state":"deleted","id":"bad"}`} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
		if _, err := c.Resolve(context.Background(), "stable-operation-key"); err == nil {
			t.Fatal("invalid resolution accepted")
		}
	}
}

func TestResolutionRejectsIncompleteResource(t *testing.T) {
	for _, field := range []string{"id", "organisationId", "name", "deletionProtection", "resourceVersion", "phase"} {
		for _, nullValue := range []bool{false, true} {
			raw, _ := json.Marshal(testProject())
			var resource map[string]any
			json.Unmarshal(raw, &resource)
			if nullValue {
				resource[field] = nil
			} else {
				delete(resource, field)
			}
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"organisationId": "org_a", "state": "ready", "resource": resource})
			})
			if _, err := c.Resolve(context.Background(), "stable-operation-key"); err == nil {
				t.Fatalf("incomplete resolution accepted: field=%s null=%v", field, nullValue)
			}
		}
	}
}
