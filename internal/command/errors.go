package command

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

// The server's allowed values for errors.
var (
	errorStates = []string{"unresolved", "resolving", "resolved", "ignored"}
	errorSorts  = []string{"count", "impact", "last_seen", "first_seen"}
)

const (
	errorMessageWidth = 60
	// errorFrames is how much of a backtrace the table shows; --json has
	// the rest.
	errorFrames = 20
)

func newErrorsCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{Use: "errors", Short: "Inspect errors"}
	parent.AddCommand(newErrorsListCommand(options), newErrorsViewCommand(options))
	return parent
}

func newErrorsListCommand(options *rootOptions) *cobra.Command {
	var scope scope
	var state, sort, operation string
	var page pageFlags
	command := &cobra.Command{
		Use:   "list",
		Short: "List the errors an environment, or every environment, recorded in a window",
		Long: "One row per distinct error, as on the environment's Errors page: its class, message, location, the " +
			"operation it first raised in, and its events in the window. --state filters (the header counts each " +
			"state); --sort is count (most events), impact (highest share of an operation's traffic affected, needs metrics:read), " +
			"last_seen (latest) or first_seen (newest). --operation narrows to " +
			"errors raised in one request or job, using a web target or job class from `metrics namespace` (e.g. " +
			"UsersController#show or EventJob), ranked by count there, one page. Leave out -e to list the errors of " +
			"every environment you can read that tracks errors, with an ENVIRONMENT column; --operation needs -e. " +
			"Read one with `errors view`.",
		RunE: func(command *cobra.Command, _ []string) error {
			everyEnvironment := !command.Flags().Changed("environment")
			scoped := scope.validate(false)
			if everyEnvironment {
				scoped = validHours(scope.Hours)
			}
			if err := errors.Join(scoped, oneOf("state", state, errorStates), oneOf("sort", sort, errorSorts),
				maxLength("operation", operation), page.validate()); err != nil {
				return err
			}
			if operation != "" && everyEnvironment {
				return errors.New("operation needs --environment")
			}
			if operation != "" && sort != "count" {
				return errors.New("operation only sorts by count")
			}
			query := scope.values()
			query.Set("state", state)
			query.Set("sort", sort)
			if operation != "" {
				query.Set("operation", operation)
			}
			page.apply(query)
			path := "/api/v1/errors"
			if !everyEnvironment {
				path = scope.environmentPath("/errors")
			}
			return show(command.Context(), options, get(path, query), func(response api.ErrorsResponse) error {
				counts := make([]string, 0, len(errorStates))
				for _, name := range errorStates {
					counts = append(counts, fmt.Sprintf("%s %d", name, response.StateCounts[name]))
				}
				name := response.Environment.Name
				if everyEnvironment {
					name = "Every environment"
				}
				summary := fmt.Sprintf("%s: %s errors in the last %d hours", name, response.State, response.Hours)
				if response.Sort != "" {
					summary += ", by " + response.Sort
				}
				fmt.Fprintf(options.output, "%s (%s)\n\n", summary, strings.Join(counts, ", "))
				showImpact := response.Sort == "impact"
				header := []string{"ID", "COUNT", "CLASS", "MESSAGE", "LOCATION", "LAST SEEN"}
				if everyEnvironment {
					header = slices.Insert(header, 1, "ENVIRONMENT")
				}
				if showImpact {
					header = append(header, "IMPACT", "AFFECTED OPERATION")
				}
				rows := make([][]string, 0, len(response.Errors))
				for _, item := range response.Errors {
					row := []string{fmt.Sprint(item.ID), fmt.Sprint(item.Count), item.ErrorClass,
						truncate(item.Message, errorMessageWidth), item.Location, localTime(item.LastSeenAt)}
					if everyEnvironment {
						environment := ""
						if item.Environment != nil {
							environment = item.Environment.Name
						}
						row = slices.Insert(row, 1, environment)
					}
					if showImpact {
						impact := ""
						if item.FailedPercent != nil {
							impact = fmt.Sprintf("%.2f%%", *item.FailedPercent)
						}
						row = append(row, impact, item.FailedOperation)
					}
					rows = append(rows, row)
				}
				nextPageHint(options, "errors", response.Pagination.Next)
				return writeTable(options.output, header, rows)
			})
		},
	}
	scope.bindFlags(command, "")
	command.Flags().Lookup("environment").Usage = "environment ID (leave out for every environment)"
	command.Flags().StringVar(&state, "state", "unresolved", "errors in state: "+strings.Join(errorStates, ", "))
	command.Flags().StringVar(&sort, "sort", "count", "sort by "+strings.Join(errorSorts, ", "))
	command.Flags().StringVar(&operation, "operation", "", "only errors raised in this request or job (e.g. UsersController#show, EventJob)")
	page.bind(command, "errors")
	return command
}

func newErrorsViewCommand(options *rootOptions) *cobra.Command {
	var hours int
	var sampleID int64
	command := &cobra.Command{
		Use:   "view <id>",
		Short: "Show one error: counts, operations, and its latest occurrence",
		Long: "One error from `errors list`: its count and unhandled count over the window (default a week), the " +
			"operations it raised in, its latest stored occurrences (kept 30 days), and one occurrence's details: the " +
			"latest, or --sample-id's, or once those expire the first one Flare kept. The details are its message, " +
			"route, host, cause, and the backtrace top first, with the app's own frames marked. A trace id, when set, " +
			"is a captured trace of the same request for `traces view`. --json adds the per-bucket series and request params.",
		Args: idArgument("error"),
		RunE: func(command *cobra.Command, args []string) error {
			if err := validHours(hours); err != nil {
				return err
			}
			if command.Flags().Changed("sample-id") && sampleID <= 0 {
				return errors.New("sample-id must be a positive whole number")
			}
			query := url.Values{"hours": {strconv.Itoa(hours)}}
			api.AddInt(query, "sample_id", sampleID)
			return show(command.Context(), options, get(recordPath("errors", parseID(args), ""), query), func(response api.ErrorResponse) error {
				return writeError(options, response)
			})
		},
	}
	command.Flags().IntVar(&hours, "hours", 168, "time window: "+joinInts(allowedHours))
	command.Flags().Int64Var(&sampleID, "sample-id", 0, "show this occurrence instead of the latest (a positive ID from the samples list)")
	return command
}

func writeError(options *rootOptions, response api.ErrorResponse) error {
	detail := response.Error
	if err := writeFields(options.output, [][2]string{
		{"Error", detail.ErrorClass},
		{"Message", detail.Message},
		{"Location", detail.Location},
		{"Operation", detail.Operation},
		{"State", detail.State},
		{"Events", fmt.Sprintf("%d in the last %d hours (%d unhandled)", detail.Count, response.Hours, detail.Unhandled)},
		{"First seen", localTime(detail.FirstSeenAt)},
		{"Last seen", localTime(detail.LastSeenAt)},
		{"First revision", shortRevision(detail.FirstRevision)},
		{"Resolved", localTime(detail.ResolvedAt)},
		{"Resolved in", shortRevision(detail.ResolvedInRevision)},
		{"URL", detail.URL},
	}); err != nil {
		return err
	}
	if len(response.Operations) > 0 {
		fmt.Fprintln(options.output, "\nOperations")
		rows := make([][]string, 0, len(response.Operations))
		for _, operation := range response.Operations {
			rows = append(rows, []string{operation.Operation, fmt.Sprint(operation.Count)})
		}
		if err := writeTable(options.output, []string{"OPERATION", "COUNT"}, rows); err != nil {
			return err
		}
	}
	if len(response.Samples) > 0 {
		fmt.Fprintln(options.output, "\nSamples")
		rows := make([][]string, 0, len(response.Samples))
		for _, sample := range response.Samples {
			rows = append(rows, []string{orDash(formatInt(sample.ID)), localTime(sample.OccurredAt), shortRevision(sample.Revision)})
		}
		if err := writeTable(options.output, []string{"ID", "OCCURRED", "REVISION"}, rows); err != nil {
			return err
		}
	}
	if response.Sample == nil {
		return nil
	}
	return writeOccurrence(options, response.Sample)
}

func writeOccurrence(options *rootOptions, sample *api.ErrorOccurrence) error {
	fmt.Fprintln(options.output, "\nOccurrence")
	handled, cause := "", ""
	if sample.Handled != nil {
		handled = yesNo(*sample.Handled)
	}
	if sample.Cause["class"] != "" {
		cause = strings.TrimSpace(sample.Cause["class"] + ": " + sample.Cause["message"])
	}
	if err := writeFields(options.output, [][2]string{
		{"ID", formatInt(sample.ID)},
		{"Occurred", localTime(sample.OccurredAt)},
		{"Revision", shortRevision(sample.Revision)},
		{"Message", sample.Message},
		{"Handled", handled},
		{"Route", sample.Route},
		{"Host", sample.Host},
		{"Cause", cause},
		{"Trace", formatInt(sample.TraceID)},
	}); err != nil {
		return err
	}
	if !sample.Available || len(sample.Backtrace) == 0 {
		return nil
	}
	fmt.Fprintln(options.output, "\nBacktrace")
	frames := sample.Backtrace
	if len(frames) > errorFrames {
		frames = frames[:errorFrames]
	}
	rows := make([][]string, 0, len(frames))
	for _, frame := range frames {
		app := ""
		if frame.App {
			app = "app"
		}
		rows = append(rows, []string{fmt.Sprintf("%s:%d", frame.File, frame.Line), frame.Method, app})
	}
	if err := writeTable(options.output, []string{"FILE", "METHOD", ""}, rows); err != nil {
		return err
	}
	if more := len(sample.Backtrace) - len(frames) + sample.OmittedFrames; more > 0 {
		fmt.Fprintf(options.output, "%d more frames (--json shows up to 100)\n", more)
	}
	return nil
}
