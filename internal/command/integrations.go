package command

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

func newIntegrationsCommand(options *rootOptions) *cobra.Command {
	// Hidden like alerts: Flare serves integrations only to organizations with
	// alerts turned on, and alerts stay out of public docs until launch.
	parent := &cobra.Command{Use: "integrations", Short: "See where alerts go", Hidden: true}
	var environmentID int64
	list := &cobra.Command{
		Use:   "list",
		Short: "List an environment's Slack channels and webhooks for alerts",
		Long: "Where an environment's alerts go besides Flare itself: each Slack channel or webhook with its name (the " +
			"channel, or the webhook's description), state (enabled, disabled, failed, or disabled_by_admin after " +
			"repeated failures) and which alerts it gets (urgent, heads_up). URLs and secrets are never shown; add and " +
			"edit integrations in Flare. Needs permission to manage the project's environments.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := requireEnvironment(environmentID); err != nil {
				return err
			}
			return show(command.Context(), options, get(environmentPath(environmentID, "/integrations"), nil), func(response api.IntegrationsResponse) error {
				rows := make([][]string, 0, len(response.Integrations))
				for _, integration := range response.Integrations {
					rows = append(rows, []string{fmt.Sprint(integration.ID), integration.Kind, orDash(integration.Name), integration.State,
						yesNo(integration.Urgent), yesNo(integration.HeadsUp)})
				}
				return writeTable(options.output, []string{"ID", "KIND", "NAME", "STATE", "URGENT", "HEADS UP"}, rows)
			})
		},
	}
	list.Flags().Int64VarP(&environmentID, "environment", "e", 0, "environment ID (required)")
	parent.AddCommand(list)
	return parent
}
