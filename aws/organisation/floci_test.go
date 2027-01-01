//go:build floci

package organisation

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	access := &accountAccess{t: t, entitlements: map[string]json.RawMessage{}}
	page := httptest.NewServer(access)
	t.Cleanup(page.Close)
	// Floci reads a 12-digit access key as the account that is calling.
	profile := func(name, account string) string {
		// S3 needs the address, so that bucket names stay in the path. S3 Control puts the
		// account before the host, which needs a name.
		return "[profile " + name + "]\nregion = us-east-1\nservices = floci" +
			"\nendpoint_url = " + strings.Replace(endpoint, "127.0.0.1", "localhost", 1) +
			"\naws_access_key_id = " + account + "\naws_secret_access_key = floci\n" +
			"[services floci]\ns3 =\n  endpoint_url = " + endpoint + "\naccount_access =\n  endpoint_url = " + page.URL + "\n"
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
	access.instance = centre.Instances[0].InstanceArn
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
	// The example leaves the sign-in page off.
	for from, to := range map[string]string{
		"signInPage:\n      enabled: false": "signInPage:\n      enabled: true",
		"serviceAccess: [":                  "serviceAccess: [account-access.amazonaws.com, ",
	} {
		if strings.Count(published, from) != 1 {
			t.Fatal("the example changed", from)
		}
		published = strings.Replace(published, from, to, 1)
	}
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

	// AWS-PAGE-001: a role in each account, and one link to each.
	for _, name := range []string{"BUILDER", "LOGS"} {
		cmd := exec.Command("aws", "iam", "get-role", "--role-name", "SignInAdministrator", "--endpoint-url", endpoint, "--region", "us-east-1")
		cmd.Env = append(os.Environ(), "AWS_ACCESS_KEY_ID="+after[name].Id, "AWS_SECRET_ACCESS_KEY=floci", "AWS_CONFIG_FILE="+filepath.Join(dir, "none"))
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "account-access.amazonaws.com") {
			t.Fatalf("no sign-in role in %s: %v\n%s", name, err, out)
		}
	}
	access.mu.Lock()
	links := len(access.entitlements)
	access.mu.Unlock()
	if links != 2 {
		t.Fatal("wrong number of sign-in links", links)
	}

	// AWS-BUDGET-001
	var budget struct {
		Budget struct {
			BudgetLimit struct{ Amount, Unit string }
			TimeUnit    string
		}
	}
	aws(&budget, "budgets", "describe-budget", "--account-id", manager, "--budget-name", "all-accounts")
	if b := budget.Budget; !strings.HasPrefix(b.BudgetLimit.Amount, "100") || b.BudgetLimit.Unit != "USD" || b.TimeUnit != "MONTHLY" {
		t.Fatal("wrong budget", b)
	}
	var notices struct {
		Notifications []struct{ NotificationType string }
	}
	aws(&notices, "budgets", "describe-notifications-for-budget", "--account-id", manager, "--budget-name", "all-accounts")
	if len(notices.Notifications) != 2 {
		t.Fatal("wrong notifications", notices)
	}

	// AWS-RETAIN-001: take BUILDER out of the settings. Pulumi must refuse, and the
	// account must stay open.
	var settings map[string]any
	if err := yaml.Unmarshal([]byte(published), &settings); err != nil {
		t.Fatal(err)
	}
	inner := settings["config"].(map[string]any)["example-aws:settings"].(map[string]any)
	delete(inner["accounts"].(map[string]any), "builder")
	for _, a := range append(inner["access"].([]any), inner["signInPage"].(map[string]any)["access"].([]any)...) {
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

// accountAccess stands in for AWS's account access manager, which Floci 2.7.0 doesn't
// have. It keeps what it is given and checks nothing, so it is no evidence about AWS.
// The roles themselves are in Floci.
type accountAccess struct {
	t            *testing.T
	mu           sync.Mutex
	instance     string // the Identity Center it belongs to
	entitlements map[string]json.RawMessage
}

func (a *accountAccess) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const application, date = "arn:aws:account-access:us-east-1:111122223333:application/example", "2027-01-01T00:00:00Z"
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	id := strings.TrimPrefix(r.URL.Path, "/entitlements/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/applications-list":
		reply(map[string]any{"applications": []any{map[string]any{"applicationArn": application, "createdAt": date, "updatedAt": date}}})
	case r.Method == "GET" && r.URL.Path == "/applications/"+application:
		reply(map[string]any{"identitySource": map[string]any{"identityCenter": map[string]any{"instanceArn": a.instance}}, "status": "ACTIVE", "createdAt": date, "updatedAt": date})
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/tags/"):
		reply(map[string]any{"tags": map[string]any{}})
	case r.Method == "POST" && r.URL.Path == "/entitlements":
		var in struct {
			ApplicationArn string
			Entitlement    struct{ PrincipalRole map[string]any }
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ApplicationArn != application {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		role, _ := in.Entitlement.PrincipalRole["roleArn"].(string)
		in.Entitlement.PrincipalRole["account"] = strings.Split(role+"::::", ":")[4]
		id := fmt.Sprint("entitlement-", len(a.entitlements)+1)
		kept, _ := json.Marshal(map[string]any{"applicationArn": application, "entitlementId": id, "createdAt": date,
			"entitlement": map[string]any{"principalRole": in.Entitlement.PrincipalRole}})
		a.entitlements[id] = kept
		reply(map[string]any{"entitlementId": id})
	case r.Method == "GET" && a.entitlements[id] != nil:
		_, _ = w.Write(a.entitlements[id])
	case r.Method == "DELETE" && a.entitlements[id] != nil:
		delete(a.entitlements, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		a.t.Log("account access stand-in has no", r.Method, r.URL.Path)
		w.Header().Set("X-Amzn-Errortype", "ResourceNotFoundException")
		w.WriteHeader(http.StatusNotFound)
		reply(map[string]any{"message": "not found"})
	}
}
