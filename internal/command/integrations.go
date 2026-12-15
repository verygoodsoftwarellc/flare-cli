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
	var environment environmentFlag
	list := &cobra.Command{
		Use:   "list",
		Short: "List an environment's Slack channels and webhooks for alerts",
		Long: "Where an environment's alerts go besides Flare itself: each Slack channel or webhook with its name (the " +
			"channel, or the webhook's description), state (enabled, disabled, failed, or disabled_by_admin after " +
			"repeated failures) and which alerts it gets (needs_you, worth_a_look). URLs and secrets are never shown; add and " +
			"edit integrations in Flare. Needs permission to manage the project's environments.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := environment.validate(); err != nil {
				return err
			}
			return show(command.Context(), options, get(environment.path("/integrations"), nil), func(response api.IntegrationsResponse) error {
				rows := make([][]string, 0, len(response.Integrations))
				for _, integration := range response.Integrations {
					rows = append(rows, []string{fmt.Sprint(integration.ID), integration.Kind, orDash(integration.Name), integration.State,
						yesNo(integration.NeedsYou), yesNo(integration.WorthALook)})
				}
				return writeTable(options.output, []string{"ID", "KIND", "NAME", "STATE", "NEEDS YOU", "WORTH A LOOK"}, rows)
			})
		},
	}
	environment.bind(list)
	parent.AddCommand(list)
	return parent
}
