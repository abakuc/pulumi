package organisation

import (
	"fmt"
	"net/mail"
	"slices"
	"strconv"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/budgets"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Budget emails people about the monthly cost of all accounts together. It only warns:
// AWS stops nothing when the limit is passed.
type Budget struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	// MonthlyUSD is in whole US dollars, the currency AWS bills in.
	MonthlyUSD int      `json:"monthlyUsd"`
	Emails     []string `json:"emails"`
}

func (b Budget) validate() error {
	if !b.Enabled {
		return nil
	}
	if !key.MatchString(b.Name) || len(b.Name) > 100 {
		return fmt.Errorf("budget needs a lower-case name such as all-accounts")
	}
	if b.MonthlyUSD <= 0 {
		return fmt.Errorf("budget.monthlyUsd must be a whole number above zero")
	}
	if len(b.Emails) == 0 || len(b.Emails) > 10 { // AWS allows ten
		return fmt.Errorf("budget needs one to ten emails")
	}
	for i, e := range b.Emails {
		if address, err := mail.ParseAddress(e); err != nil || address.Address != e || slices.Contains(b.Emails[:i], e) {
			return fmt.Errorf("budget has an invalid or repeated email %q", e)
		}
	}
	return nil
}

func deployBudget(ctx *pulumi.Context, management *aws.Provider, s Settings, organization pulumi.Resource) error {
	var notifications budgets.BudgetNotificationArray
	for _, kind := range []string{"ACTUAL", "FORECASTED"} {
		notifications = append(notifications, budgets.BudgetNotificationArgs{
			NotificationType:         pulumi.String(kind),
			ComparisonOperator:       pulumi.String("GREATER_THAN"),
			Threshold:                pulumi.Float64(100),
			ThresholdType:            pulumi.String("PERCENTAGE"),
			SubscriberEmailAddresses: pulumi.ToStringArray(s.Budget.Emails),
		})
	}
	_, err := budgets.NewBudget(ctx, "budget", &budgets.BudgetArgs{
		AccountId:     pulumi.String(s.ManagementAccountID),
		Name:          pulumi.String(s.Budget.Name),
		BudgetType:    pulumi.String("COST"),
		TimeUnit:      pulumi.String("MONTHLY"),
		LimitAmount:   pulumi.String(strconv.Itoa(s.Budget.MonthlyUSD)),
		LimitUnit:     pulumi.String("USD"),
		Notifications: notifications,
	}, pulumi.Provider(management), pulumi.DependsOn([]pulumi.Resource{organization}))
	return err
}
