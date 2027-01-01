package organisation

import (
	"fmt"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/organizations"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Deploy declares every resource at the top level of the caller's stack. Resource names
// are part of the contract: renaming one would replace a live resource.
func Deploy(ctx *pulumi.Context, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	provider, err := aws.NewProvider(ctx, "management", &aws.ProviderArgs{
		Profile: pulumi.String(s.Profile),
		Region:  pulumi.String(s.Region),
		// Pulumi's extra check before configuring ignores Profile and sends any
		// keys in the environment to AWS. The provider still checks the account below.
		SkipCredentialsValidation: pulumi.Bool(true),
		// The provider refuses credentials for any other account.
		AllowedAccountIds: pulumi.StringArray{pulumi.String(s.ManagementAccountID)},
	})
	if err != nil {
		return err
	}

	// The organisation already exists. Reading it gives the IDs to adopt.
	live, err := organizations.LookupOrganization(ctx, &organizations.LookupOrganizationArgs{}, pulumi.Provider(provider))
	if err != nil {
		return err
	}
	if live.MasterAccountId != s.ManagementAccountID || live.Id == "" {
		return fmt.Errorf("account %s does not manage this organisation", s.ManagementAccountID)
	}

	// Closing an account is slow to undo, so an ordinary change can remove neither
	// the organisation nor its accounts.
	options := func(importID string, extra ...pulumi.ResourceOption) []pulumi.ResourceOption {
		out := append(extra, pulumi.Provider(provider), pulumi.Protect(true), pulumi.RetainOnDelete(true))
		if importID != "" {
			out = append(out, pulumi.Import(pulumi.ID(importID)))
		}
		return out
	}
	organization, err := organizations.NewOrganization(ctx, "organisation", &organizations.OrganizationArgs{
		FeatureSet:                 pulumi.String("ALL"),
		AwsServiceAccessPrincipals: pulumi.ToStringArray(s.ServiceAccess),
		EnabledPolicyTypes:         pulumi.ToStringArray(s.PolicyTypes),
	}, options(live.Id)...)
	if err != nil {
		return err
	}

	ids := pulumi.StringMap{Management: pulumi.String(s.ManagementAccountID)}
	for _, k := range sortedKeys(s.Accounts) {
		a := s.Accounts[k]
		if a.ID != "" {
			if a.Email, err = liveEmail(live, a); err != nil {
				return err
			}
		}
		account, err := organizations.NewAccount(ctx, "account-"+k, &organizations.AccountArgs{
			Name:            pulumi.String(a.Name),
			Email:           pulumi.String(a.Email),
			CloseOnDeletion: pulumi.Bool(false),
		}, options(a.ID, pulumi.DependsOn([]pulumi.Resource{organization}))...)
		if err != nil {
			return err
		}
		ids[k] = account.ID().ToStringOutput()
	}
	ctx.Export("organizationId", organization.ID())
	ctx.Export("accountIds", ids)

	if err := deployGitHub(ctx, provider, s.GitHub); err != nil {
		return err
	}
	if s.AuditTrail.Enabled {
		account := ids[s.AuditTrail.Account].ToStringPtrOutput().Elem()
		if err := deployAuditTrail(ctx, provider, s, live.Id, account, organization); err != nil {
			return err
		}
	}
	if s.Budget.Enabled {
		if err := deployBudget(ctx, provider, s, organization); err != nil {
			return err
		}
	}
	if !s.IdentityCenter.Enabled {
		return nil
	}
	if err := deployIdentity(ctx, provider, s, ids); err != nil {
		return err
	}
	if !s.SignInPage.Enabled {
		return nil
	}
	return deploySignInPage(ctx, provider, s, ids, organization)
}

// liveEmail finds an adopted account and checks it is the one the inventory names.
func liveEmail(live *organizations.LookupOrganizationResult, a Account) (string, error) {
	for _, found := range live.NonMasterAccounts {
		if found.Id == a.ID {
			if found.Name != a.Name {
				return "", fmt.Errorf("account %s is named %q in AWS, not %q", a.ID, found.Name, a.Name)
			}
			return found.Email, nil
		}
	}
	return "", fmt.Errorf("account %s (%s) is not in the organisation", a.ID, a.Name)
}
