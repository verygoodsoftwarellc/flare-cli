package command

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

// The server's allowed values for alerts.
var (
	alertStates = []string{"all", "firing", "resolved", "reported"}
	alertLevels = []string{"sensitive", "balanced", "quiet"}
	alertMutes  = []string{"1h", "1d", "1w", "forever"}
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
	var environment environmentFlag
	var state string
	var page pageFlags
	command := &cobra.Command{
		Use:   "list",
		Short: "List an environment's alerts, newest first",
		Long: "Kind is fast_burn (failing now), slow_burn (failing for hours), silence (no traffic), deploy_regression " +
			"(bad deploy), new_error, error_regression (a resolved error came back), error_spike (an error far above its usual " +
			"hourly count), error_spray (an error spreading to operations it hadn't hit), or missed_heartbeat and failed_heartbeat " +
			"(a job's run never came or failed), or system_high and system_critical (a host running high on disk, memory, swap " +
			"or CPU); severity is needs_you or worth_a_look; " +
			"state is firing, resolved, or reported (deploy regressions and error alerts, which never resolve). " +
			"--state filters. Read one with `alerts view`.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(environment.validate(), oneOf("state", state, alertStates), page.validate()); err != nil {
				return err
			}
			query := url.Values{"state": {state}}
			page.apply(query)
			return show(command.Context(), options, get(environment.path("/alerts"), query), func(response api.AlertsResponse) error {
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
	environment.bind(command)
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
			"when it started and resolved, its numbers (burn and failure rates, an error spike's or spread's counts, a " +
			"heartbeat's expected and last run, a host's usage, or the deploy's before and after with --json) and a link to its chart.",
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
					{"Burn rate", windowValues(alert.BurnRate, func(value float64) string { return fmt.Sprintf("%vx", value) })},
					{"Failure rate", windowValues(alert.FailureRate, func(value float64) string { return fmt.Sprintf("%.2f%%", value*100) })},
					{"Heartbeat", formatInt(alert.HeartbeatID)},
					{"Expected", optionalTime(alert.DueAt)},
					{"Last run", optionalTime(alert.LastSeenAt)},
					{"Failure", heartbeatFailure(alert)},
				}
				if alert.Resource != "" {
					fields = append(fields, [2]string{"Usage", hostUsage(alert)})
				}
				if alert.PriorCount != nil {
					fields = append(fields, [2]string{"Prior count", fmt.Sprintf("%d in %d minutes", *alert.PriorCount, alert.WindowMinutes)})
				}
				if alert.Change != nil {
					fields = append(fields, [2]string{"Deploy", alert.Change.Revision + " at " + localTime(alert.Change.OccurredAt)})
				}
				if alert.SuspectChange != nil {
					fields = append(fields, [2]string{"Suspect deploy", alert.SuspectChange.Revision + " at " + localTime(alert.SuspectChange.OccurredAt)})
				}
				if alert.Error != nil {
					fields = append(fields, surgeFields(alert)...)
					fields = append(fields, [2]string{"Error", strings.TrimSpace(fmt.Sprintf("%d %s %s", alert.Error.ID, alert.Error.ErrorClass, alert.Error.Location))},
						[2]string{"Message", alert.Error.Message})
				}
				return writeFields(options.output, append(fields, [2]string{"URL", alert.URL}))
			})
		},
	}
}

// surgeFields are an error spike's or spread's numbers, worded as its alert
// in Flare words them.
func surgeFields(alert api.Alert) [][2]string {
	surge := alert.Error
	if surge.Count != nil {
		usually := "close to none"
		if average := math.Round(surge.HourlyAverage*10) / 10; average != 0 {
			usually = strconv.FormatFloat(average, 'f', -1, 64) + " an hour"
		}
		return [][2]string{{"Spike", fmt.Sprintf("%d this hour, usually %s (averaged over %d hours)", *surge.Count, usually, surge.BaselineHours)}}
	}
	if surge.NewCount == 0 {
		return nil
	}
	operations := strings.Join(surge.NewOperations, ", ")
	if more := surge.NewCount - int64(len(surge.NewOperations)); more > 0 && operations != "" {
		operations += fmt.Sprintf(" and %d more", more)
	}
	return [][2]string{{"Spread", fmt.Sprintf("Hit %d new operations this hour", surge.NewCount)}, {"New operations", operations}}
}

// hostUsage is a host alert's numbers as Flare words them: "Memory at 96% of
// 2 GB for 5 minutes (alerts at 95%)".
func hostUsage(alert api.Alert) string {
	var name string
	switch alert.Resource {
	case "disk":
		name = "Disk " + strings.TrimPrefix(alert.Target, "disk:")
	case "cpu":
		name = "CPU"
	case "cpu_throttled":
		name = "CPU throttled"
	default:
		name = cmp.Or(alert.Target, alert.Resource)
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	of := ""
	if alert.TotalBytes > 0 {
		of = " of " + humanSize(alert.TotalBytes)
	}
	return fmt.Sprintf("%s at %s%s for %d minutes (alerts at %s)", name, flarePercent(alert.Percent), of, alert.WindowMinutes,
		flarePercent(alert.Threshold))
}

// flarePercent rounds as Flare's alerts do: whole numbers from 10%, one
// decimal below.
func flarePercent(value float64) string {
	if value >= 10 {
		value = math.Round(value)
	} else {
		value = math.Round(value*10) / 10
	}
	return strconv.FormatFloat(value, 'f', -1, 64) + "%"
}

// humanSize is Rails' number_to_human_size, which Flare's alerts use: powers
// of 1024 to three significant digits, "2 GB", "7.45 GB".
func humanSize(bytes int64) string {
	if bytes < 1024 {
		if bytes == 1 {
			return "1 Byte"
		}
		return fmt.Sprintf("%d Bytes", bytes)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	value, unit := float64(bytes)/1024, 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if digits := int(math.Floor(math.Log10(value))) + 1; digits > 3 {
		scale := math.Pow10(digits - 3)
		value = math.Round(value/scale) * scale
	} else {
		scale := math.Pow10(3 - digits)
		value = math.Round(value*scale) / scale
	}
	return strconv.FormatFloat(value, 'f', -1, 64) + " " + units[unit]
}

// heartbeatFailure is what a failed run sent, as Flare words it: "Exit code
// 2: disk full".
func heartbeatFailure(alert api.Alert) string {
	var parts []string
	if alert.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("Exit code %d", *alert.ExitCode))
	}
	if strings.TrimSpace(alert.Message) != "" {
		parts = append(parts, alert.Message)
	}
	return strings.Join(parts, ": ")
}

// windowValues lists per-window numbers, such as burn rate by 1h and 5m,
// skipping windows with none.
func windowValues(values map[string]*float64, format func(float64) string) string {
	windows := make([]string, 0, len(values))
	for window, value := range values {
		if value != nil {
			windows = append(windows, window)
		}
	}
	sort.Strings(windows)
	parts := make([]string, 0, len(windows))
	for _, window := range windows {
		parts = append(parts, window+" "+format(*values[window]))
	}
	return strings.Join(parts, ", ")
}

func percentValue(value *float64) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("%v%%", *value)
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
	var environment environmentFlag
	command := &cobra.Command{
		Use:   "view",
		Short: "Show an environment's alert settings and overrides",
		Long: "Whether alerts are on, the level (" + levelsHelp + "), whether deploy regressions and hosts alert, and the " +
			"operations alerting at their own level or muted. An environment without settings yet reads as off, balanced, " +
			"deploy regressions and hosts on. Needs permission to manage the project's environments.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := environment.validate(); err != nil {
				return err
			}
			return show(command.Context(), options, get(environment.path("/alert_policy"), nil), func(policy api.AlertPolicy) error {
				return writeAlertPolicy(options, policy)
			})
		},
	}
	environment.bind(command)
	return command
}

func writeAlertPolicy(options *rootOptions, policy api.AlertPolicy) error {
	if err := writeFields(options.output, [][2]string{
		{"Environment", policy.Environment.Name},
		{"Enabled", yesNo(policy.Enabled)},
		{"Level", levelText(policy.AlertLevel)},
		{"Deploy regressions", yesNo(policy.DeployRegressions)},
		{"Hosts", yesNo(policy.SystemAlerts)},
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
	var environment environmentFlag
	var enabled, deployRegressions, systemAlerts bool
	var level string
	command := &cobra.Command{
		Use:   "update",
		Short: "Change an environment's alert settings",
		Long: "--enabled turns alerts on or off, --level picks how soon they fire (" + levelsHelp + "; balanced is the " +
			"default), --deploy-regressions turns bad-deploy alerts on or off, and --system-alerts turns host alerts on or " +
			"off. Give at least one; the rest stay as they are. Needs the alerts:write scope and permission to manage the project's environments.",
		Example: "  flare-cli alerts policy update -e 123 --enabled --level balanced\n  flare-cli alerts policy update -e 123 --enabled=false",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := environment.validate(); err != nil {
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
			if flags.Changed("system-alerts") {
				body["system_alerts"] = systemAlerts
			}
			if len(body) == 0 {
				return errors.New("give at least one of --enabled, --level, --deploy-regressions or --system-alerts")
			}
			call := request{method: http.MethodPut, path: environment.path("/alert_policy"), body: body}
			return show(command.Context(), options, call, func(policy api.AlertPolicy) error {
				return writeAlertPolicy(options, policy)
			})
		},
	}
	environment.bind(command)
	command.Flags().BoolVar(&enabled, "enabled", false, "turn alerts on (--enabled) or off (--enabled=false)")
	command.Flags().StringVar(&level, "level", "", "how soon alerts fire: "+strings.Join(alertLevels, ", "))
	command.Flags().BoolVar(&deployRegressions, "deploy-regressions", false, "turn bad-deploy alerts on, or off with =false")
	command.Flags().BoolVar(&systemAlerts, "system-alerts", false, "turn alerts for hosts running high on disk, memory, swap or CPU on, or off with =false")
	return command
}

// alertOperation names one web or job operation for an override.
type alertOperation struct {
	environment environmentFlag
	operationFlags
	service string
}

func (operation *alertOperation) bind(command *cobra.Command) {
	operation.environment.bind(command)
	operation.operationFlags.bind(command, "the operation's namespace: %s (required)",
		"the operation's target, e.g. UsersController#show or EventJob (required)")
	command.Flags().StringVar(&operation.service, "service", "", "the operation's service, as metrics namespace --json or alerts list give it")
}

func (operation alertOperation) validate() error {
	return errors.Join(operation.environment.validate(), operation.operationFlags.validate(false), maxLength("service", operation.service))
}

// values name the operation the way the overrides endpoint takes it.
func (operation alertOperation) values() map[string]string {
	return map[string]string{"namespace": operation.namespace, "service": operation.service, "target": operation.target}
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
	fmt.Fprintf(options.output, "%s: %s\n", response.Operation, status)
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
			body := map[string]any{}
			for key, value := range operation.values() {
				body[key] = value
			}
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
			call := request{method: http.MethodPut, path: operation.environment.path("/alert_overrides"), body: body}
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
			query := url.Values{}
			for key, value := range operation.values() {
				query.Set(key, value)
			}
			call := request{method: http.MethodDelete, path: operation.environment.path("/alert_overrides"), query: query}
			return show(command.Context(), options, call, func(response api.AlertOverrideResponse) error {
				return writeOverride(options, response)
			})
		},
	}
	operation.bind(command)
	return command
}
