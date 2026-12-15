package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

// The server's allowed values for traces and trace rules.
var (
	traceCaptures     = []string{"slo_failures", "errors", "all_requests"}
	traceRuleStatuses = []string{"active", "all"}
)

const (
	defaultTraceCount = 5
	maxTraceCount     = 50
	maxTraceFilters   = 5
)

// bindTraceOperation adds the optional --namespace and --target that narrow
// traces to one operation; both or neither.
// maxDepth caps how far a span is indented, whatever depth the server sends.
const maxDepth = 40

func bindTraceOperation(command *cobra.Command, operation *operationFlags) {
	operation.bind(command, "one operation's namespace: %s (with --target)",
		"its Controller#action or job class, as metrics namespace lists it (with --namespace)")
}

func newTracesCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{Use: "traces", Short: "Inspect captured traces"}
	parent.AddCommand(newTracesListCommand(options), newTracesViewCommand(options))
	return parent
}

func newTracesListCommand(options *rootOptions) *cobra.Command {
	var environment environmentFlag
	var operation operationFlags
	var page pageFlags
	command := &cobra.Command{
		Use:   "list",
		Short: "List an environment's captured traces, newest first",
		Long: "Each trace's root, when it started, its duration and span count, the rule that captured it, and why it " +
			"was kept: slow or error when a failures-only rule kept it for failing the latency SLO, baseline for a " +
			"normal request kept to compare, or blank when the rule kept every request. Narrow to one operation " +
			"with --namespace and --target. Read one with `traces view`.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(environment.validate(), operation.validate(true), page.validate()); err != nil {
				return err
			}
			query := url.Values{}
			if operation.namespace != "" {
				query.Set("namespace", operation.namespace)
				query.Set("target", operation.target)
			}
			page.apply(query)
			return show(command.Context(), options, get(environment.path("/traces"), query), func(response api.TracesResponse) error {
				nextPageHint(options, "traces", response.Pagination.Next)
				return writeTable(options.output, traceHeader, traceRows(response.Traces))
			})
		},
	}
	environment.bind(command)
	bindTraceOperation(command, &operation)
	page.bind(command, "traces")
	return command
}

var traceHeader = []string{"ID", "STARTED", "DURATION", "SPANS", "ROOT", "REASON", "RULE"}

func traceRows(traces []api.TraceSummary) [][]string {
	rows := make([][]string, 0, len(traces))
	for _, trace := range traces {
		rows = append(rows, []string{fmt.Sprint(trace.ID), localTime(trace.StartedAt), formatMilliseconds(trace.DurationMs),
			fmt.Sprint(trace.SpanCount), trace.RootName, orDash(trace.CaptureReason), trace.Rule})
	}
	return rows
}

func newTracesViewCommand(options *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "view <id>",
		Short: "Show one trace's spans in tree order",
		Long: "Each span's offset from the trace start, duration, kind (sql, cache, view, http, mailer, job, " +
			"controller, other) and name, indented under its parent, with its source file:line when recorded. An " +
			"outgoing HTTP request's name is its method, response status and URL, like GET 503 api.stripe.com/v1/charges. " +
			"In a trace of more than 500 spans, repeated siblings (like an N+1's queries) are collapsed into one row with " +
			"a count and their total duration. Spans arrive shortly after the trace; until then there are none.",
		Args: idArgument("trace"),
		RunE: func(command *cobra.Command, args []string) error {
			return show(command.Context(), options, get(recordPath("traces", parseID(args), ""), nil), func(response api.TraceResponse) error {
				trace := response.Trace
				fmt.Fprintf(options.output, "%s: %s, %d spans, started %s\n", trace.RootName, formatMilliseconds(trace.DurationMs),
					trace.SpanCount, localTime(trace.StartedAt))
				if !response.Available {
					fmt.Fprintln(options.output, response.Message)
					return nil
				}
				fmt.Fprintln(options.output)
				rows := make([][]string, 0, len(response.Spans))
				for _, span := range response.Spans {
					count := ""
					if span.Count > 1 {
						count = fmt.Sprintf("x%d", span.Count)
					}
					rows = append(rows, []string{formatMilliseconds(span.OffsetMs), formatMilliseconds(span.DurationMs), count, span.Kind,
						strings.Repeat("  ", min(max(span.Depth, 0), maxDepth)) + truncate(spanLabel(span), 80), span.Source})
				}
				if err := writeTable(options.output, []string{"OFFSET", "DURATION", "COUNT", "KIND", "SPAN", "SOURCE"}, rows); err != nil {
					return err
				}
				if response.Truncated {
					fmt.Fprintln(options.output, "More spans were cut off after 500.")
				}
				return nil
			})
		},
	}
}

// spanLabel is a span's text in `traces view`. An outgoing request's label is
// its method and host, so like the trace page it becomes the method, response
// status and URL. It keeps the host when no URL was recorded, or when the row
// collapses requests to that host whose paths may differ.
func spanLabel(span api.Span) string {
	label := span.Name
	if span.Label != "" {
		label = span.Label
	}
	if span.Kind != "http" || (span.HTTPStatus == 0 && span.URL == "") {
		return label
	}
	method, host, _ := strings.Cut(label, " ")
	parts := []string{method}
	if span.HTTPStatus != 0 {
		parts = append(parts, strconv.Itoa(span.HTTPStatus))
	}
	if span.URL != "" && span.Count <= 1 {
		host = span.URL
	}
	if host != "" {
		parts = append(parts, host)
	}
	return strings.Join(parts, " ")
}

func newTraceRulesCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{
		Use:   "trace-rules",
		Short: "Capture traces with trace rules",
		Long:  "A trace rule captures full traces of an operation for up to an hour. Starting, extending and stopping rules needs the traces:write scope.",
	}
	parent.AddCommand(newTraceRulesListCommand(options), newTraceRulesViewCommand(options), newTraceRulesCreateCommand(options),
		newTraceRulesExtendCommand(options), newTraceRulesStopCommand(options))
	return parent
}

var traceRuleHeader = []string{"ID", "STATUS", "RULE", "CAPTURE", "CAPTURED", "EXPIRES", "ESTIMATE"}

func traceRuleRow(rule api.TraceRule) []string {
	return []string{fmt.Sprint(rule.ID), rule.Status, rule.Name, rule.Capture, fmt.Sprintf("%d/%d", rule.CapturedCount, rule.RequestedCount),
		localTime(rule.ExpiresAt), rule.Estimate.String()}
}

func newTraceRulesListCommand(options *rootOptions) *cobra.Command {
	var environment environmentFlag
	var status string
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "List an environment's trace rules, newest first",
		Long: "Each rule's operation, capture mode, captured of requested traces, status (capturing, complete, " +
			"expired), when it expires, and for active rules how long until it fills. --status active (default) " +
			"lists only rules still capturing; all lists recent ones too. Read one with `trace-rules view`.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(environment.validate(), oneOf("status", status, traceRuleStatuses), inRange("limit", limit, 1, maxListLimit)); err != nil {
				return err
			}
			query := url.Values{"status": {status}, "limit": {strconv.Itoa(limit)}}
			return show(command.Context(), options, get(environment.path("/trace_rules"), query), func(response api.TraceRulesResponse) error {
				rows := make([][]string, 0, len(response.TraceRules))
				for _, rule := range response.TraceRules {
					rows = append(rows, traceRuleRow(rule))
				}
				return writeTable(options.output, traceRuleHeader, rows)
			})
		},
	}
	environment.bind(command)
	command.Flags().StringVar(&status, "status", "active", "rules to list: active or all")
	command.Flags().IntVar(&limit, "limit", defaultListLimit, fmt.Sprintf("rules to list (1-%d)", maxListLimit))
	return command
}

func newTraceRulesViewCommand(options *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "view <id>",
		Short: "Show one trace rule: progress, analysis and its traces",
		Long: "The rule's progress and time-to-fill estimate, what its traces say (where they spent their time, the " +
			"spans that dominate, likely N+1 queries), why an empty rule is empty, whether a deploy since it started " +
			"cut failures, and its traces. --json has the full analysis and comparison with the baseline traces.",
		Args: idArgument("trace rule"),
		RunE: func(command *cobra.Command, args []string) error {
			return show(command.Context(), options, get(recordPath("trace_rules", parseID(args), ""), nil), func(response api.TraceRuleDetail) error {
				return writeTraceRule(options, response)
			})
		},
	}
}

func writeTraceRule(options *rootOptions, rule api.TraceRuleDetail) error {
	headline := ""
	if rule.Analysis != nil && rule.Analysis.Summary != nil {
		headline = rule.Analysis.Summary.Headline
	}
	if err := writeFields(options.output, [][2]string{
		{"Rule", fmt.Sprintf("%d %s", rule.ID, rule.Name)},
		{"Status", rule.Status},
		{"Capture", rule.Capture},
		{"Keeps", rule.Keeps},
		{"Filters", strings.Join(rule.FilterDescriptions, "; ")},
		{"Captured", fmt.Sprintf("%d of %d (%d baseline)", rule.CapturedCount, rule.RequestedCount, rule.BaselineCount)},
		{"Started", strings.TrimSpace(localTime(rule.StartedAt) + " by " + rule.StartedBy)},
		{"Expires", localTime(rule.ExpiresAt)},
		{"Estimate", rule.Estimate.String()},
		{"Reason", rule.Reason},
		{"Analysis", headline},
		{"Health", rule.Health.String()},
		{"Fix check", rule.FixCheck.String()},
	}); err != nil {
		return err
	}
	if len(rule.Traces) == 0 {
		return nil
	}
	fmt.Fprintln(options.output, "\nTraces")
	return writeTable(options.output, traceHeader, traceRows(rule.Traces))
}

func newTraceRulesCreateCommand(options *rootOptions) *cobra.Command {
	var environment environmentFlag
	var operation operationFlags
	var capture, filters string
	var count int
	var dryRun bool
	command := &cobra.Command{
		Use:   "create",
		Short: "Start capturing traces in an environment for up to an hour",
		Long: "--capture slo_failures (default) keeps only requests or jobs slower than their latency SLO or erroring, " +
			"plus a couple of normal ones to compare; errors keeps only errored ones; all_requests keeps a sample of " +
			"everything. --count is how many to keep. Name an operation with --namespace and --target, or leave both " +
			"out and Flare picks up to three operations behind the most of what the mode keeps in the last hour (else " +
			"24 hours) and says why. If nothing qualifies it starts nothing and suggests one.\n\n" +
			"--filters is a JSON array of up to five filters, ANDed, each {\"field\", \"op\", \"value\", \"name\", " +
			"\"negate\"}: http.method in [methods], url.path prefix/equals/glob, url.query_param present/equals (with " +
			"name), http.status_code between [low, high], duration_ms between [low, high] (null for an open end). Jobs " +
			"only take duration_ms. For example: --filters '[{\"field\":\"url.path\",\"op\":\"prefix\",\"value\":\"/api/\"}]'\n\n" +
			"--dry-run says what it would start, with estimates, and starts nothing. An operation already being " +
			"traced returns its existing rule. Needs the traces:write scope.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(environment.validate(), operation.validate(true), oneOf("capture", capture, traceCaptures),
				inRange("count", count, 1, maxTraceCount)); err != nil {
				return err
			}
			body := map[string]any{"capture": capture, "count": count}
			if operation.namespace != "" {
				body["namespace"], body["target"] = operation.namespace, operation.target
			}
			if filters != "" {
				var list []json.RawMessage
				if err := json.Unmarshal([]byte(filters), &list); err != nil || list == nil {
					return errors.New("filters must be a JSON array of filter objects")
				}
				if len(list) > maxTraceFilters {
					return fmt.Errorf("filters accepts at most %d filters", maxTraceFilters)
				}
				for _, filter := range list {
					if !bytes.HasPrefix(bytes.TrimSpace(filter), []byte{'{'}) {
						return errors.New("filters must be a JSON array of filter objects")
					}
				}
				body["filters"] = list
			}
			if dryRun {
				body["dry_run"] = true
			}
			call := request{method: http.MethodPost, path: environment.path("/trace_rules"), body: body}
			return show(command.Context(), options, call, func(response api.StartTracingResponse) error {
				return writeStartTracing(options, response)
			})
		},
	}
	environment.bind(command)
	bindTraceOperation(command, &operation)
	command.Flags().StringVar(&capture, "capture", "slo_failures", "what to keep: "+strings.Join(traceCaptures, ", "))
	command.Flags().IntVar(&count, "count", defaultTraceCount, fmt.Sprintf("traces to keep (1-%d)", maxTraceCount))
	command.Flags().StringVar(&filters, "filters", "", "JSON array of filters narrowing what's kept (see above)")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "say what it would start, and start nothing")
	return command
}

func writeStartTracing(options *rootOptions, response api.StartTracingResponse) error {
	if response.DryRun {
		fmt.Fprintf(options.output, "%s: dry run, nothing started\n\n", response.Environment.Name)
		rows := make([][]string, 0, len(response.WouldStart))
		for _, pick := range response.WouldStart {
			outcome := pick.Keeps
			switch {
			case pick.Error != "":
				outcome = "can't start: " + pick.Error
			case pick.AlreadyActive != nil:
				outcome = fmt.Sprintf("already active as rule %d", *pick.AlreadyActive)
			}
			rows = append(rows, []string{pick.Namespace, pick.Target, outcome, pick.Estimate.String(), pick.Reason})
		}
		if err := writeTable(options.output, []string{"NAMESPACE", "TARGET", "WOULD", "ESTIMATE", "REASON"}, rows); err != nil {
			return err
		}
	} else if len(response.TraceRules) > 0 {
		rows := make([][]string, 0, len(response.TraceRules))
		for _, rule := range response.TraceRules {
			rows = append(rows, append(traceRuleRow(rule), rule.Result))
		}
		if err := writeTable(options.output, append(append([]string{}, traceRuleHeader...), "RESULT"), rows); err != nil {
			return err
		}
	}
	for _, line := range response.Errors {
		fmt.Fprintln(options.output, line)
	}
	if response.Message != "" {
		fmt.Fprintln(options.output, response.Message)
	}
	if response.Suggestion != nil && response.Suggestion.Message != "" {
		fmt.Fprintln(options.output, response.Suggestion.Message)
	}
	return nil
}

func newTraceRulesExtendCommand(options *rootOptions) *cobra.Command {
	var count int
	command := &cobra.Command{
		Use:   "extend <id>",
		Short: "Get more traces from a trace rule",
		Long: "Raises the rule's target by --count (default: doubles it) and gives it at least another hour. Reopens " +
			"an expired rule unless its operation already has an active one. Needs the traces:write scope.",
		Args: idArgument("trace rule"),
		RunE: func(command *cobra.Command, args []string) error {
			body := map[string]any{}
			if command.Flags().Changed("count") {
				if err := inRange("count", count, 1, maxTraceCount); err != nil {
					return err
				}
				body["count"] = count
			}
			call := request{method: http.MethodPost, path: recordPath("trace_rules", parseID(args), "/extend"), body: body}
			return show(command.Context(), options, call, func(response api.TraceRuleDetail) error {
				return writeTraceRule(options, response)
			})
		},
	}
	command.Flags().IntVar(&count, "count", 0, fmt.Sprintf("traces to add (1-%d; default doubles the target)", maxTraceCount))
	return command
}

func newTraceRulesStopCommand(options *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "stop <id>",
		Short: "Stop a trace rule now",
		Long:  "Stops the rule. The traces it already kept stay. Needs the traces:write scope.",
		Args:  idArgument("trace rule"),
		RunE: func(command *cobra.Command, args []string) error {
			call := request{method: http.MethodPost, path: recordPath("trace_rules", parseID(args), "/stop")}
			return show(command.Context(), options, call, func(response api.TraceRuleDetail) error {
				return writeTraceRule(options, response)
			})
		},
	}
}
