//go:build floci

package organisation

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestFloci deploys the published example to an empty Floci, an AWS emulator. It needs
// the pulumi and aws commands, and FLOCI_ENDPOINT. It uses no real AWS account.
func TestFloci(t *testing.T) {
	endpoint := os.Getenv("FLOCI_ENDPOINT")
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("FLOCI_ENDPOINT must be a local Floci, such as http://127.0.0.1:4566")
	}
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Floci reads a 12-digit access key as the account that is calling.
	profile := func(name, account string) string {
		// S3 needs the address, so that bucket names stay in the path. S3 Control puts the
		// account before the host, which needs a name.
		return "[profile " + name + "]\nregion = us-east-1\nservices = floci" +
			"\nendpoint_url = " + strings.Replace(endpoint, "127.0.0.1", "localhost", 1) +
			"\naws_access_key_id = " + account + "\naws_secret_access_key = floci\n" +
			"[services floci]\ns3 =\n  endpoint_url = " + endpoint + "\n"
	}
	const manager = "111122223333"
	config := write("aws-config", profile("example-management", manager))
	state := filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"AWS_CONFIG_FILE="+config, "AWS_SHARED_CREDENTIALS_FILE="+filepath.Join(dir, "none"),
		"AWS_EC2_METADATA_DISABLED=true", "PULUMI_BACKEND_URL=file://"+state,
		"PULUMI_CONFIG_PASSPHRASE=floci", "PULUMI_SKIP_UPDATE_CHECK=true",
		// Wrong on purpose: the module must use only the profile.
		"AWS_ACCESS_KEY_ID=999999999999", "AWS_SECRET_ACCESS_KEY=wrong")
	command := func(wantError bool, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Env = env
		if name == "aws" {
			cmd.Args = append(cmd.Args, "--profile", "example-management", "--output", "json")
		}
		out, err := cmd.CombinedOutput()
		if (err != nil) != wantError {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	aws := func(out any, args ...string) {
		t.Helper()
		if text := command(false, "aws", args...); out != nil {
			if err := json.Unmarshal([]byte(text), out); err != nil {
				t.Fatal(err, text)
			}
		}
	}

	// What exists before the first deployment: an organisation with two accounts, and
	// Identity Center with one user and two groups.
	aws(nil, "organizations", "create-organization", "--feature-set", "ALL")
	existing := map[string]string{}
	for key, name := range map[string]string{"identity": "Example Identity", "ledger": "LEDGER"} {
		aws(nil, "organizations", "create-account", "--account-name", name, "--email", key+"@example.com")
	}
	type account struct{ Id, Name, Status string }
	accounts := func() map[string]account {
		var list struct{ Accounts []account }
		aws(&list, "organizations", "list-accounts")
		out := map[string]account{}
		for _, a := range list.Accounts {
			out[a.Name] = a
		}
		return out
	}
	before := accounts()
	existing["identity"], existing["ledger"] = before["Example Identity"].Id, before["LEDGER"].Id
	var centre struct {
		Instances []struct{ IdentityStoreId, InstanceArn string }
	}
	aws(&centre, "sso-admin", "list-instances")
	if len(centre.Instances) != 1 {
		t.Fatal("expected one Identity Center instance", centre)
	}
	store := centre.Instances[0].IdentityStoreId
	aws(nil, "identitystore", "create-user", "--identity-store-id", store, "--user-name", "admin@example.com",
		"--display-name", "Admin", "--name", "GivenName=Example,FamilyName=Admin")
	for _, group := range []string{"platform-admins", "platform-readonly"} {
		aws(nil, "identitystore", "create-group", "--identity-store-id", store, "--display-name", group)
	}

	// The published example, with the two IDs Floci chose.
	raw, err := os.ReadFile("../example/Pulumi.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	published := strings.NewReplacer("222233334444", existing["identity"], "333344445555", existing["ledger"]).Replace(string(raw))
	stack := write("Pulumi.example.yaml", published)
	project := []string{"-C", "../example", "--stack", "example", "--config-file", stack, "--non-interactive"}
	pulumi := func(wantError bool, args ...string) string {
		t.Helper()
		return command(wantError, "pulumi", append(args, project...)...)
	}
	command(false, "pulumi", "-C", "../example", "stack", "init", "example", "--non-interactive")

	t.Log(pulumi(false, "up", "--yes", "--skip-preview"))
	pulumi(false, "preview", "--refresh", "--expect-no-changes") // AWS-REPEAT-001

	after := accounts()
	for name, a := range before { // AWS-ADOPT-001
		if after[name] != a {
			t.Fatal("an existing account changed", name, a, after[name])
		}
	}
	if len(after) != 5 || after["BUILDER"].Status != "ACTIVE" || after["LOGS"].Status != "ACTIVE" {
		t.Fatal("wrong accounts", after)
	}
	var trail struct {
		Trail struct {
			S3BucketName                                                      string
			IsOrganizationTrail, IsMultiRegionTrail, LogFileValidationEnabled bool
		}
	}
	aws(&trail, "cloudtrail", "get-trail", "--name", "example-organisation", "--region", "eu-west-2")
	if got := trail.Trail; !got.IsOrganizationTrail || !got.IsMultiRegionTrail || !got.LogFileValidationEnabled ||
		got.S3BucketName != "example-audit-trail-"+after["LOGS"].Id { // AWS-AUDIT-001
		t.Fatal("wrong trail", got)
	}
	var status struct{ IsLogging bool }
	aws(&status, "cloudtrail", "get-trail-status", "--name", "example-organisation", "--region", "eu-west-2")
	if !status.IsLogging {
		t.Fatal("the trail is not logging")
	}

	// AWS-RETAIN-001: take BUILDER out of the settings. Pulumi must refuse, and the
	// account must stay open.
	var settings map[string]any
	if err := yaml.Unmarshal([]byte(published), &settings); err != nil {
		t.Fatal(err)
	}
	inner := settings["config"].(map[string]any)["example-aws:settings"].(map[string]any)
	delete(inner["accounts"].(map[string]any), "builder")
	for _, a := range inner["access"].([]any) {
		grant, kept := a.(map[string]any), []any{}
		for _, name := range grant["accounts"].([]any) {
			if name != "builder" {
				kept = append(kept, name)
			}
		}
		grant["accounts"] = kept
	}
	smaller, err := yaml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	write("Pulumi.example.yaml", string(smaller))
	if out := pulumi(true, "up", "--yes", "--skip-preview"); !strings.Contains(out, "protect") {
		t.Fatal("refused for another reason", out)
	}
	time.Sleep(time.Second)
	if got := accounts()["BUILDER"]; got != after["BUILDER"] {
		t.Fatal("removing the setting changed the account", got)
	}
}
