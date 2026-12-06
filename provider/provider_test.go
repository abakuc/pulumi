package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/blang/semver"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/integration"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/property"
)

const projectURN resource.URN = "urn:pulumi:test::acceptance::abakuc:core:Project::payments"
const remoteID = "00000000-0000-4000-8000-000000000001"

func props(name string) property.Map {
	return property.NewMap(map[string]property.Value{"organisationId": property.New("org_a"), "name": property.New(name), "deletionProtection": property.New(false)})
}
func server(t *testing.T, endpoint string) integration.Server {
	t.Helper()
	s, err := integration.NewServer(context.Background(), "abakuc", semver.MustParse("0.0.0-dev"), integration.WithProvider(New()))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Configure(p.ConfigureRequest{Args: property.NewMap(map[string]property.Value{"organisationId": property.New("org_a"), "deploymentNamespace": property.New("isolated-test"), "accessToken": property.New("synthetic-token").WithSecret(true), "apiOrigin": property.New(endpoint), "allowLoopback": property.New(true)})})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func remote(name, revision string) map[string]any {
	return map[string]any{"id": remoteID, "organisationId": "org_a", "name": name, "deletionProtection": false, "resourceVersion": revision, "phase": "Ready"}
}
func TestPreviewCheckAndImport(t *testing.T) {
	var calls atomic.Int32
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.Contains(r.URL.Path, "project_config.get/") {
			t.Error("import mutated remote")
		}
		json.NewEncoder(w).Encode(remote("Payments", "3"))
	}))
	defer httpServer.Close()
	s := server(t, httpServer.URL)
	checked, err := s.Check(p.CheckRequest{Urn: projectURN, Inputs: props("Payments")})
	if err != nil || len(checked.Failures) != 0 {
		t.Fatalf("Check: %v %v", err, checked.Failures)
	}
	preview, err := s.Create(p.CreateRequest{Urn: projectURN, Properties: checked.Inputs, DryRun: true})
	if err != nil || preview.ID != "" || calls.Load() != 0 {
		t.Fatalf("preview: %v", err)
	}
	unknown := props("Payments").Set("name", property.New(property.Computed))
	checked, err = s.Check(p.CheckRequest{Urn: projectURN, Inputs: unknown})
	if err != nil || len(checked.Failures) != 0 || !checked.Inputs.Get("name").IsComputed() {
		t.Fatalf("unknown Check: %v %v", err, checked)
	}
	checked, err = s.Check(p.CheckRequest{Urn: projectURN, Inputs: props(" invalid ")})
	if err != nil || len(checked.Failures) != 1 {
		t.Fatal("invalid name accepted")
	}
	imported, err := s.Read(p.ReadRequest{Urn: projectURN, ID: remoteID})
	if err != nil || imported.ID != remoteID || calls.Load() != 1 {
		t.Fatalf("import: %v", err)
	}
	diff, err := s.Diff(p.DiffRequest{Urn: projectURN, ID: remoteID, State: imported.Properties, Inputs: imported.Inputs})
	if err != nil || diff.HasChanges {
		t.Fatalf("import had drift: %v %+v", err, diff)
	}
}
func TestCreateRecoveryAndRevision(t *testing.T) {
	var keys []string
	var updates int
	desired := "Payments"
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		switch {
		case strings.Contains(r.URL.Path, "resolve_create"):
			keys = append(keys, body["idempotencyKey"].(string))
			json.NewEncoder(w).Encode(map[string]any{"organisationId": "org_a", "state": "ready", "resource": remote(desired, "7")})
		case strings.Contains(r.URL.Path, "update"):
			updates++
			if body["expectedRevision"] != "7" {
				t.Error("revision overwritten")
			}
			w.WriteHeader(409)
			json.NewEncoder(w).Encode(map[string]string{"error": "revision_conflict"})
		default:
			t.Error("unexpected mutation")
			w.WriteHeader(500)
		}
	}))
	defer h.Close()
	s := server(t, h.URL)
	created, err := s.Create(p.CreateRequest{Urn: projectURN, Properties: props("Payments")})
	if err != nil || created.ID != remoteID {
		t.Fatalf("recovery: %v", err)
	}
	// A new provider instance must recover the same identity/key.
	_, err = server(t, h.URL).Create(p.CreateRequest{Urn: projectURN, Properties: props("Payments")})
	if err != nil || len(keys) != 2 || keys[0] != keys[1] {
		t.Fatal("restart key changed")
	}
	_, err = s.Update(p.UpdateRequest{Urn: projectURN, ID: remoteID, State: created.Properties, Inputs: props("Updated")})
	if err == nil || updates != 1 {
		t.Fatal("conflict overwritten or retried")
	}
	desired = "External drift"
	partial, err := s.Create(p.CreateRequest{Urn: projectURN, Properties: props("Payments")})
	if err == nil || partial.ID != remoteID || partial.PartialState == nil {
		t.Fatalf("recovered drift lost partial state: %v %+v", err, partial)
	}
}
func TestSchemaSecrets(t *testing.T) {
	s := server(t, "http://127.0.0.1:1")
	schema, err := s.GetSchema(p.GetSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if json.Unmarshal([]byte(schema.Schema), &doc) != nil {
		t.Fatal("invalid schema")
	}
	provider := doc["provider"].(map[string]any)
	token := provider["inputProperties"].(map[string]any)["accessToken"].(map[string]any)
	if token["secret"] != true {
		t.Fatal("token not marked secret")
	}
	if _, exists := doc["config"].(map[string]any)["variables"].(map[string]any)["accessToken"]; exists {
		t.Fatal("plaintext SDK config getter can expose token")
	}
	if strings.Contains(schema.Schema, "synthetic-token") {
		t.Fatal("credential leaked")
	}
}

func TestNamespaceChangeDoesNotReplaceProvider(t *testing.T) {
	s := server(t, "http://127.0.0.1:1")
	old := property.NewMap(map[string]property.Value{"organisationId": property.New("org_a"), "deploymentNamespace": property.New("before")})
	new := old.Set("deploymentNamespace", property.New("after"))
	diff, err := s.DiffConfig(p.DiffRequest{State: old, Inputs: new})
	if err != nil || diff.DetailedDiff["deploymentNamespace"].Kind != p.Update {
		t.Fatalf("namespace caused replacement: %+v %v", diff, err)
	}
}

func TestSchemaSnapshot(t *testing.T) {
	s := server(t, "http://127.0.0.1:1")
	actual, err := s.GetSchema(p.GetSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile("../schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal([]byte(actual.Schema), &a) != nil || json.Unmarshal(expected, &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("provider schema differs from SDK generation input")
	}
}

func TestEnvironmentCredentialIsEphemeral(t *testing.T) {
	var received string
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(remote("Payments", "1"))
	}))
	defer h.Close()
	c := Config{OrganisationID: "org_a", DeploymentNamespace: "stable", APIOrigin: h.URL, AllowLoopback: true}
	for _, token := range []string{"first-synthetic-token", "renewed-synthetic-token"} {
		t.Setenv("ABAKUC_ACCESS_TOKEN", token)
		if err := c.Configure(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := c.api.Get(context.Background(), remoteID); err != nil {
			t.Fatal(err)
		}
		if received != "Bearer "+token || c.AccessToken != "" {
			t.Fatal("environment token was stale or persisted into config")
		}
	}
	t.Setenv("ABAKUC_ACCESS_TOKEN", "")
	if err := c.Configure(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.api != nil {
		t.Fatal("removed credential retained a configured client")
	}
	c.AccessToken = "explicit-synthetic-token"
	t.Setenv("ABAKUC_ACCESS_TOKEN", "environment-synthetic-token")
	if err := c.Configure(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.api.Get(context.Background(), remoteID); err != nil {
		t.Fatal(err)
	}
	if received != "Bearer explicit-synthetic-token" {
		t.Fatal("explicit credential did not take precedence")
	}
}
