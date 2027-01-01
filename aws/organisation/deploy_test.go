package organisation

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"gopkg.in/yaml.v3"
)

const testAccount = "111122223333"

// example reads the published example, so these tests cover what users copy.
func example(t *testing.T) Settings {
	t.Helper()
	raw, err := os.ReadFile("../example/Pulumi.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var stack struct {
		Config map[string]any `yaml:"config"`
	}
	if err := yaml.Unmarshal(raw, &stack); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(stack.Config["example-aws:settings"])
	if err != nil {
		t.Fatal(err)
	}
	var s Settings
	decoder := json.NewDecoder(strings.NewReader(string(encoded)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&s); err != nil {
		t.Fatal(err)
	}
	// Each test turns on the stage it covers.
	s.Budget.Enabled = false
	s.IdentityCenter = IdentityCenter{}
	s.AuditTrail.Enabled = false
	return s
}

type mocks struct {
	mu        sync.Mutex
	resources []pulumi.MockResourceArgs
	lookups   int
	instances int
	missing   string
	manager   string // overrides the organisation's management account
	renamed   bool   // an adopted account has another name in AWS
	elsewhere bool   // the sign-in application belongs to another account
}

func (m *mocks) NewResource(a pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resources = append(m.resources, a)
	out := a.Inputs.Copy()
	out["arn"] = resource.NewStringProperty("arn:" + a.Name)
	return a.Name + "-id", out, nil
}

func (m *mocks) Call(a pulumi.MockCallArgs) (resource.PropertyMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch a.Token {
	case "aws:organizations/getOrganization:getOrganization":
		manager, name := testAccount, "LEDGER"
		if m.manager != "" {
			manager = m.manager
		}
		if m.renamed {
			name = "OTHER"
		}
		return resource.NewPropertyMapFromMap(map[string]any{"id": "o-live", "masterAccountId": manager, "nonMasterAccounts": []any{
			map[string]any{"id": "222233334444", "name": "Example Identity", "email": "identity@example.com"},
			map[string]any{"id": "333344445555", "name": name, "email": "ledger@example.com"},
		}}), nil
	case "aws:ssoadmin/getInstances:getInstances":
		arns, stores := []any{}, []any{}
		for i := range m.instances {
			arns = append(arns, fmt.Sprintf("arn:aws:sso:::instance/ssoins-%d", i))
			stores = append(stores, fmt.Sprintf("d-%d", i))
		}
		return resource.NewPropertyMapFromMap(map[string]any{"arns": arns, "identityStoreIds": stores}), nil
	case "aws:identitystore/getUser:getUser":
		name := a.Args["alternateIdentifier"].ObjectValue()["uniqueAttribute"].ObjectValue()["attributeValue"].StringValue()
		if name == m.missing {
			return nil, fmt.Errorf("ResourceNotFoundException")
		}
		return resource.NewPropertyMapFromMap(map[string]any{"userName": name, "userId": "user-" + name}), nil
	case "aws:identitystore/getGroup:getGroup":
		m.lookups++
		name := a.Args["alternateIdentifier"].ObjectValue()["uniqueAttribute"].ObjectValue()["attributeValue"].StringValue()
		if name == m.missing {
			return nil, fmt.Errorf("ResourceNotFoundException")
		}
		return resource.NewPropertyMapFromMap(map[string]any{"displayName": name, "groupId": "group-" + name}), nil
	}
	if a.Token == "aws:accountaccess/getApplication:getApplication" {
		owner := testAccount
		if m.elsewhere {
			owner = "999999999999"
		}
		return resource.NewPropertyMapFromMap(map[string]any{"arn": "arn:aws:account-access:us-east-1:" + owner + ":application/app"}), nil
	}
	return nil, fmt.Errorf("unexpected call %s", a.Token)
}

func run(m *mocks, stack string, s Settings) error {
	return pulumi.RunErr(func(ctx *pulumi.Context) error { return Deploy(ctx, s) },
		pulumi.WithMocks("example-aws", stack, m))
}

func (m *mocks) ofType(token string) map[string]pulumi.MockResourceArgs {
	out := map[string]pulumi.MockResourceArgs{}
	for _, r := range m.resources {
		if r.TypeToken == token {
			out[r.Name] = r
		}
	}
	return out
}

func TestAccountsStage(t *testing.T) {
	m := &mocks{}
	if err := run(m, "example", example(t)); err != nil {
		t.Fatal(err)
	}
	provider := m.ofType("pulumi:providers:aws")["management"].Inputs
	if provider["profile"].StringValue() != "example-management" || !strings.Contains(provider["allowedAccountIds"].String(), testAccount) {
		t.Fatal("provider is not pinned to the management account and profile", provider)
	}
	if !provider["skipCredentialsValidation"].BoolValue() || provider["skipRequestingAccountId"].HasValue() {
		t.Fatal("the state backend keys must not reach AWS, and the account must still be checked", provider)
	}
	organization := m.ofType("aws:organizations/organization:Organization")
	if len(organization) != 1 || !strings.Contains(organization["organisation"].Inputs["awsServiceAccessPrincipals"].String(), "sso.amazonaws.com") {
		t.Fatal("organisation must keep Identity Center enabled")
	}
	if got := organization["organisation"].Inputs["enabledPolicyTypes"].ArrayValue(); len(got) != 2 {
		t.Fatal("organisation policy types would be switched off", got)
	}
	accounts := m.ofType("aws:organizations/account:Account")
	if got := organization["organisation"].RegisterRPC.GetImportId(); got != "o-live" {
		t.Fatal("organisation must be adopted, not created", got)
	}
	for name, want := range map[string][3]string{
		"account-identity": {"Example Identity", "identity@example.com", "222233334444"},
		"account-ledger":   {"LEDGER", "ledger@example.com", "333344445555"},
		"account-builder":  {"BUILDER", "aws+builder@example.com", ""},
		"account-logs":     {"LOGS", "aws+logs@example.com", ""},
	} {
		a, ok := accounts[name]
		if !ok || a.Inputs["closeOnDeletion"].BoolValue() ||
			[3]string{a.Inputs["name"].StringValue(), a.Inputs["email"].StringValue(), a.RegisterRPC.GetImportId()} != want {
			t.Fatal("wrong account", name, a.Inputs)
		}
	}
	if len(accounts) != 4 || len(m.resources) != 9 { // provider, organisation, accounts, GitHub sign-in
		t.Fatal("unexpected resources", len(m.resources))
	}
	for _, r := range m.resources {
		if strings.HasPrefix(r.TypeToken, "aws:organizations/") && (!r.RegisterRPC.GetProtect() || !r.RegisterRPC.GetRetainOnDelete()) {
			t.Fatal("unprotected", r.Name)
		}
	}
}

func TestIdentityStages(t *testing.T) {
	s := example(t)
	s.IdentityCenter.Enabled = true
	m := &mocks{instances: 1}
	if err := run(m, "example", s); err != nil {
		t.Fatal(err)
	}
	if len(m.ofType("aws:ssoadmin/permissionSet:PermissionSet")) != 2 || m.lookups != 0 {
		t.Fatal("groups were used before they were synced")
	}
	early := m.ofType("aws:ssoadmin/accountAssignment:AccountAssignment")
	for _, account := range []string{"builder", "logs"} {
		a := early["access-admin@example.com-administrator-"+account].Inputs
		if a["principalType"].StringValue() != "USER" || a["principalId"].StringValue() != "user-admin@example.com" ||
			a["targetId"].StringValue() != "account-"+account+"-id" {
			t.Fatal("wrong user access", account, a)
		}
	}
	if len(early) != 2 {
		t.Fatal("unexpected access", early)
	}

	s.IdentityCenter.GroupsSynced = true
	m = &mocks{instances: 1}
	if err := run(m, "example", s); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for name, r := range m.ofType("aws:ssoadmin/accountAssignment:AccountAssignment") {
		if want := map[bool]string{true: "USER", false: "GROUP"}[strings.Contains(name, "@")]; r.Inputs["principalType"].StringValue() != want {
			t.Fatal("wrong principal type", name)
		}
		got[name] = r.Inputs["principalId"].StringValue() + "@" + r.Inputs["targetId"].StringValue()
	}
	want := map[string]string{
		"access-admin@example.com-administrator-builder":  "user-admin@example.com@account-builder-id",
		"access-admin@example.com-administrator-logs":     "user-admin@example.com@account-logs-id",
		"access-platform-admins-administrator-management": "group-platform-admins@" + testAccount,
		"access-platform-admins-administrator-identity":   "group-platform-admins@account-identity-id",
		"access-platform-admins-administrator-ledger":     "group-platform-admins@account-ledger-id",
		"access-platform-admins-administrator-builder":    "group-platform-admins@account-builder-id",
		"access-platform-admins-administrator-logs":       "group-platform-admins@account-logs-id",
		"access-platform-readonly-readonly-identity":      "group-platform-readonly@account-identity-id",
		"access-platform-readonly-readonly-ledger":        "group-platform-readonly@account-ledger-id",
		"access-platform-readonly-readonly-builder":       "group-platform-readonly@account-builder-id",
		"access-platform-readonly-readonly-logs":          "group-platform-readonly@account-logs-id",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("access\n got %v\nwant %v", got, want)
	}
	for _, r := range m.resources {
		if strings.HasPrefix(r.TypeToken, "aws:identitystore/") {
			t.Fatal("the identity provider owns users and groups", r.Name)
		}
	}
}

func TestIdentityFailsClosed(t *testing.T) {
	s := example(t)
	s.IdentityCenter = IdentityCenter{Enabled: true, GroupsSynced: true}
	for _, m := range []*mocks{{instances: 0}, {instances: 2}, {instances: 1, missing: "admin@example.com"}} {
		if run(m, "example", s) == nil {
			t.Fatal("accepted", m.instances, m.missing)
		}
		if len(m.ofType("aws:ssoadmin/accountAssignment:AccountAssignment")) != 0 {
			t.Fatal("granted access")
		}
	}
}

func TestMissingGroupIsRefused(t *testing.T) {
	s := example(t)
	s.IdentityCenter = IdentityCenter{Enabled: true, GroupsSynced: true}
	m := &mocks{instances: 1, missing: "platform-admins"}
	if run(m, "example", s) == nil {
		t.Fatal("accepted a missing group")
	}
	for name := range m.ofType("aws:ssoadmin/accountAssignment:AccountAssignment") {
		if strings.Contains(name, "platform-") {
			t.Fatal("granted", name)
		}
	}
}

func TestInvalidSettings(t *testing.T) {
	for name, change := range map[string]func(*Settings){
		"any repository":        func(s *Settings) { s.GitHub.Subject = "repo:example@1/*:environment:production" },
		"any environment":       func(s *Settings) { s.GitHub.Subject = "repo:example@1/infra@2:ref:refs/heads/main" },
		"any branch":            func(s *Settings) { s.GitHub.Workflow = "example/infra/.github/workflows/aws.yml@refs/heads/x" },
		"no role name":          func(s *Settings) { s.GitHub.RoleName = "" },
		"bad bucket prefix":     func(s *Settings) { audited(s); s.AuditTrail.BucketPrefix = "Audit_Trail" },
		"no workflow":           func(s *Settings) { s.GitHub.Workflow = "" },
		"trail without service": func(s *Settings) { s.AuditTrail.Enabled = true; s.ServiceAccess = []string{"sso.amazonaws.com"} },
		"trail in root account": func(s *Settings) { audited(s); s.AuditTrail.Account = Management },
		"trail without region":  func(s *Settings) { audited(s); s.AuditTrail.Region = "" },
		"budget without limit":  func(s *Settings) { s.Budget.Enabled = true; s.Budget.MonthlyUSD = 0 },
		"budget without email":  func(s *Settings) { s.Budget.Enabled = true; s.Budget.Emails = nil },
		"budget with bad email": func(s *Settings) { s.Budget.Enabled = true; s.Budget.Emails = []string{"Me <me@example.com>"} },
		"budget email twice": func(s *Settings) {
			s.Budget.Enabled = true
			s.Budget.Emails = []string{"a@example.com", "a@example.com"}
		},
		"budget without name":    func(s *Settings) { s.Budget.Enabled = true; s.Budget.Name = "" },
		"page without service":   func(s *Settings) { paged(s); s.ServiceAccess = []string{"sso.amazonaws.com"} },
		"page without centre":    func(s *Settings) { paged(s); s.IdentityCenter = IdentityCenter{} },
		"page for management":    func(s *Settings) { paged(s); s.SignInPage.Access[0].Accounts = []string{Management} },
		"page grants nothing":    func(s *Settings) { paged(s); s.SignInPage.Access = nil },
		"page without session":   func(s *Settings) { paged(s); s.SignInPage.SessionName = "" },
		"page for unknown":       func(s *Settings) { paged(s); s.SignInPage.Access[0].Accounts = []string{"x"} },
		"no management account":  func(s *Settings) { s.ManagementAccountID = "" },
		"no profile":             func(s *Settings) { s.Profile = "" },
		"bad region":             func(s *Settings) { s.Region = "auto" },
		"no account limits":      func(s *Settings) { s.PolicyTypes = []string{"RESOURCE_CONTROL_POLICY"} },
		"bad policy type":        func(s *Settings) { s.PolicyTypes = append(s.PolicyTypes, "scp") },
		"no sign-in service":     func(s *Settings) { s.ServiceAccess = nil },
		"bad service":            func(s *Settings) { s.ServiceAccess = append(s.ServiceAccess, "example.com") },
		"adopted root account":   func(s *Settings) { s.Accounts["x"] = Account{Name: "X", ID: testAccount} },
		"adopted twice":          func(s *Settings) { s.Accounts["x"] = Account{Name: "X", ID: "333344445555"} },
		"adopted with email":     func(s *Settings) { s.Accounts["x"] = Account{"X", "x@example.com", "111111111111"} },
		"no accounts":            func(s *Settings) { s.Accounts = nil },
		"reserved account":       func(s *Settings) { s.Accounts[Management] = Account{Name: "M", Email: "m@example.com"} },
		"shared email":           func(s *Settings) { s.Accounts["x"] = Account{Name: "X", Email: "AWS+logs@example.com"} },
		"shared name":            func(s *Settings) { s.Accounts["x"] = Account{Name: "LOGS", Email: "x@example.com"} },
		"bad email":              func(s *Settings) { s.Accounts["x"] = Account{Name: "X", Email: "X <x@example.com>"} },
		"groups without centre":  func(s *Settings) { s.IdentityCenter.GroupsSynced = true },
		"long session":           func(s *Settings) { s.PermissionSets["x"] = PermissionSet{Name: "X", SessionDuration: "PT13H"} },
		"empty permission set":   func(s *Settings) { s.PermissionSets["x"] = PermissionSet{Name: "X", SessionDuration: "PT1H"} },
		"unknown permission set": func(s *Settings) { s.Access[0].PermissionSet = "x" },
		"unknown account":        func(s *Settings) { s.Access[0].Accounts = []string{"x"} },
		"user and group":         func(s *Settings) { s.Access[0].Group = "platform-admins" },
		"bad user":               func(s *Settings) { s.Access[0].User = "Admin" },
		"no principal":           func(s *Settings) { s.Access[0].User = "" },
		"repeated access":        func(s *Settings) { s.Access = append(s.Access, s.Access[0]) },
	} {
		s := example(t)
		change(&s)
		m := &mocks{}
		if run(m, "example", s) == nil {
			t.Error("accepted", name)
		}
		if len(m.ofType("pulumi:providers:aws")) != 0 {
			t.Error("reached AWS", name)
		}
	}
}

func TestAdoptionChecksWhatIsInAWS(t *testing.T) {
	unknown := example(t)
	unknown.Accounts["x"] = Account{Name: "X", ID: "111111111111"}
	for name, c := range map[string]struct {
		m *mocks
		s Settings
	}{
		"another manager": {&mocks{manager: "111111111111"}, example(t)},
		"another name":    {&mocks{renamed: true}, example(t)},
		"not a member":    {&mocks{}, unknown},
	} {
		if run(c.m, "example", c.s) == nil {
			t.Error("accepted", name)
		}
	}
}

func audited(s *Settings) { s.AuditTrail.Enabled = true }

func TestGitHubSignInIsLimitedToOneWorkflow(t *testing.T) {
	m := &mocks{}
	if err := run(m, "example", example(t)); err != nil {
		t.Fatal(err)
	}
	role := m.ofType("aws:iam/role:Role")["github-deploy"]
	var trust struct {
		Statement []struct {
			Principal map[string]string
			Condition map[string]map[string]string
		}
	}
	if err := json.Unmarshal([]byte(role.Inputs["assumeRolePolicy"].StringValue()), &trust); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{"StringEquals": {
		"token.actions.githubusercontent.com:aud":              "sts.amazonaws.com",
		"token.actions.githubusercontent.com:sub":              "repo:example@1001/infra@2002:environment:production",
		"token.actions.githubusercontent.com:job_workflow_ref": "example/infra/.github/workflows/aws.yml@refs/heads/main",
	}}
	// Evaluate the emitted conditions the way AWS reads StringEquals: every key must be
	// present and equal. Only the genuine job may pass.
	genuine := map[string]string{}
	for k, v := range want["StringEquals"] {
		genuine[k] = v
	}
	allowed := func(claims map[string]string) bool {
		for k, v := range trust.Statement[0].Condition["StringEquals"] {
			if claims[k] != v {
				return false
			}
		}
		return true
	}
	if !allowed(genuine) {
		t.Fatal("the genuine workflow is refused")
	}
	for claim, others := range map[string][]string{
		"aud":              {"", "https://github.com/example"},
		"sub":              {"", "repo:other@1001/infra@2002:environment:production", "repo:example@1001/infra@2002:environment:staging", "repo:example@1001/infra@2002:pull_request", "repo:example/infra:environment:production"},
		"job_workflow_ref": {"", "example/infra/.github/workflows/ci.yml@refs/heads/main", "example/infra/.github/workflows/aws.yml@refs/heads/feature", "other/infra/.github/workflows/aws.yml@refs/heads/main"},
	} {
		for _, other := range others {
			claims := map[string]string{}
			for k, v := range genuine {
				claims[k] = v
			}
			if claims[gitHubIssuer+":"+claim] = other; allowed(claims) {
				t.Errorf("accepted %s %q", claim, other)
			}
		}
	}
	if len(trust.Statement) != 1 || !reflect.DeepEqual(trust.Statement[0].Condition, want) ||
		trust.Statement[0].Principal["Federated"] != "arn:github" || !role.RegisterRPC.GetProtect() {
		t.Fatal("wrong trust", trust)
	}
}

func TestAuditTrail(t *testing.T) {
	s := example(t)
	audited(&s)
	m := &mocks{}
	if err := run(m, "example", s); err != nil {
		t.Fatal(err)
	}
	logs := m.ofType("pulumi:providers:aws")["logs"].Inputs
	if !strings.Contains(logs["assumeRoles"].String(), "arn:aws:iam::account-logs-id:role/OrganizationAccountAccessRole") ||
		!strings.Contains(logs["allowedAccountIds"].String(), "account-logs-id") || !logs["skipCredentialsValidation"].BoolValue() {
		t.Fatal("wrong LOGS provider", logs)
	}
	stored := 0
	for _, r := range m.resources {
		if strings.HasPrefix(r.TypeToken, "aws:s3/") {
			stored++
			if !strings.Contains(r.Provider, "::logs::") || !r.RegisterRPC.GetProtect() || !r.RegisterRPC.GetRetainOnDelete() {
				t.Fatal("records are in the wrong account or unprotected", r.TypeToken, r.Provider)
			}
		}
	}
	if stored != 5 {
		t.Fatal("unexpected bucket resources", stored)
	}
	policy := m.ofType("aws:s3/bucketPolicy:BucketPolicy")["audit-trail"].Inputs["policy"].StringValue()
	for _, want := range []string{
		"/AWSLogs/111122223333/*", "/AWSLogs/o-live/*", "aws:SecureTransport",
		"arn:aws:cloudtrail:eu-west-2:111122223333:trail/example-organisation",
	} {
		if !strings.Contains(policy, want) {
			t.Fatal("bucket policy lacks", want)
		}
	}
	trail := m.ofType("aws:cloudtrail/trail:Trail")["organisation"]
	for _, on := range []resource.PropertyKey{"isOrganizationTrail", "isMultiRegionTrail", "enableLogFileValidation", "enableLogging"} {
		if !trail.Inputs[on].BoolValue() {
			t.Fatal("trail is missing", on)
		}
	}
	if !strings.Contains(trail.Provider, "::management::") || !trail.RegisterRPC.GetProtect() {
		t.Fatal("trail must belong to the management account", trail.Provider)
	}
}

func paged(s *Settings) {
	s.SignInPage.Enabled = true
	s.IdentityCenter.Enabled = true
	s.ServiceAccess = append(s.ServiceAccess, accountAccessService)
}

func TestSignInPage(t *testing.T) {
	s := example(t)
	paged(&s)
	s.SignInPage.Access = append(s.SignInPage.Access, Access{Group: "platform-admins", PermissionSet: "administrator", Accounts: []string{"builder"}})
	entitlements := func(s Settings) (*mocks, map[string]pulumi.MockResourceArgs) {
		m := &mocks{instances: 1}
		if err := run(m, "example", s); err != nil {
			t.Fatal(err)
		}
		return m, m.ofType("aws:accountaccess/entitlement:Entitlement")
	}
	if _, early := entitlements(s); len(early) != 2 {
		t.Fatal("a group was used before it was synced", early)
	}
	s.IdentityCenter.GroupsSynced = true
	m, got := entitlements(s)
	if len(got) != 3 {
		t.Fatal("wrong entitlements", got)
	}
	for name, want := range map[string][2]string{
		"sign-in-admin@example.com-administrator-builder": {"user-admin@example.com", "arn:sign-in-administrator-builder"},
		"sign-in-admin@example.com-administrator-logs":    {"user-admin@example.com", "arn:sign-in-administrator-logs"},
		"sign-in-platform-admins-administrator-builder":   {"group-platform-admins", "arn:sign-in-administrator-builder"},
	} {
		if in := got[name].Inputs["entitlement"].String(); !strings.Contains(in, want[0]) || !strings.Contains(in, want[1]) || !strings.Contains(got[name].Provider, "::management::") {
			t.Error("wrong entitlement", name, in)
		}
	}
	roles := 0
	for name, r := range m.ofType("aws:iam/role:Role") {
		account, ok := strings.CutPrefix(name, "sign-in-administrator-")
		if !ok {
			continue
		}
		roles++
		var trust struct{ Statement []map[string]any }
		if err := json.Unmarshal([]byte(r.Inputs["assumeRolePolicy"].StringValue()), &trust); err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{"Effect": "Allow", "Principal": map[string]any{"Service": "account-access.amazonaws.com"},
			"Action": []any{"sts:AssumeRole", "sts:SetContext"},
			"Condition": map[string]any{"StringEquals": map[string]any{
				"aws:SourceAccount": testAccount, "aws:SourceArn": "arn:aws:account-access:us-east-1:" + testAccount + ":application/app"}}}}
		if !reflect.DeepEqual(trust.Statement, want) || !strings.Contains(r.Provider, "::sign-in-"+account+"::") || r.Inputs["maxSessionDuration"].NumberValue() != 3600 {
			t.Error("wrong role", name, trust, r.Provider)
		}
		provider := m.ofType("pulumi:providers:aws")["sign-in-"+account].Inputs
		if !strings.Contains(provider["allowedAccountIds"].String(), "account-"+account+"-id") {
			t.Error("role could be made in another account", provider)
		}
	}
	if roles != 2 {
		t.Error("expected one role for each account", roles)
	}

	other := &mocks{instances: 1, elsewhere: true}
	if run(other, "example", s) == nil || len(other.ofType("aws:accountaccess/entitlement:Entitlement")) != 0 {
		t.Error("used another account's application")
	}
}

func TestBudget(t *testing.T) {
	s := example(t)
	s.Budget.Enabled = true
	m := &mocks{instances: 1}
	if err := run(m, "example", s); err != nil {
		t.Fatal(err)
	}
	b, ok := m.ofType("aws:budgets/budget:Budget")["budget"]
	in := b.Inputs
	if !ok || in["accountId"].StringValue() != testAccount || in["limitAmount"].StringValue() != "100" || in["limitUnit"].StringValue() != "USD" ||
		in["timeUnit"].StringValue() != "MONTHLY" || in["budgetType"].StringValue() != "COST" || in["costFilters"].HasValue() || !strings.Contains(b.Provider, "::management::") {
		t.Fatal("wrong budget", in)
	}
	kinds := []string{}
	for _, n := range in["notifications"].ArrayValue() {
		o := n.ObjectValue()
		kinds = append(kinds, o["notificationType"].StringValue())
		if o["threshold"].NumberValue() != 100 || o["comparisonOperator"].StringValue() != "GREATER_THAN" || !strings.Contains(o["subscriberEmailAddresses"].String(), "billing@example.com") {
			t.Error("wrong notification", o)
		}
	}
	if !reflect.DeepEqual(kinds, []string{"ACTUAL", "FORECASTED"}) {
		t.Error("wrong notifications", kinds)
	}
	s.Budget = Budget{}
	m = &mocks{instances: 1}
	if err := run(m, "example", s); err != nil || len(m.ofType("aws:budgets/budget:Budget")) != 0 {
		t.Error("a budget that is off was made", err)
	}
}
