package organisation

import (
	"fmt"
	"path"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/identitystore"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ssoadmin"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func deployIdentity(ctx *pulumi.Context, provider *aws.Provider, s Settings, accounts pulumi.StringMap) error {
	instances, err := ssoadmin.GetInstances(ctx, &ssoadmin.GetInstancesArgs{}, pulumi.Provider(provider))
	if err != nil {
		return err
	}
	if len(instances.Arns) != 1 || len(instances.IdentityStoreIds) != 1 {
		return fmt.Errorf("expected one Identity Center instance in %s, found %d", s.Region, len(instances.Arns))
	}
	instance, store := instances.Arns[0], instances.IdentityStoreIds[0]

	sets := map[string]*ssoadmin.PermissionSet{}
	policies := map[string][]pulumi.Resource{}
	for _, k := range sortedKeys(s.PermissionSets) {
		p := s.PermissionSets[k]
		set, err := ssoadmin.NewPermissionSet(ctx, "permission-set-"+k, &ssoadmin.PermissionSetArgs{
			InstanceArn:     pulumi.String(instance),
			Name:            pulumi.String(p.Name),
			Description:     pulumi.String(p.Description),
			SessionDuration: pulumi.String(p.SessionDuration),
		}, pulumi.Provider(provider))
		if err != nil {
			return err
		}
		sets[k] = set
		for _, arn := range p.ManagedPolicies {
			attachment, err := ssoadmin.NewManagedPolicyAttachment(ctx, "policy-"+k+"-"+path.Base(arn), &ssoadmin.ManagedPolicyAttachmentArgs{
				InstanceArn:      pulumi.String(instance),
				PermissionSetArn: set.Arn,
				ManagedPolicyArn: pulumi.String(arn),
			}, pulumi.Provider(provider))
			if err != nil {
				return err
			}
			policies[k] = append(policies[k], attachment)
		}
	}

	grants, err := s.grants()
	if err != nil {
		return err
	}
	principals := map[string]string{}
	for _, g := range grants {
		if !g.user && !s.IdentityCenter.GroupsSynced {
			continue
		}
		if principals[g.principal] == "" {
			if principals[g.principal], err = principalID(ctx, provider, store, g); err != nil {
				return err
			}
		}
		kind := "GROUP"
		if g.user {
			kind = "USER"
		}
		if _, err := ssoadmin.NewAccountAssignment(ctx, g.name(), &ssoadmin.AccountAssignmentArgs{
			InstanceArn:      pulumi.String(instance),
			PermissionSetArn: sets[g.permissionSet].Arn,
			PrincipalId:      pulumi.String(principals[g.principal]),
			PrincipalType:    pulumi.String(kind),
			TargetId:         accounts[g.account],
			TargetType:       pulumi.String("AWS_ACCOUNT"),
		}, pulumi.Provider(provider), pulumi.DependsOn(policies[g.permissionSet])); err != nil {
			return err
		}
	}
	return nil
}

// principalID finds an existing user or group. This package never creates either.
func principalID(ctx *pulumi.Context, provider *aws.Provider, store string, g grant) (string, error) {
	if g.user {
		found, err := identitystore.LookupUser(ctx, &identitystore.LookupUserArgs{
			IdentityStoreId: store,
			AlternateIdentifier: &identitystore.GetUserAlternateIdentifier{
				UniqueAttribute: &identitystore.GetUserAlternateIdentifierUniqueAttribute{
					AttributePath: "UserName", AttributeValue: g.principal,
				},
			},
		}, pulumi.Provider(provider))
		if err != nil {
			return "", fmt.Errorf("user %s is not in Identity Center: %w", g.principal, err)
		}
		if found.UserName != g.principal || found.UserId == "" {
			return "", fmt.Errorf("user %s: Identity Center returned %q", g.principal, found.UserName)
		}
		return found.UserId, nil
	}
	found, err := identitystore.LookupGroup(ctx, &identitystore.LookupGroupArgs{
		IdentityStoreId: store,
		AlternateIdentifier: &identitystore.GetGroupAlternateIdentifier{
			UniqueAttribute: &identitystore.GetGroupAlternateIdentifierUniqueAttribute{
				AttributePath: "DisplayName", AttributeValue: g.principal,
			},
		},
	}, pulumi.Provider(provider))
	if err != nil {
		return "", fmt.Errorf("group %s is not in Identity Center; check the group sync: %w", g.principal, err)
	}
	if found.DisplayName != g.principal || found.GroupId == "" {
		return "", fmt.Errorf("group %s: Identity Center returned %q", g.principal, found.DisplayName)
	}
	return found.GroupId, nil
}
