// session-adapter implements a provider-specific port for Vinculum's program
// transport. Scheduling, durable reservations, repair and approval stay in Vinculum.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxBytes = 1 << 20

type request struct {
	Protocol string                     `json:"protocol"`
	Node     string                     `json:"node"`
	Inputs   map[string]json.RawMessage `json:"inputs"`
}
type configuration struct{ Root, Workspace, Evidence, Allium, AlliumSHA256 string }
type sourceRecord struct {
	Files map[string]string `json:"files"`
}
type model struct {
	Name          string `json:"name"`
	Repo          string `json:"repo"`
	Source        string `json:"source"`
	Initial       string `json:"initial"`
	SourceSHA256  string `json:"source_sha256"`
	InitialSHA256 string `json:"initial_sha256"`
}
type discovery struct {
	Report string `json:"report"`
	SHA256 string `json:"sha256"`
	Inputs string `json:"inputs"`
}

func checksum(data []byte) string {
	value := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(value[:])
}
func boundedRead(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("input must be a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if len(data) > maxBytes {
		return nil, errors.New("input exceeds bound")
	}
	return data, err
}
func source(root, relative string) ([]byte, error) {
	if !filepath.IsLocal(relative) {
		return nil, errors.New("non-local input path")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, relative))
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, errors.New("input path escape")
	}
	return boundedRead(filepath.Join(root, relative))
}
func pinned(root, path, expected string) ([]byte, error) {
	data, err := source(root, path)
	if err != nil {
		return nil, err
	}
	if checksum(data) != expected {
		return nil, errors.New("input digest mismatch: " + path)
	}
	return data, nil
}
func decode(data []byte, v any) error { return json.Unmarshal(data, v) }
func discover(c configuration) (discovery, error) {
	var result discovery
	inventory, err := source(c.Root, "docs/discovery-inputs.json")
	if err != nil {
		return result, err
	}
	var records map[string]sourceRecord
	if err = decode(inventory, &records); err != nil {
		return result, err
	}
	if len(records) == 0 {
		return result, errors.New("empty discovery inventory")
	}
	for repo, record := range records {
		if !filepath.IsLocal(repo) || strings.ContainsAny(repo, "/\\") || len(record.Files) == 0 {
			return result, errors.New("invalid repository inventory")
		}
		for path, expected := range record.Files {
			if _, err = pinned(filepath.Join(c.Workspace, repo), path, expected); err != nil {
				return result, err
			}
		}
	}
	report, err := source(c.Root, "docs/discovery.txt")
	if err != nil {
		return result, err
	}
	return discovery{string(report), checksum(report), checksum(inventory)}, nil
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxBytes {
		return 0, errors.New("tool output bound")
	}
	return b.Buffer.Write(p)
}
func allium(ctx context.Context, c configuration, operation, path string) ([]byte, error) {
	binary, err := os.ReadFile(c.Allium)
	if err != nil {
		return nil, err
	}
	if checksum(binary) != c.AlliumSHA256 {
		return nil, errors.New("Allium binary pin mismatch")
	}
	command := exec.CommandContext(ctx, c.Allium, operation, path)
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	var stdout, stderr limitedBuffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err = command.Run()
	// Retain failed attempts outside source control; ordinary diagnostics carry no
	// parser output. This is transport evidence, not an independent verdict.
	for suffix, data := range map[string][]byte{"stdout": stdout.Bytes(), "stderr": stderr.Bytes()} {
		if writeErr := os.WriteFile(path+"."+operation+"."+suffix, data, 0600); writeErr != nil {
			return nil, writeErr
		}
	}
	// Never copy arbitrary tool diagnostics into ordinary provider output.
	if err != nil {
		return nil, fmt.Errorf("Allium %s failed: %w", operation, err)
	}
	after, err := os.ReadFile(c.Allium)
	if err != nil || checksum(after) != c.AlliumSHA256 {
		return nil, errors.New("Allium binary changed")
	}
	return stdout.Bytes(), nil
}
func syntax(ctx context.Context, c configuration, input json.RawMessage) (map[string]any, error) {
	current, err := discover(c)
	if err != nil {
		return nil, err
	}
	var previous discovery
	if err = decode(input, &previous); err != nil {
		return nil, err
	}
	if previous != current {
		return nil, errors.New("discovery packet changed")
	}
	manifest, err := source(c.Root, "proofs/manifest.candidate.json")
	if err != nil {
		return nil, err
	}
	var models []model
	if err = decode(manifest, &models); err != nil {
		return nil, err
	}
	if len(models) == 0 || len(models) > 32 {
		return nil, errors.New("model count bound")
	}
	// A fresh evidence directory prevents overwriting a prior attempt.
	if err = os.Mkdir(c.Evidence, 0700); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	results := []map[string]string{}
	for _, m := range models {
		if m.Repo != "pulumi" || m.Name == "" || names[m.Name] || strings.ContainsAny(m.Name, "/\\") || m.Name == ".." {
			return nil, errors.New("invalid model identity")
		}
		names[m.Name] = true
		data, err := pinned(c.Root, m.Source, m.SourceSHA256)
		if err != nil {
			return nil, err
		}
		initial, err := pinned(c.Root, m.Initial, m.InitialSHA256)
		if err != nil {
			return nil, err
		}
		if !json.Valid(initial) {
			return nil, errors.New("invalid initial JSON")
		}
		dir := filepath.Join(c.Evidence, m.Name)
		if err = os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		file := filepath.Join(dir, "source.allium")
		if err = os.WriteFile(file, data, 0600); err != nil {
			return nil, err
		}
		if err = os.WriteFile(filepath.Join(dir, "initial.json"), initial, 0600); err != nil {
			return nil, err
		}
		for _, op := range []string{"check", "parse"} {
			output, err := allium(ctx, c, op, file)
			if err != nil {
				return nil, err
			}
			if op == "parse" && !json.Valid(output) {
				return nil, errors.New("parser did not return JSON")
			}
			if err = os.WriteFile(filepath.Join(dir, op+".json"), output, 0600); err != nil {
				return nil, err
			}
		}
		if _, err = pinned(c.Root, m.Source, m.SourceSHA256); err != nil {
			return nil, err
		}
		if _, err = pinned(c.Root, m.Initial, m.InitialSHA256); err != nil {
			return nil, err
		}
		results = append(results, map[string]string{"name": m.Name, "source": m.SourceSHA256, "initial": m.InitialSHA256, "status": "syntax-checked"})
	}
	after, err := source(c.Root, "proofs/manifest.candidate.json")
	if err != nil || !bytes.Equal(after, manifest) {
		return nil, errors.New("manifest changed")
	}
	return map[string]any{"models": results, "manifest_sha256": checksum(manifest), "allium_sha256": c.AlliumSHA256, "model_checked": false, "proof": "delegated to protected shared ARM64 gate"}, nil
}
func handle(ctx context.Context, c configuration, r request) (map[string]any, error) {
	if r.Protocol != "abakuc.provider/v1" {
		return nil, errors.New("unsupported protocol")
	}
	switch r.Node {
	case "discovery":
		result, err := discover(c)
		return map[string]any{"discovery": result}, err
	case "syntax":
		result, err := syntax(ctx, c, r.Inputs["discovery"])
		return map[string]any{"syntax": result}, err
	case "readiness":
		return nil, errors.New("BLOCKED: session has no approved public lifecycle contract; use a new frozen delivery packet after contract qualification")
	default:
		return nil, errors.New("unsupported session node")
	}
}
func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: session-adapter CONFIG EXPECTED_CONFIG_SHA256")
		os.Exit(2)
	}
	data, err := boundedRead(os.Args[1])
	if err != nil || checksum(data) != os.Args[2] {
		fmt.Fprintln(os.Stderr, "operator configuration pin mismatch")
		os.Exit(1)
	}
	var c configuration
	if err = decode(data, &c); err != nil {
		fmt.Fprintln(os.Stderr, "invalid operator configuration")
		os.Exit(1)
	}
	data, err = io.ReadAll(io.LimitReader(os.Stdin, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		fmt.Fprintln(os.Stderr, "request bound")
		os.Exit(1)
	}
	var r request
	if err = decode(data, &r); err != nil {
		fmt.Fprintln(os.Stderr, "invalid request")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := handle(ctx, c, r)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err = json.NewEncoder(os.Stdout).Encode(map[string]any{"output": output}); err != nil {
		os.Exit(1)
	}
}
