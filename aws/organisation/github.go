package organisation

import (
	"fmt"
	"regexp"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const (
	gitHubIssuer = "token.actions.githubusercontent.com"
	stsAudience  = "sts.amazonaws.com"
)

// GitHub names the only job that may deploy this project.
type GitHub struct {
	// Subject is the token subject: the repository, with its permanent IDs, and the
	// environment whose reviewers must approve the job.
	Subject string `json:"subject"`
	// Workflow is the workflow file and branch. Other workflows that use the same
	// environment are refused.
	Workflow        string `json:"workflow"`
	RoleName        string `json:"roleName"`
	RoleDescription string `json:"roleDescription"`
}

var (
	roleName       = regexp.MustCompile(`^[\w+=,.@-]{1,64}$`)
	gitHubSubject  = regexp.MustCompile(`^repo:[\w.-]+@[0-9]+/[\w.-]+@[0-9]+:environment:production$`)
	gitHubWorkflow = regexp.MustCompile(`^[\w.-]+/[\w.-]+/\.github/workflows/[\w-]+\.yml@refs/heads/main$`)
)

func (g GitHub) validate() error {
	if !gitHubSubject.MatchString(g.Subject) {
		return fmt.Errorf("github.subject must name one repository with its IDs and the production environment")
	}
	if !gitHubWorkflow.MatchString(g.Workflow) {
		return fmt.Errorf("github.workflow must name one workflow file on main")
	}
	if !roleName.MatchString(g.RoleName) {
		return fmt.Errorf("github.roleName must be a valid role name")
	}
	return nil
}

// deployGitHub lets the approved GitHub job sign in without a stored key. The role
// controls the organisation, so it is as powerful as an administrator.
func deployGitHub(ctx *pulumi.Context, provider *aws.Provider, g GitHub) error {
	options := []pulumi.ResourceOption{pulumi.Provider(provider), pulumi.Protect(true)}
	issuer, err := iam.NewOpenIdConnectProvider(ctx, "github", &iam.OpenIdConnectProviderArgs{
		Url:           pulumi.String("https://" + gitHubIssuer),
		ClientIdLists: pulumi.StringArray{pulumi.String(stsAudience)},
	}, options...)
	if err != nil {
		return err
	}
	role, err := iam.NewRole(ctx, "github-deploy", &iam.RoleArgs{
		Name:               pulumi.String(g.RoleName),
		Description:        pulumi.String(g.RoleDescription),
		MaxSessionDuration: pulumi.Int(3600),
		AssumeRolePolicy: pulumi.JSONMarshal(pulumi.Map{
			"Version": pulumi.String("2012-10-17"),
			"Statement": pulumi.Array{pulumi.Map{
				"Effect":    pulumi.String("Allow"),
				"Action":    pulumi.String("sts:AssumeRoleWithWebIdentity"),
				"Principal": pulumi.Map{"Federated": issuer.Arn},
				"Condition": pulumi.Map{"StringEquals": pulumi.StringMap{
					gitHubIssuer + ":aud":              pulumi.String(stsAudience),
					gitHubIssuer + ":sub":              pulumi.String(g.Subject),
					gitHubIssuer + ":job_workflow_ref": pulumi.String(g.Workflow),
				}},
			}},
		}),
	}, options...)
	if err != nil {
		return err
	}
	_, err = iam.NewRolePolicyAttachment(ctx, "github-deploy-administrator", &iam.RolePolicyAttachmentArgs{
		Role:      role.Name,
		PolicyArn: pulumi.String("arn:aws:iam::aws:policy/AdministratorAccess"),
	}, options...)
	return err
}
