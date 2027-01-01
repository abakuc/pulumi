// Command example deploys an AWS organisation from Pulumi.example.yaml.
package main

import (
	"github.com/abakuc/pulumi/aws/organisation"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

func main() {
	pulumi.Run(func(ctx *pulumi.Context) error {
		var settings organisation.Settings
		if err := config.New(ctx, "").TryObject("settings", &settings); err != nil {
			return err
		}
		return organisation.Deploy(ctx, settings)
	})
}
