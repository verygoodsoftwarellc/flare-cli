package command

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

func newChangesCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{Use: "changes", Aliases: []string{"deploys"}, Short: "List deploys"}
	var environmentID int64
	var hours int
	list := &cobra.Command{
		Use:   "list",
		Short: "List an environment's deploys in a window, newest first",
		Long: "Deploys are detected from the revision the Flare gem reports. Each has its revision, whether it's a " +
			"rollback, when it started, and how long it took to roll out (rolling out while still in progress). " +
			"With --json each also has bucket: the start of the series bucket it began in, so it lines up with " +
			"`metrics series` and `metrics query` buckets for the same --hours.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := requireEnvironment(environmentID); err != nil {
				return err
			}
			if err := validHours(hours); err != nil {
				return err
			}
			query := url.Values{"hours": {strconv.Itoa(hours)}}
			return show(command.Context(), options, get(environmentPath(environmentID, "/changes"), query), func(response api.ChangesResponse) error {
				fmt.Fprintf(options.output, "%s: %d deploys in the last %d hours\n", printable(response.Environment.Name), len(response.Changes), response.Hours)
				if len(response.Changes) == 0 {
					return nil
				}
				fmt.Fprintln(options.output)
				return writeTable(options.output, []string{"TIME", "REVISION", "ROLLOUT"}, deployRows(response.Changes))
			})
		},
	}
	list.Flags().Int64VarP(&environmentID, "environment", "e", 0, "environment ID (required)")
	list.Flags().IntVar(&hours, "hours", 24, "time window: "+joinInts(allowedHours))
	parent.AddCommand(list)
	return parent
}
