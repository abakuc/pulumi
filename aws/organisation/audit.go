package organisation

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudtrail"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/s3"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const cloudTrailService = "cloudtrail.amazonaws.com"

var (
	trailName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{2,127}$`)
	bucketPrefix = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,48}[a-z0-9]$`)
)

// AuditTrail records management activity in every account and region, and stores it
// in one member account.
type AuditTrail struct {
	Enabled bool   `json:"enabled"`
	Account string `json:"account"`
	Region  string `json:"region"`
	Name    string `json:"name"`
	// BucketPrefix is followed by a hyphen and the account ID.
	BucketPrefix string `json:"bucketPrefix"`
	// SessionName identifies this project in the storing account's own records.
	SessionName string `json:"sessionName"`
}

func (s Settings) validateAuditTrail() error {
	if !s.AuditTrail.Enabled {
		return nil
	}
	if _, ok := s.Accounts[s.AuditTrail.Account]; !ok {
		return fmt.Errorf("auditTrail.account %q is not a member account", s.AuditTrail.Account)
	}
	if !region.MatchString(s.AuditTrail.Region) {
		return fmt.Errorf("auditTrail.region %q is not an AWS region", s.AuditTrail.Region)
	}
	if !trailName.MatchString(s.AuditTrail.Name) || !bucketPrefix.MatchString(s.AuditTrail.BucketPrefix) || !roleName.MatchString(s.AuditTrail.SessionName) {
		return fmt.Errorf("auditTrail needs a valid name, bucketPrefix and sessionName")
	}
	if !slices.Contains(s.ServiceAccess, cloudTrailService) {
		return fmt.Errorf("auditTrail needs %s in serviceAccess", cloudTrailService)
	}
	return nil
}

func deployAuditTrail(ctx *pulumi.Context, management *aws.Provider, s Settings, organizationID string, account pulumi.StringOutput, organization pulumi.Resource) error {
	// AWS creates this role in every account the organisation creates. The root user
	// can't assume it, so deploy this part from a role such as the GitHub one.
	logs, err := aws.NewProvider(ctx, "logs", &aws.ProviderArgs{
		Profile:                   pulumi.String(s.Profile),
		Region:                    pulumi.String(s.AuditTrail.Region),
		SkipCredentialsValidation: pulumi.Bool(true),
		AllowedAccountIds:         pulumi.StringArray{account},
		AssumeRoles: aws.ProviderAssumeRoleArray{aws.ProviderAssumeRoleArgs{
			RoleArn:     pulumi.Sprintf("arn:aws:iam::%s:role/OrganizationAccountAccessRole", account),
			SessionName: pulumi.String(s.AuditTrail.SessionName),
		}},
	})
	if err != nil {
		return err
	}
	// The records outlive this project: removing them is a manual decision.
	keep := []pulumi.ResourceOption{pulumi.Provider(logs), pulumi.Protect(true), pulumi.RetainOnDelete(true)}
	bucket, err := s3.NewBucket(ctx, "audit-trail", &s3.BucketArgs{
		Bucket: pulumi.Sprintf("%s-%s", s.AuditTrail.BucketPrefix, account),
	}, keep...)
	if err != nil {
		return err
	}
	if _, err = s3.NewBucketVersioning(ctx, "audit-trail", &s3.BucketVersioningArgs{
		Bucket:                  bucket.Bucket,
		VersioningConfiguration: s3.BucketVersioningVersioningConfigurationArgs{Status: pulumi.String("Enabled")},
	}, keep...); err != nil {
		return err
	}
	if _, err = s3.NewBucketOwnershipControls(ctx, "audit-trail", &s3.BucketOwnershipControlsArgs{
		Bucket: bucket.Bucket,
		Rule:   s3.BucketOwnershipControlsRuleArgs{ObjectOwnership: pulumi.String("BucketOwnerEnforced")},
	}, keep...); err != nil {
		return err
	}
	private, err := s3.NewBucketPublicAccessBlock(ctx, "audit-trail", &s3.BucketPublicAccessBlockArgs{
		Bucket:                bucket.Bucket,
		BlockPublicAcls:       pulumi.Bool(true),
		BlockPublicPolicy:     pulumi.Bool(true),
		IgnorePublicAcls:      pulumi.Bool(true),
		RestrictPublicBuckets: pulumi.Bool(true),
	}, keep...)
	if err != nil {
		return err
	}

	arn := pulumi.Sprintf("arn:aws:s3:::%s", bucket.Bucket)
	trailARN := fmt.Sprintf("arn:aws:cloudtrail:%s:%s:trail/%s", s.AuditTrail.Region, s.ManagementAccountID, s.AuditTrail.Name)
	cloudTrail := pulumi.StringMap{"Service": pulumi.String(cloudTrailService)}
	policy, err := s3.NewBucketPolicy(ctx, "audit-trail", &s3.BucketPolicyArgs{
		Bucket: bucket.Bucket,
		Policy: pulumi.JSONMarshal(pulumi.Map{
			"Version": pulumi.String("2012-10-17"),
			"Statement": pulumi.Array{
				pulumi.Map{
					"Sid": pulumi.String("CloudTrailChecksBucket"), "Effect": pulumi.String("Allow"),
					"Principal": cloudTrail, "Action": pulumi.String("s3:GetBucketAcl"), "Resource": arn,
					"Condition": pulumi.Map{"StringEquals": pulumi.StringMap{"aws:SourceArn": pulumi.String(trailARN)}},
				},
				pulumi.Map{
					"Sid": pulumi.String("CloudTrailWrites"), "Effect": pulumi.String("Allow"),
					"Principal": cloudTrail, "Action": pulumi.String("s3:PutObject"),
					"Resource": pulumi.StringArray{
						pulumi.Sprintf("%s/AWSLogs/%s/*", arn, s.ManagementAccountID),
						pulumi.Sprintf("%s/AWSLogs/%s/*", arn, organizationID),
					},
					"Condition": pulumi.Map{"StringEquals": pulumi.StringMap{
						"aws:SourceArn": pulumi.String(trailARN),
						"s3:x-amz-acl":  pulumi.String("bucket-owner-full-control"),
					}},
				},
				pulumi.Map{
					"Sid": pulumi.String("EncryptedConnectionsOnly"), "Effect": pulumi.String("Deny"),
					"Principal": pulumi.String("*"), "Action": pulumi.String("s3:*"),
					"Resource":  pulumi.StringArray{arn, pulumi.Sprintf("%s/*", arn)},
					"Condition": pulumi.Map{"Bool": pulumi.StringMap{"aws:SecureTransport": pulumi.String("false")}},
				},
			},
		}),
	}, append(keep, pulumi.DependsOn([]pulumi.Resource{private}))...)
	if err != nil {
		return err
	}

	_, err = cloudtrail.NewTrail(ctx, "organisation", &cloudtrail.TrailArgs{
		Name:                       pulumi.String(s.AuditTrail.Name),
		Region:                     pulumi.String(s.AuditTrail.Region),
		S3BucketName:               bucket.Bucket,
		IsOrganizationTrail:        pulumi.Bool(true),
		IsMultiRegionTrail:         pulumi.Bool(true),
		IncludeGlobalServiceEvents: pulumi.Bool(true),
		EnableLogFileValidation:    pulumi.Bool(true),
		EnableLogging:              pulumi.Bool(true),
	}, pulumi.Provider(management), pulumi.Protect(true), pulumi.RetainOnDelete(true),
		pulumi.DependsOn([]pulumi.Resource{organization, policy}))
	return err
}
