// Package organisation manages an AWS organisation, its member accounts, who can sign
// in to them, a deploy role for one GitHub workflow, and an audit trail. People and
// group membership belong to the identity provider. See specs/aws/organisation.txt.
package organisation

import (
	"fmt"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"strings"
)

// Management is the access target that means the organisation's own root account.
const Management = "management"

type Settings struct {
	ManagementAccountID string `json:"managementAccountId"`
	// Profile is the only source of AWS credentials. The environment's AWS_* variables
	// may belong to an S3-compatible state backend, so they are never used here.
	Profile string `json:"profile"`
	Region  string `json:"region"`
	// ServiceAccess lists every AWS service trusted across the organisation.
	// Deploying removes any service that is not listed.
	ServiceAccess []string `json:"serviceAccess"`
	// PolicyTypes lists the organisation policy types. Unlisted ones are switched off.
	PolicyTypes    []string                 `json:"policyTypes"`
	Accounts       map[string]Account       `json:"accounts"`
	IdentityCenter IdentityCenter           `json:"identityCenter"`
	PermissionSets map[string]PermissionSet `json:"permissionSets"`
	Access         []Access                 `json:"access"`
	GitHub         GitHub                   `json:"github"`
	AuditTrail     AuditTrail               `json:"auditTrail"`
	SignInPage     SignInPage               `json:"signInPage"`
	Budget         Budget                   `json:"budget"`
}

// Account is created, or adopted when ID is set.
type Account struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	ID    string `json:"id"`
}

// IdentityCenter records the two steps that have no AWS API.
type IdentityCenter struct {
	Enabled      bool `json:"enabled"`
	GroupsSynced bool `json:"groupsSynced"`
}

type PermissionSet struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	SessionDuration string   `json:"sessionDuration"`
	ManagedPolicies []string `json:"managedPolicies"`
}

// Access names either a group or one existing Identity Center user.
type Access struct {
	Group         string   `json:"group"`
	User          string   `json:"user"`
	PermissionSet string   `json:"permissionSet"`
	Accounts      []string `json:"accounts"`
}

var (
	policyType       = regexp.MustCompile(`^[A-Z_]+$`)
	accountID        = regexp.MustCompile(`^[0-9]{12}$`)
	servicePrincipal = regexp.MustCompile(`^[a-z0-9.-]+\.amazonaws\.com$`)
	region           = regexp.MustCompile(`^[a-z]{2}-[a-z]+-[0-9]$`)
	key              = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	permissionName   = regexp.MustCompile(`^[\w+=,.@-]{1,32}$`)
	sessionDuration  = regexp.MustCompile(`^PT([1-9]|1[0-2])H$`)
	managedPolicy    = regexp.MustCompile(`^arn:aws:iam::aws:policy/[\w+=,.@/-]+$`)
)

func (s Settings) Validate() error {
	if !accountID.MatchString(s.ManagementAccountID) {
		return fmt.Errorf("managementAccountId must be the 12-digit ID of the management account")
	}
	if strings.TrimSpace(s.Profile) == "" {
		return fmt.Errorf("profile is required: without it the provider could use the state backend's keys")
	}
	if !region.MatchString(s.Region) {
		return fmt.Errorf("region %q is not an AWS region", s.Region)
	}
	for i, p := range s.ServiceAccess {
		if !servicePrincipal.MatchString(p) || slices.Contains(s.ServiceAccess[:i], p) {
			return fmt.Errorf("serviceAccess has an invalid or repeated service %q", p)
		}
	}
	if !slices.Contains(s.ServiceAccess, "sso.amazonaws.com") {
		return fmt.Errorf("serviceAccess must keep sso.amazonaws.com, or sign-in stops")
	}
	for i, p := range s.PolicyTypes {
		if !policyType.MatchString(p) || slices.Contains(s.PolicyTypes[:i], p) {
			return fmt.Errorf("policyTypes has an invalid or repeated type %q", p)
		}
	}
	if !slices.Contains(s.PolicyTypes, "SERVICE_CONTROL_POLICY") {
		return fmt.Errorf("policyTypes must keep SERVICE_CONTROL_POLICY, which limits every account")
	}
	if err := s.validateAccounts(); err != nil {
		return err
	}
	if s.IdentityCenter.GroupsSynced && !s.IdentityCenter.Enabled {
		return fmt.Errorf("identityCenter.groupsSynced needs identityCenter.enabled")
	}
	if err := s.validatePermissionSets(); err != nil {
		return err
	}
	if _, err := s.grants(); err != nil {
		return err
	}
	if err := s.GitHub.validate(); err != nil {
		return err
	}
	if err := s.validateAuditTrail(); err != nil {
		return err
	}
	if err := s.validateSignInPage(); err != nil {
		return err
	}
	return s.Budget.validate()
}

func (s Settings) validateAccounts() error {
	if len(s.Accounts) == 0 {
		return fmt.Errorf("at least one account is required")
	}
	names, emails, ids := map[string]bool{}, map[string]bool{}, map[string]bool{s.ManagementAccountID: true}
	for _, k := range sortedKeys(s.Accounts) {
		a := s.Accounts[k]
		if !key.MatchString(k) || k == Management {
			return fmt.Errorf("account key %q is invalid or reserved", k)
		}
		if a.Name == "" || len(a.Name) > 50 || names[a.Name] {
			return fmt.Errorf("account %s needs a unique name of at most 50 characters", k)
		}
		names[a.Name] = true
		if a.ID != "" {
			if !accountID.MatchString(a.ID) || ids[a.ID] {
				return fmt.Errorf("account %s needs a unique 12-digit id", k)
			}
			if a.Email != "" {
				return fmt.Errorf("account %s already exists, so AWS supplies its email", k)
			}
			ids[a.ID] = true
			continue
		}
		address, err := mail.ParseAddress(a.Email)
		email := strings.ToLower(a.Email)
		if err != nil || address.Address != a.Email || len(a.Email) > 64 || emails[email] {
			return fmt.Errorf("account %s needs a unique email of at most 64 characters", k)
		}
		emails[email] = true
	}
	return nil
}

func (s Settings) validatePermissionSets() error {
	names := map[string]bool{}
	for _, k := range sortedKeys(s.PermissionSets) {
		p := s.PermissionSets[k]
		if !key.MatchString(k) || !permissionName.MatchString(p.Name) || names[p.Name] {
			return fmt.Errorf("permission set %q needs a valid key and a unique valid name", k)
		}
		names[p.Name] = true
		if !sessionDuration.MatchString(p.SessionDuration) {
			return fmt.Errorf("permission set %s needs a session of PT1H to PT12H", k)
		}
		if len(p.ManagedPolicies) == 0 {
			return fmt.Errorf("permission set %s grants nothing", k)
		}
		seen := map[string]bool{}
		for _, arn := range p.ManagedPolicies {
			if !managedPolicy.MatchString(arn) || seen[arn] {
				return fmt.Errorf("permission set %s has an invalid or repeated policy %q", k, arn)
			}
			seen[arn] = true
		}
	}
	return nil
}

// grant is one group or user holding one permission set in one account.
type grant struct {
	principal, permissionSet, account string
	user                              bool
}

func (g grant) name() string {
	return "access-" + g.principal + "-" + g.permissionSet + "-" + g.account
}

func (s Settings) grants() ([]grant, error) { return s.grantsFrom(s.Access) }

func (s Settings) grantsFrom(access []Access) ([]grant, error) {
	var out []grant
	seen := map[string]bool{}
	for _, a := range access {
		principal, user := a.Group, a.User != ""
		if user {
			principal = a.User
			address, err := mail.ParseAddress(a.User)
			if a.Group != "" || err != nil || address.Address != a.User || strings.ToLower(a.User) != a.User {
				return nil, fmt.Errorf("access for user %q needs one lower-case email and no group", a.User)
			}
		} else if !key.MatchString(a.Group) {
			return nil, fmt.Errorf("group %q must be a lower-case name such as platform-admins", a.Group)
		}
		if _, ok := s.PermissionSets[a.PermissionSet]; !ok {
			return nil, fmt.Errorf("%s uses unknown permission set %q", principal, a.PermissionSet)
		}
		if len(a.Accounts) == 0 {
			return nil, fmt.Errorf("%s names no accounts", principal)
		}
		for _, account := range a.Accounts {
			if _, ok := s.Accounts[account]; !ok && account != Management {
				return nil, fmt.Errorf("%s uses unknown account %q", principal, account)
			}
			g := grant{principal, a.PermissionSet, account, user}
			if seen[g.name()] {
				return nil, fmt.Errorf("%s is declared twice", g.name())
			}
			seen[g.name()] = true
			out = append(out, g)
		}
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
