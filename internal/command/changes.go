package command

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

func newChangesCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{Use: "changes", Aliases: []string{"deploys"}, Short: "List deploys"}
	var scope scope
	list := &cobra.Command{
		Use:   "list",
		Short: "List an environment's deploys in a window, newest first",
		Long: "Deploys are detected from the revision the Flare gem reports. Each has its revision, whether it's a " +
			"rollback, when it started, and how long it took to roll out (rolling out while still in progress). " +
			"With --json each also has bucket: the start of the series bucket it began in, so it lines up with " +
			"`metrics series` and `metrics query` buckets for the same --hours.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := scope.validate(false); err != nil {
				return err
			}
			return show(command.Context(), options, get(scope.environmentPath("/changes"), scope.values()), func(response api.ChangesResponse) error {
				fmt.Fprintf(options.output, "%s: %d deploys in the last %d hours\n", response.Environment.Name, len(response.Changes), response.Hours)
				if len(response.Changes) == 0 {
					return nil
				}
				fmt.Fprintln(options.output)
				return writeTable(options.output, deployHeader, deployRows(response.Changes))
			})
		},
	}
	scope.bindFlags(list, "")
	parent.AddCommand(list)
	return parent
}
