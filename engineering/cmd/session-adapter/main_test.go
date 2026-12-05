package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) configuration {
	t.Helper()
	base := t.TempDir()
	c := configuration{Root: filepath.Join(base, "pulumi"), Workspace: base, Evidence: filepath.Join(base, "evidence")}
	put(t, filepath.Join(base, "docs", "contract.txt"), []byte("frozen contract"))
	inventory, _ := json.Marshal(map[string]sourceRecord{"docs": {Files: map[string]string{"contract.txt": checksum([]byte("frozen contract"))}}})
	put(t, filepath.Join(c.Root, "docs/discovery-inputs.json"), inventory)
	put(t, filepath.Join(c.Root, "docs/discovery.txt"), []byte("confirmed inventory"))
	return c
}
func TestDiscoveryAndChangedInputs(t *testing.T) {
	c := fixture(t)
	d, err := discover(c)
	if err != nil {
		t.Fatal(err)
	}
	if d.Report != "confirmed inventory" || d.SHA256 != checksum([]byte(d.Report)) {
		t.Fatal(d)
	}
	put(t, filepath.Join(c.Workspace, "docs/contract.txt"), []byte("changed"))
	if _, err = discover(c); err == nil {
		t.Fatal("changed contract admitted")
	}
}
func TestSourceRejectsEscapesSymlinksAndOversize(t *testing.T) {
	c := fixture(t)
	outside := filepath.Join(c.Workspace, "outside")
	put(t, outside, []byte("outside"))
	if err := os.Symlink(outside, filepath.Join(c.Root, "link")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(c.Root, "large"), []byte(strings.Repeat("x", maxBytes+1)))
	for _, path := range []string{"../outside", outside, "link", "large"} {
		if _, err := source(c.Root, path); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
}
func TestProtocolAndReadinessNeverGrantAuthority(t *testing.T) {
	c := fixture(t)
	for _, r := range []request{{Protocol: "wrong", Node: "discovery"}, {Protocol: "abakuc.provider/v1", Node: "unknown"}, {Protocol: "abakuc.provider/v1", Node: "readiness", Inputs: map[string]json.RawMessage{"syntax": json.RawMessage(`{"passed":true}`)}}} {
		if _, err := handle(context.Background(), c, r); err == nil {
			t.Fatal("unexpected authority", r)
		}
	}
}
func modelFixture(t *testing.T, c *configuration) {
	source := []byte("-- test fixture only\n")
	initial := []byte(`{"state":"present"}`)
	put(t, filepath.Join(c.Root, "specs/test.allium"), source)
	put(t, filepath.Join(c.Root, "specs/test.initial.json"), initial)
	records := []model{{Name: "test", Repo: "pulumi", Source: "specs/test.allium", Initial: "specs/test.initial.json", SourceSHA256: checksum(source), InitialSHA256: checksum(initial)}}
	manifest, _ := json.Marshal(records)
	put(t, filepath.Join(c.Root, "proofs/manifest.candidate.json"), manifest)
	c.Allium = filepath.Join(c.Workspace, "allium-fixture")
	script := []byte("#!/bin/sh\nprintf '{}\\n'\n")
	put(t, c.Allium, script)
	if err := os.Chmod(c.Allium, 0700); err != nil {
		t.Fatal(err)
	}
	c.AlliumSHA256 = checksum(script)
}
func TestSyntaxIsNotProofAndEvidenceCannotBeOverwritten(t *testing.T) {
	c := fixture(t)
	modelFixture(t, &c)
	d, err := discover(c)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(d)
	result, err := syntax(context.Background(), c, input)
	if err != nil {
		t.Fatal(err)
	}
	if result["model_checked"] != false {
		t.Fatal("syntax claimed proof")
	}
	if _, err = syntax(context.Background(), c, input); err == nil {
		t.Fatal("overwrote prior evidence")
	}
	if _, err = os.Stat(filepath.Join(c.Evidence, "test/parse.json")); err != nil {
		t.Fatal(err)
	}
}
func TestStaleDiscoveryAndModelPinsFail(t *testing.T) {
	for _, kind := range []string{"discovery", "model", "tool"} {
		t.Run(kind, func(t *testing.T) {
			c := fixture(t)
			modelFixture(t, &c)
			d, _ := discover(c)
			input, _ := json.Marshal(d)
			switch kind {
			case "discovery":
				put(t, filepath.Join(c.Root, "docs/discovery.txt"), []byte("changed"))
			case "model":
				put(t, filepath.Join(c.Root, "specs/test.allium"), []byte("changed"))
			case "tool":
				c.AlliumSHA256 = "sha256:wrong"
			}
			if _, err := syntax(context.Background(), c, input); err == nil {
				t.Fatal("stale evidence admitted")
			}
		})
	}
}
func TestAlliumFailureAndCancellationAreNotSuccess(t *testing.T) {
	for _, kind := range []string{"failure", "cancellation"} {
		t.Run(kind, func(t *testing.T) {
			c := fixture(t)
			modelFixture(t, &c)
			d, _ := discover(c)
			input, _ := json.Marshal(d)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if kind == "failure" {
				script := []byte("#!/bin/sh\nexit 1\n")
				put(t, c.Allium, script)
				c.AlliumSHA256 = checksum(script)
			} else {
				cancel()
			}
			if _, err := syntax(ctx, c, input); err == nil {
				t.Fatal("failed tool admitted")
			}
		})
	}
}
func TestOutputBound(t *testing.T) {
	var b limitedBuffer
	if _, err := b.Write([]byte(strings.Repeat("x", maxBytes+1))); err == nil {
		t.Fatal("unbounded output")
	}
}
