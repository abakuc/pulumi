# AWS organisation module

A Go package for Pulumi that manages an AWS organisation from one settings file:

- member accounts, adopting the ones you already have
- who can sign in to each account, through IAM Identity Center
- a deploy role that accepts one GitHub workflow, with no stored AWS key
- member accounts on the "AWS sign-ins" page, if you use it
- an email when the monthly cost passes a limit, or is forecast to
- an audit trail of every account, kept in a separate account

It refuses unsafe settings before it contacts AWS, and removing an account from the
settings never closes it. The [requirements](../specs/aws/organisation.txt) list each
rule, how it is checked, and what isn't checked.

**Status:** unreleased. The settings may still change.

## Use it

```go
pulumi.Run(func(ctx *pulumi.Context) error {
	var settings organisation.Settings
	if err := config.New(ctx, "").TryObject("settings", &settings); err != nil {
		return err
	}
	return organisation.Deploy(ctx, settings)
})
```

Start from the [example](example/Pulumi.example.yaml), where every ID and address is made up.

Before the first deployment:

1. Read your organisation's trusted services and policy types, and list them all.
   Deploying switches off any that are missing.
2. Preview it. The organisation and existing accounts must show as imports, with no
   update or replacement.
3. Deploy once from an administrator's machine with `auditTrail.enabled: false`. This
   creates the GitHub role.
4. Turn on the audit trail, and `signInPage` if you want it, then deploy from GitHub.
   The root user can't manage either.

The deploy role is an administrator of your management account. Protect the GitHub
`production` environment with required reviewers, and limit it to `main`.

## Test it

```sh
make test-aws
```

CI also deploys the example to [Floci](https://github.com/floci-io/floci), an AWS
emulator: it adopts existing accounts, checks that a second deployment changes nothing,
and checks that an account can't be removed. Floci isn't AWS, so preview against your own
organisation before you deploy.
