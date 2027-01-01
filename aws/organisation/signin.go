package organisation

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/accountaccess"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ssoadmin"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const accountAccessService = "account-access.amazonaws.com"

// SignInPage adds member accounts to the "AWS sign-ins" page, which lists roles granted
// through AWS's account access manager. It doesn't list permission sets.
type SignInPage struct {
	Enabled bool `json:"enabled"`
	// SessionName identifies this project in each member account's own records.
	SessionName string `json:"sessionName"`
	// Access uses the policies and session length of the permission set it names.
	Access []Access `json:"access"`
}

func (s Settings) validateSignInPage() error {
	if !s.SignInPage.Enabled {
		return nil
	}
	if !s.IdentityCenter.Enabled {
		return fmt.Errorf("signInPage needs identityCenter.enabled")
	}
	if !roleName.MatchString(s.SignInPage.SessionName) {
		return fmt.Errorf("signInPage needs a valid sessionName")
	}
	for _, service := range s.ServiceAccess {
		if service == accountAccessService {
			_, err := s.signInGrants()
			return err
		}
	}
	return fmt.Errorf("signInPage needs %s in serviceAccess", accountAccessService)
}

func (s Settings) signInGrants() ([]grant, error) {
	if len(s.SignInPage.Access) == 0 {
		return nil, fmt.Errorf("signInPage grants nothing")
	}
	grants, err := s.grantsFrom(s.SignInPage.Access)
	if err != nil {
		return nil, fmt.Errorf("signInPage: %w", err)
	}
	for _, g := range grants {
		if g.account == Management {
			return nil, fmt.Errorf("signInPage covers member accounts only; AWS adds the management account itself")
		}
	}
	return grants, nil
}

// deploySignInPage makes one role for each permission set and account, and links each
// user or group to it. Only this organisation's own application may use the role.
func deploySignInPage(ctx *pulumi.Context, management *aws.Provider, s Settings, accounts pulumi.StringMap, organization pulumi.Resource) error {
	grants, err := s.signInGrants()
	if err != nil {
		return err
	}
	instances, err := ssoadmin.GetInstances(ctx, &ssoadmin.GetInstancesArgs{}, pulumi.Provider(management))
	if err != nil {
		return err
	}
	if len(instances.Arns) != 1 || len(instances.IdentityStoreIds) != 1 {
		return fmt.Errorf("expected one Identity Center instance in %s, found %d", s.Region, len(instances.Arns))
	}
	application, err := accountaccess.LookupApplication(ctx, &accountaccess.LookupApplicationArgs{
		IdentityCenterInstanceArn: &instances.Arns[0],
	}, pulumi.Provider(management))
	if err != nil {
		return fmt.Errorf("account access manager is not set up for this Identity Center: %w", err)
	}
	if want := "arn:aws:account-access:" + s.Region + ":" + s.ManagementAccountID + ":application/"; !strings.HasPrefix(application.Arn, want) {
		return fmt.Errorf("account access application %q is not in the management account", application.Arn)
	}

	providers, roles, principals := map[string]*aws.Provider{}, map[string]*iam.Role{}, map[string]string{}
	policies := map[string][]pulumi.Resource{}
	for _, g := range grants {
		if !g.user && !s.IdentityCenter.GroupsSynced {
			continue
		}
		if principals[g.principal] == "" {
			if principals[g.principal], err = principalID(ctx, management, instances.IdentityStoreIds[0], g); err != nil {
				return err
			}
		}
		if providers[g.account] == nil {
			account := accounts[g.account].ToStringPtrOutput().Elem()
			if providers[g.account], err = aws.NewProvider(ctx, "sign-in-"+g.account, &aws.ProviderArgs{
				Profile:                   pulumi.String(s.Profile),
				Region:                    pulumi.String(s.Region),
				SkipCredentialsValidation: pulumi.Bool(true),
				AllowedAccountIds:         pulumi.StringArray{account},
				AssumeRoles: aws.ProviderAssumeRoleArray{aws.ProviderAssumeRoleArgs{
					RoleArn:     pulumi.Sprintf("arn:aws:iam::%s:role/OrganizationAccountAccessRole", account),
					SessionName: pulumi.String(s.SignInPage.SessionName),
				}},
			}); err != nil {
				return err
			}
		}
		name := "sign-in-" + g.permissionSet + "-" + g.account
		if roles[name] == nil {
			if roles[name], policies[name], err = signInRole(ctx, providers[g.account], name, application.Arn, s, s.PermissionSets[g.permissionSet]); err != nil {
				return err
			}
		}
		who := accountaccess.EntitlementEntitlementPrincipalRolePrincipalIdentityCenterArgs{GroupId: pulumi.String(principals[g.principal])}
		if g.user {
			who = accountaccess.EntitlementEntitlementPrincipalRolePrincipalIdentityCenterArgs{UserId: pulumi.String(principals[g.principal])}
		}
		if _, err := accountaccess.NewEntitlement(ctx, "sign-in-"+g.principal+"-"+g.permissionSet+"-"+g.account, &accountaccess.EntitlementArgs{
			ApplicationArn: pulumi.String(application.Arn),
			Entitlement: accountaccess.EntitlementEntitlementArgs{
				PrincipalRole: accountaccess.EntitlementEntitlementPrincipalRoleArgs{
					Principal: accountaccess.EntitlementEntitlementPrincipalRolePrincipalArgs{IdentityCenter: who},
					RoleArn:   roles[name].Arn,
				},
			},
		}, pulumi.Provider(management), pulumi.DependsOn(append(policies[name], organization))); err != nil {
			return err
		}
	}
	return nil
}

func signInRole(ctx *pulumi.Context, member *aws.Provider, name, application string, s Settings, p PermissionSet) (*iam.Role, []pulumi.Resource, error) {
	hours, err := strconv.Atoi(strings.Trim(p.SessionDuration, "PTH"))
	if err != nil {
		return nil, nil, err
	}
	role, err := iam.NewRole(ctx, name, &iam.RoleArgs{
		Name:               pulumi.String("SignIn" + p.Name),
		Description:        pulumi.String(p.Description),
		MaxSessionDuration: pulumi.Int(hours * 3600),
		AssumeRolePolicy: pulumi.JSONMarshal(pulumi.Map{
			"Version": pulumi.String("2012-10-17"),
			"Statement": pulumi.Array{pulumi.Map{
				"Effect":    pulumi.String("Allow"),
				"Principal": pulumi.StringMap{"Service": pulumi.String(accountAccessService)},
				"Action":    pulumi.ToStringArray([]string{"sts:AssumeRole", "sts:SetContext"}),
				"Condition": pulumi.Map{"StringEquals": pulumi.StringMap{
					"aws:SourceAccount": pulumi.String(s.ManagementAccountID),
					"aws:SourceArn":     pulumi.String(application),
				}},
			}},
		}),
	}, pulumi.Provider(member))
	if err != nil {
		return nil, nil, err
	}
	var attached []pulumi.Resource
	for _, arn := range p.ManagedPolicies {
		a, err := iam.NewRolePolicyAttachment(ctx, name+"-"+arn[strings.LastIndex(arn, "/")+1:], &iam.RolePolicyAttachmentArgs{
			Role: role.Name, PolicyArn: pulumi.String(arn),
		}, pulumi.Provider(member))
		if err != nil {
			return nil, nil, err
		}
		attached = append(attached, a)
	}
	return role, attached, nil
}
