package command

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

// The server's allowed values for alerts.
var (
	alertStates     = []string{"all", "firing", "resolved", "reported"}
	alertLevels     = []string{"sensitive", "balanced", "quiet"}
	alertNamespaces = []string{"web", "job"}
	alertMutes      = []string{"1h", "1d", "1w", "forever"}
)

const levelsHelp = "sensitive (99.9%), balanced (99.5%) or quiet (99%) of requests or jobs fast and successful; the higher the target, the sooner it alerts"

// newAlertsCommand is hidden while alerts are behind a feature flag in Flare
// and kept out of its public docs: the endpoints 404 for organizations
// without the flag. Unhide it, and add it to the README, when alerts launch.
func newAlertsCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{
		Use:    "alerts",
		Short:  "Inspect and configure alerts",
		Long:   "Read an environment's alerts and alert settings. Changing settings or overrides needs the alerts:write scope, which `auth login` offers as an unticked box, and permission to manage the project's environments.",
		Hidden: true,
	}
	policy := &cobra.Command{Use: "policy", Short: "Read or change an environment's alert settings"}
	policy.AddCommand(newAlertPolicyViewCommand(options), newAlertPolicyUpdateCommand(options))
	override := &cobra.Command{Use: "override", Short: "Change how one operation alerts"}
	override.AddCommand(newAlertOverrideSetCommand(options), newAlertOverrideRemoveCommand(options))
	parent.AddCommand(newAlertsListCommand(options), newAlertsViewCommand(options), policy, override)
	return parent
}

func newAlertsListCommand(options *rootOptions) *cobra.Command {
	var environmentID int64
	var state string
	var page pageFlags
	command := &cobra.Command{
		Use:   "list",
		Short: "List an environment's alerts, newest first",
		Long: "Kind is fast_burn (failing now), slow_burn (failing for hours), silence (no traffic), deploy_regression " +
			"(bad deploy), new_error, or error_regression (a resolved error came back); severity is urgent or heads_up; " +
			"state is firing, resolved, or reported (deploy regressions and error alerts, which never resolve). " +
			"--state filters. Read one with `alerts view`.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(requireEnvironment(environmentID), oneOf("state", state, alertStates), validLimit(page.limit, maxListLimit)); err != nil {
				return err
			}
			query := url.Values{"state": {state}}
			page.apply(query)
			return show(command.Context(), options, get(environmentPath(environmentID, "/alerts"), query), func(response api.AlertsResponse) error {
				rows := make([][]string, 0, len(response.Alerts))
				for _, alert := range response.Alerts {
					rows = append(rows, []string{fmt.Sprint(alert.ID), localTime(alert.StartedAt), alert.Kind, alert.Severity, alert.State,
						alertSubject(alert), optionalTime(alert.ResolvedAt)})
				}
				nextPageHint(options, "alerts", response.Pagination.Next)
				return writeTable(options.output, []string{"ID", "STARTED", "KIND", "SEVERITY", "STATE", "OPERATION", "RESOLVED"}, rows)
			})
		},
	}
	command.Flags().Int64VarP(&environmentID, "environment", "e", 0, "environment ID (required)")
	command.Flags().StringVar(&state, "state", "all", "alerts in state: "+strings.Join(alertStates, ", "))
	page.bind(command, "alerts")
	return command
}

// alertSubject is what an alert is about: its operation, or for an error
// alert the error's class when the token may read it.
func alertSubject(alert api.Alert) string {
	if alert.Error != nil {
		if alert.Error.ErrorClass != "" {
			return alert.Error.ErrorClass
		}
		return fmt.Sprintf("error %d", alert.Error.ID)
	}
	return orDash(alert.Operation)
}

func newAlertsViewCommand(options *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "view <id>",
		Short: "Show one alert",
		Long: "One alert by id, from `alerts list` or a webhook or Slack message: kind, severity, state, the operation, " +
			"when it started and resolved, its numbers (burn and failure rates, or the deploy's before and after with " +
			"--json) and a link to its chart.",
		Args: idArgument("alert"),
		RunE: func(command *cobra.Command, args []string) error {
			return show(command.Context(), options, get(recordPath("alerts", parseID(args), ""), nil), func(alert api.Alert) error {
				fields := [][2]string{
					{"Alert", fmt.Sprintf("%d %s", alert.ID, alert.Kind)},
					{"Severity", alert.Severity},
					{"State", alert.State},
					{"Operation", alert.Operation},
					{"Started", localTime(alert.StartedAt)},
					{"Resolved", optionalTime(alert.ResolvedAt)},
					{"SLO target", percentValue(alert.SloTarget)},
					{"Burn rate", windowValues(alert.BurnRate, func(value any) string { return fmt.Sprintf("%vx", value) })},
					{"Failure rate", windowValues(toAny(alert.FailureRate), func(value any) string { return fmt.Sprintf("%.2f%%", value.(float64)*100) })},
				}
				if alert.PriorCount != nil {
					fields = append(fields, [2]string{"Prior count", fmt.Sprintf("%v in %v minutes", alert.PriorCount, alert.WindowMinutes)})
				}
				if alert.Change != nil {
					fields = append(fields, [2]string{"Deploy", alert.Change.Revision + " at " + localTime(alert.Change.OccurredAt)})
				}
				if alert.SuspectChange != nil {
					fields = append(fields, [2]string{"Suspect deploy", alert.SuspectChange.Revision + " at " + localTime(alert.SuspectChange.OccurredAt)})
				}
				if alert.Error != nil {
					fields = append(fields, [2]string{"Error", strings.TrimSpace(fmt.Sprintf("%d %s %s", alert.Error.ID, alert.Error.ErrorClass, alert.Error.Location))},
						[2]string{"Message", alert.Error.Message})
				}
				return writeFields(options.output, append(fields, [2]string{"URL", alert.URL}))
			})
		},
	}
}

func toAny(values map[string]float64) map[string]any {
	converted := make(map[string]any, len(values))
	for key, value := range values {
		converted[key] = value
	}
	return converted
}

// windowValues lists per-window numbers, such as burn rate by 1h and 5m,
// skipping windows with none.
func windowValues(values map[string]any, format func(any) string) string {
	windows := make([]string, 0, len(values))
	for window, value := range values {
		if value != nil {
			windows = append(windows, window)
		}
	}
	sort.Strings(windows)
	parts := make([]string, 0, len(windows))
	for _, window := range windows {
		parts = append(parts, window+" "+format(values[window]))
	}
	return strings.Join(parts, ", ")
}

func percentValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("%v%%", value)
}

func levelText(level api.AlertLevel) string {
	switch {
	case level.Level != nil && level.SloTarget != nil:
		return fmt.Sprintf("%s (%g%%)", *level.Level, *level.SloTarget)
	case level.SloTarget != nil:
		return fmt.Sprintf("%g%%", *level.SloTarget)
	}
	return ""
}

func overrideRows(overrides []api.AlertOverride) [][]string {
	rows := make([][]string, 0, len(overrides))
	for _, override := range overrides {
		rows = append(rows, []string{override.Operation, override.Namespace, orDash(stringValue(override.Service)), override.Target,
			orDash(levelText(override.AlertLevel)), muteText(override)})
	}
	return rows
}

var overrideHeader = []string{"OPERATION", "NAMESPACE", "SERVICE", "TARGET", "LEVEL", "MUTED"}

func muteText(override api.AlertOverride) string {
	switch {
	case !override.Muted:
		return "no"
	case override.MutedUntil == nil:
		return "until unmuted"
	}
	return "until " + localTime(*override.MutedUntil)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func newAlertPolicyViewCommand(options *rootOptions) *cobra.Command {
	var environmentID int64
	command := &cobra.Command{
		Use:   "view",
		Short: "Show an environment's alert settings and overrides",
		Long: "Whether alerts are on, the level (" + levelsHelp + "), whether deploy regressions alert, and the operations " +
			"alerting at their own level or muted. An environment without settings yet reads as off, balanced, deploy " +
			"regressions on. Needs permission to manage the project's environments.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := requireEnvironment(environmentID); err != nil {
				return err
			}
			return show(command.Context(), options, get(environmentPath(environmentID, "/alert_policy"), nil), func(policy api.AlertPolicy) error {
				return writeAlertPolicy(options, policy)
			})
		},
	}
	command.Flags().Int64VarP(&environmentID, "environment", "e", 0, "environment ID (required)")
	return command
}

func writeAlertPolicy(options *rootOptions, policy api.AlertPolicy) error {
	if err := writeFields(options.output, [][2]string{
		{"Environment", policy.Environment.Name},
		{"Enabled", yesNo(policy.Enabled)},
		{"Level", levelText(policy.AlertLevel)},
		{"Deploy regressions", yesNo(policy.DeployRegressions)},
	}); err != nil {
		return err
	}
	if len(policy.Overrides) == 0 {
		return nil
	}
	fmt.Fprintln(options.output, "\nOverrides")
	return writeTable(options.output, overrideHeader, overrideRows(policy.Overrides))
}

func newAlertPolicyUpdateCommand(options *rootOptions) *cobra.Command {
	var environmentID int64
	var enabled, deployRegressions bool
	var level string
	command := &cobra.Command{
		Use:   "update",
		Short: "Change an environment's alert settings",
		Long: "--enabled turns alerts on or off, --level picks how soon they fire (" + levelsHelp + "; balanced is the " +
			"default), and --deploy-regressions turns bad-deploy alerts on or off. Give at least one; the rest stay as " +
			"they are. Needs the alerts:write scope and permission to manage the project's environments.",
		Example: "  flare-cli alerts policy update -e 123 --enabled --level balanced\n  flare-cli alerts policy update -e 123 --enabled=false",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := requireEnvironment(environmentID); err != nil {
				return err
			}
			flags := command.Flags()
			body := map[string]any{}
			if flags.Changed("enabled") {
				body["enabled"] = enabled
			}
			if flags.Changed("level") {
				if err := oneOf("level", level, alertLevels); err != nil {
					return err
				}
				body["level"] = level
			}
			if flags.Changed("deploy-regressions") {
				body["deploy_regressions"] = deployRegressions
			}
			if len(body) == 0 {
				return errors.New("give at least one of --enabled, --level or --deploy-regressions")
			}
			call := request{method: http.MethodPut, path: environmentPath(environmentID, "/alert_policy"), body: body}
			return show(command.Context(), options, call, func(policy api.AlertPolicy) error {
				return writeAlertPolicy(options, policy)
			})
		},
	}
	command.Flags().Int64VarP(&environmentID, "environment", "e", 0, "environment ID (required)")
	command.Flags().BoolVar(&enabled, "enabled", false, "turn alerts on (--enabled) or off (--enabled=false)")
	command.Flags().StringVar(&level, "level", "", "how soon alerts fire: "+strings.Join(alertLevels, ", "))
	command.Flags().BoolVar(&deployRegressions, "deploy-regressions", false, "turn bad-deploy alerts on, or off with =false")
	return command
}

// alertOperation names one web or job operation for an override.
type alertOperation struct {
	environmentID int64
	namespace     string
	service       string
	target        string
}

func (operation *alertOperation) bind(command *cobra.Command) {
	command.Flags().Int64VarP(&operation.environmentID, "environment", "e", 0, "environment ID (required)")
	command.Flags().StringVarP(&operation.namespace, "namespace", "n", "", "the operation's namespace: "+strings.Join(alertNamespaces, " or ")+" (required)")
	command.Flags().StringVar(&operation.service, "service", "", "the operation's service, as metrics namespace --json or alerts list give it")
	command.Flags().StringVar(&operation.target, "target", "", "the operation's target, e.g. UsersController#show or EventJob (required)")
}

func (operation alertOperation) validate() error {
	var problems []error
	problems = append(problems, requireEnvironment(operation.environmentID))
	if operation.namespace == "" {
		problems = append(problems, errors.New("namespace is required"))
	} else {
		problems = append(problems, oneOf("namespace", operation.namespace, alertNamespaces))
	}
	if operation.target == "" {
		problems = append(problems, errors.New("target is required"))
	}
	return errors.Join(append(problems, maxLength("service", operation.service), maxLength("target", operation.target))...)
}

func (operation alertOperation) values() map[string]any {
	return map[string]any{"namespace": operation.namespace, "service": operation.service, "target": operation.target}
}

// writeOverride says how the operation alerts now.
func writeOverride(options *rootOptions, response api.AlertOverrideResponse) error {
	environmentLevel := "the environment's level, " + levelText(response.EnvironmentLevel)
	status := "no override, alerts at " + environmentLevel
	if override := response.Override; override != nil {
		level := levelText(override.AlertLevel)
		if level == "" {
			level = environmentLevel
		}
		status = "alerts at " + level + ", muted " + muteText(*override)
	}
	fmt.Fprintf(options.output, "%s: %s\n", printable(response.Operation), printable(status))
	return nil
}

func newAlertOverrideSetCommand(options *rootOptions) *cobra.Command {
	var operation alertOperation
	var level, mute string
	command := &cobra.Command{
		Use:   "set",
		Short: "Give one operation its own alert level, or mute it",
		Long: "Name the operation with --namespace, --service and --target as `metrics namespace --json` or `alerts list` " +
			"give them. --level (" + strings.Join(alertLevels, ", ") + ") makes it alert at its own level, which also " +
			"unmutes it; the environment's own level removes the override. Or --mute (" + strings.Join(alertMutes, ", ") +
			") silences it for that long; it keeps its level for when the mute ends. Needs the alerts:write scope and " +
			"permission to manage the project's environments.",
		Example: "  flare-cli alerts override set -e 123 -n web --service rails --target UsersController#show --level quiet\n" +
			"  flare-cli alerts override set -e 123 -n job --target EventJob --mute 1d",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := operation.validate(); err != nil {
				return err
			}
			if level != "" && mute != "" {
				return errors.New("give --level or --mute, not both")
			}
			if level == "" && mute == "" {
				return errors.New("give --level or --mute")
			}
			body := operation.values()
			if level != "" {
				if err := oneOf("level", level, alertLevels); err != nil {
					return err
				}
				body["level"] = level
			} else {
				if err := oneOf("mute", mute, alertMutes); err != nil {
					return err
				}
				body["mute"] = mute
			}
			call := request{method: http.MethodPut, path: environmentPath(operation.environmentID, "/alert_overrides"), body: body}
			return show(command.Context(), options, call, func(response api.AlertOverrideResponse) error {
				return writeOverride(options, response)
			})
		},
	}
	operation.bind(command)
	command.Flags().StringVar(&level, "level", "", "alert at this level: "+strings.Join(alertLevels, ", "))
	command.Flags().StringVar(&mute, "mute", "", "mute for: "+strings.Join(alertMutes, ", "))
	return command
}

func newAlertOverrideRemoveCommand(options *rootOptions) *cobra.Command {
	var operation alertOperation
	command := &cobra.Command{
		Use:   "remove",
		Short: "Remove one operation's override",
		Long: "The operation alerts at the environment's level again and is no longer muted. Name it as `alerts policy " +
			"view` lists it. Needs the alerts:write scope and permission to manage the project's environments.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := operation.validate(); err != nil {
				return err
			}
			query := url.Values{"namespace": {operation.namespace}, "service": {operation.service}, "target": {operation.target}}
			call := request{method: http.MethodDelete, path: environmentPath(operation.environmentID, "/alert_overrides"), query: query}
			return show(command.Context(), options, call, func(response api.AlertOverrideResponse) error {
				return writeOverride(options, response)
			})
		},
	}
	operation.bind(command)
	return command
}
