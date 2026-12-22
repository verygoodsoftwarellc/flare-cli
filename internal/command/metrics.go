package command

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

// The server's allowed values, shared by the CLI help text and validation.
var (
	allowedHours = []int{1, 6, 24, 48, 168, 672}
	namespaces   = []string{"web", "job", "db", "http", "cache", "view"}
	dimensions   = []string{"namespace", "service", "target", "operation"}
	querySorts   = []string{"count", "sum", "avg", "error_rate", "slow", "slo"}
	sorts        = append(slices.Clone(querySorts), "impact")
	directions   = []string{"asc", "desc"}
	// under_95 ranks web and job operations by the edge 95% of measured
	// requests finished within, then the share slower than it.
	namespaceSorts = append(slices.Clone(sorts), "under_95")
)

const (
	maxFilterLength = 255
	maxQueryLimit   = 100
	maxSeriesLimit  = 25

	maxOverviewEnvironments = 25
	defaultNamespaceLimit   = 25

	windowHelp    = "Windows of 1 or 6 hours use minute buckets, 24 to 168 hours use hour buckets, and 672 hours uses day buckets; hours 1 is a rolling 60 minute window ending now."
	seriesHelp    = "Every series is {count, sum, error_count} arrays aligned to the response's buckets array (per-bucket avg = sum/count); data_through is the latest bucket with data."
	dimensionHelp = "Dimension meanings by namespace: web — service: framework, target: controller#action, operation: HTTP status class (2xx..5xx); " +
		"job — service: backend (solid_queue, sidekiq), target: job class, operation: perform; db — service: adapter, target: table, operation: SQL verb; " +
		"http — service: remote host, target: method and path, operation: HTTP status class; cache — service: store, operation: read.hit/read.miss/write/delete; " +
		"view — service: renderer, target: template path, operation: template/partial/layout/collection."
)

func joinInts(values []int) string {
	parts := make([]string, len(values))
	for index, value := range values {
		parts[index] = strconv.Itoa(value)
	}
	return strings.Join(parts, ", ")
}

// scope is the environment, window, and for metrics the namespace, that a
// call about one environment over time takes.
type scope struct {
	environment environmentFlag
	Namespace   string
	Hours       int
}

// bindFlags adds -e and --hours, and --namespace when namespaceHelp is set.
func (s *scope) bindFlags(command *cobra.Command, namespaceHelp string) {
	s.environment.bind(command)
	if namespaceHelp != "" {
		command.Flags().StringVarP(&s.Namespace, "namespace", "n", "", namespaceHelp)
	}
	command.Flags().IntVar(&s.Hours, "hours", 24, "time window: "+joinInts(allowedHours))
}

func (s scope) validate(namespaceRequired bool) error {
	var namespace error
	switch {
	case s.Namespace != "":
		namespace = oneOf("namespace", s.Namespace, namespaces)
	case namespaceRequired:
		namespace = required("namespace", s.Namespace)
	}
	return errors.Join(s.environment.validate(), namespace, validHours(s.Hours))
}

// values are the scope's query parameters. The environment, and the namespace
// on one namespace's endpoints, go in the path.
func (s scope) values() url.Values {
	return url.Values{"hours": {strconv.Itoa(s.Hours)}}
}

// environmentPath is an endpoint under the scope's environment.
func (s scope) environmentPath(endpoint string) string {
	return s.environment.path(endpoint)
}

// namespacePath is an endpoint under the scope's namespace.
func (s scope) namespacePath(endpoint string) string {
	return s.environmentPath("/namespaces/" + url.PathEscape(s.Namespace) + endpoint)
}

// selector narrows to one operation by exact service / target / operation.
type selector struct {
	Service   string
	Target    string
	Operation string
}

func (s *selector) bindFlags(command *cobra.Command) {
	command.Flags().StringVar(&s.Service, "service", "", "filter to one service (e.g. rails, solid_queue, a host)")
	command.Flags().StringVar(&s.Target, "target", "", "filter to one target (e.g. UsersController#index, EventJob)")
	command.Flags().StringVar(&s.Operation, "operation", "", "filter to one operation (status class such as 2xx for web/http)")
}

func (s selector) validate() error {
	return errors.Join(maxLength("service", s.Service), maxLength("target", s.Target), maxLength("operation", s.Operation))
}

func (s selector) apply(query url.Values) {
	for name, value := range map[string]string{"service": s.Service, "target": s.Target, "operation": s.Operation} {
		if value != "" {
			query.Set(name, value)
		}
	}
}

func selectorValue(s api.Selector, dimension string) string {
	switch dimension {
	case "namespace":
		return s.Namespace
	case "service":
		return s.Service
	case "target":
		return s.Target
	case "operation":
		return s.Operation
	}
	return ""
}

// --- table rendering shared by every metrics command ---

var (
	deployHeader    = []string{"TIME", "REVISION", "ROLLOUT"}
	statsHeader     = []string{"COUNT", "SUM", "AVG", "ERROR"}
	operationHeader = append(append([]string{"OPERATION"}, statsHeader...), "IMPACT")
	// The 95% figure sits after AVG, where the web page puts its latency column.
	latencyOperationHeader = slices.Insert(slices.Clone(operationHeader), under95Column, "95% UNDER")
)

const under95Column = 4

func statsCells(count, sum int64, avg, errorRate float64) []string {
	return []string{fmt.Sprint(count), formatSum(sum), formatMilliseconds(avg), fmt.Sprintf("%.2f%%", errorRate)}
}

// countNouns mirrors Flare's UnitNames.plural.
var countNouns = map[string]string{"web": "requests", "job": "runs", "db": "queries", "view": "renders"}

func countNoun(namespace string) string {
	if noun, ok := countNouns[namespace]; ok {
		return noun
	}
	return "calls"
}

func statsSummary(namespace string, stats api.Stats) string {
	return fmt.Sprintf("%d %s, %s total, %s avg, %.2f%% errors", stats.Count, countNoun(namespace), formatSum(stats.Sum), formatMilliseconds(stats.Avg), stats.ErrorRate)
}

func impactCell(impact *float64) string {
	if impact == nil {
		return ""
	}
	return fmt.Sprintf("%.1f%%", *impact)
}

// withSloColumn adds the rate --sort slow or slo ranks by, which no other
// column shows.
func withSloColumn(sort string, header []string, rows [][]string, rates func(row int) api.SloRates) ([]string, [][]string) {
	var column string
	var rate func(api.SloRates) float64
	switch sort {
	case "slow":
		column, rate = "SLOW", func(slo api.SloRates) float64 { return slo.SlowRate }
	case "slo":
		column, rate = "FAILED OR SLOW", func(slo api.SloRates) float64 { return slo.SloFailureRate }
	default:
		return header, rows
	}
	for index := range rows {
		rows[index] = append(rows[index], fmt.Sprintf("%.2f%%", rate(rates(index))))
	}
	return append(slices.Clone(header), column), rows
}

func operationRow(name string, count, sum int64, avg, errorRate float64, impact *float64) []string {
	return append(append([]string{name}, statsCells(count, sum, avg, errorRate)...), impactCell(impact))
}

func rankedRows(operations []api.RankedOperation) [][]string {
	rows := make([][]string, 0, len(operations))
	for _, operation := range operations {
		rows = append(rows, operationRow(operation.Operation, operation.Count, operation.Sum, operation.Avg, operation.ErrorRate, operation.Impact))
	}
	return rows
}

func metricRows(operations []api.Metric) [][]string {
	rows := make([][]string, 0, len(operations))
	for _, operation := range operations {
		rows = append(rows, operationRow(operation.Operation, operation.Count, operation.Sum, operation.Avg, operation.ErrorRate, &operation.Impact))
	}
	return rows
}

func latencyMetricRows(operations []api.Metric) [][]string {
	rows := metricRows(operations)
	for index, operation := range operations {
		rows[index] = slices.Insert(rows[index], under95Column, under95Cell(operation.UnderMs))
	}
	return rows
}

// under95Cell writes the 95% figure as the Flare pages do: the edge ("2.5ms",
// "1s"), "over 5m" past the last edge, and blank when too few requests were
// measured.
func under95Cell(underMs map[string]*float64) string {
	ms, ok := underMs["95"]
	switch {
	case !ok:
		return ""
	case ms == nil:
		return "over 5m"
	case *ms < 1_000:
		return strconv.FormatFloat(*ms, 'f', -1, 64) + "ms"
	case *ms < 60_000:
		return strconv.FormatFloat(*ms/1_000, 'f', -1, 64) + "s"
	}
	return strconv.FormatFloat(*ms/60_000, 'f', -1, 64) + "m"
}

// seriesRows renders bucket-aligned arrays one bucket per row, deriving avg
// and error rate the same way the server does for window totals.
func seriesRows(buckets []string, resolution string, series api.Series) ([][]string, error) {
	if len(series.Count) != len(buckets) || len(series.Sum) != len(buckets) || len(series.ErrorCount) != len(buckets) {
		return nil, errors.New("invalid series response: count, sum, and error_count must match buckets")
	}
	rows := make([][]string, 0, len(buckets))
	for index, bucket := range buckets {
		count, sum, errorCount := series.Count[index], series.Sum[index], series.ErrorCount[index]
		avg, errorRate := 0.0, 0.0
		if count > 0 {
			avg = float64(sum) / float64(count)
			errorRate = float64(errorCount) / float64(count) * 100
		}
		rows = append(rows, append([]string{bucketTime(bucket, resolution)}, statsCells(count, sum, avg, errorRate)...))
	}
	return rows, nil
}

// bucketTime shows a bucket start in local time, as the Flare web charts do,
// with the zone so the repeated hour when clocks fall back stays distinct.
// Day buckets are calendar days, so they keep the date the server sent.
func bucketTime(value, resolution string) string {
	if resolution != "day" {
		return localTime(value)
	}
	start, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return start.Format(time.DateOnly)
}

// localTime shows a server timestamp in local time, with the zone.
func localTime(value string) string {
	moment, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return moment.Local().Format("2006-01-02 15:04 MST")
}

// deployRows lists deploys the way the environment page's Deploys table does:
// start time, short revision (marked when it's a rollback), and rollout.
func deployRows(changes []api.Change) [][]string {
	rows := make([][]string, 0, len(changes))
	for _, change := range changes {
		revision := shortRevision(change.Revision)
		if change.Rollback {
			revision += " rollback"
		}
		rows = append(rows, []string{localTime(change.OccurredAt), revision, deployRollout(change.RolloutSeconds)})
	}
	return rows
}

// shortRevision matches Flare's: 7 characters of a hex SHA, else up to 12.
func shortRevision(revision string) string {
	if len(revision) >= 7 && strings.Trim(strings.ToLower(revision), "0123456789abcdef") == "" {
		return revision[:7]
	}
	if runes := []rune(revision); len(runes) > 12 {
		return string(runes[:12])
	}
	return revision
}

// deployRollout matches the environment page's rollout column.
func deployRollout(seconds *float64) string {
	if seconds == nil {
		return "rolling out"
	}
	whole := int(*seconds)
	if whole < 1 {
		return "instant"
	}
	if whole < 60 {
		return fmt.Sprintf("%ds", whole)
	}
	minutes, rest := whole/60, whole%60
	if rest == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dm %ds", minutes, rest)
}

func dataThrough(value *string, resolution string) string {
	if value == nil {
		return "no data"
	}
	return "data through " + bucketTime(*value, resolution)
}

// --- commands ---

func newMetricsCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{Use: "metrics", Short: "Inspect performance metrics"}
	parent.AddCommand(newOverviewCommand(options, "overview"), newNamespaceCommand(options), newNamespaceOverviewCommand(options), newSeriesCommand(options), newQueryCommand(options))
	return parent
}

// newOverviewCommand is GET /api/v1/overviews, as `metrics overview` and as
// `environment overviews`.
func newOverviewCommand(options *rootOptions, use string) *cobra.Command {
	var environmentIDs []int64
	var hours, limit int
	var sort string
	command := &cobra.Command{
		Use:   use,
		Short: "Summarize one or more environments",
		Long: "Per-namespace stats, the top operations in each namespace, and the window's deploys for up to " +
			strconv.Itoa(maxOverviewEnvironments) + " environments at once, as on each environment's page in Flare.",
		RunE: func(command *cobra.Command, _ []string) error {
			if len(environmentIDs) == 0 {
				return errors.New("at least one --environment is required")
			}
			if len(environmentIDs) > maxOverviewEnvironments {
				return fmt.Errorf("at most %d environments at once", maxOverviewEnvironments)
			}
			if err := errors.Join(validHours(hours), oneOf("sort", sort, sorts), inRange("limit", limit, 1, maxSeriesLimit)); err != nil {
				return err
			}
			ids := make([]string, len(environmentIDs))
			for index, id := range environmentIDs {
				ids[index] = strconv.FormatInt(id, 10)
			}
			query := url.Values{
				"environment_ids": {strings.Join(ids, ",")},
				"hours":           {strconv.Itoa(hours)},
				"sort":            {sort},
				"limit":           {strconv.Itoa(limit)},
			}
			return show(command.Context(), options, get("/api/v1/overviews", query), func(response api.OverviewsResponse) error {
				return writeOverviews(options, response, sort)
			})
		},
	}
	command.Flags().Int64SliceVarP(&environmentIDs, "environment", "e", nil, fmt.Sprintf("environment ID (repeatable or comma separated, at most %d)", maxOverviewEnvironments))
	command.Flags().IntVar(&hours, "hours", 24, "time window: "+joinInts(allowedHours))
	command.Flags().StringVar(&sort, "sort", "sum", "rank operations by "+strings.Join(sorts, ", "))
	command.Flags().IntVar(&limit, "limit", 5, fmt.Sprintf("top operations per namespace (1-%d)", maxSeriesLimit))
	return command
}

func writeOverviews(options *rootOptions, response api.OverviewsResponse, sort string) error {
	rows := [][]string{}
	for _, overview := range response.Overviews {
		for _, namespace := range overview.Namespaces {
			rows = append(rows, append([]string{overview.Environment.Name, namespace.Namespace}, statsCells(namespace.Count, namespace.Sum, namespace.Avg, namespace.ErrorRate)...))
		}
	}
	if err := writeTable(options.output, append([]string{"ENVIRONMENT", "NAMESPACE"}, statsHeader...), rows); err != nil {
		return err
	}
	for _, overview := range response.Overviews {
		for _, namespace := range overview.Namespaces {
			if len(namespace.Operations) == 0 {
				continue
			}
			fmt.Fprintf(options.output, "\n%s %s: top operations by %s\n", overview.Environment.Name, namespace.Namespace, sort)
			header, rows := withSloColumn(sort, operationHeader, metricRows(namespace.Operations), func(row int) api.SloRates {
				return namespace.Operations[row].SloRates
			})
			if err := writeTable(options.output, header, rows); err != nil {
				return err
			}
		}
	}
	for _, overview := range response.Overviews {
		if len(overview.Changes) == 0 {
			continue
		}
		fmt.Fprintf(options.output, "\n%s: deploys\n", overview.Environment.Name)
		if err := writeTable(options.output, deployHeader, deployRows(overview.Changes)); err != nil {
			return err
		}
	}
	return nil
}

func newNamespaceCommand(options *rootOptions) *cobra.Command {
	var scope scope
	var page pageFlags
	var sort, direction, search string
	command := &cobra.Command{
		Use:   "namespace",
		Short: "List operations in a namespace",
		Long: "The Flare namespace page's operations table. Web and job tables add 95% UNDER, the bucket edge 95% of " +
			"measured requests finished within; it is blank when fewer than 90% of requests were measured.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(scope.validate(true), oneOf("sort", sort, namespaceSorts), oneOf("direction", direction, directions),
				page.validate()); err != nil {
				return err
			}
			latency := slices.Contains(operationNamespaces, scope.Namespace)
			if sort == "under_95" && !latency {
				return errors.New("under_95 sorts web and job operations only")
			}
			query := scope.values()
			query.Set("sort", sort)
			query.Set("direction", direction)
			query.Set("q", search)
			page.apply(query)
			return show(command.Context(), options, get(scope.namespacePath("/operations"), query), func(response api.NamespaceResponse) error {
				nextPageHint(options, "operations", response.Pagination.Next)
				header, toRows := operationHeader, metricRows
				if latency {
					header, toRows = latencyOperationHeader, latencyMetricRows
				}
				header, rows := withSloColumn(sort, header, toRows(response.Operations), func(row int) api.SloRates {
					return response.Operations[row].SloRates
				})
				return writeTable(options.output, header, rows)
			})
		},
	}
	scope.bindFlags(command, strings.Join(namespaces, ", "))
	command.Flags().StringVar(&sort, "sort", "sum", "sort field: "+strings.Join(namespaceSorts, ", ")+" (web and job only)")
	command.Flags().StringVar(&direction, "direction", "desc", "asc or desc")
	command.Flags().StringVar(&search, "search", "", "filter operations")
	page.bindLimits(command, "operations", defaultNamespaceLimit, maxListLimit)
	return command
}

func newNamespaceOverviewCommand(options *rootOptions) *cobra.Command {
	var scope scope
	var limit int
	command := &cobra.Command{
		Use:   "namespace-overview",
		Short: "Namespace stats, series, and top operations with series",
		Long: "Mirror of the Flare namespace page: stats and a time series for the namespace plus the top " +
			"operations by sum and by count, each with its own series. " + windowHelp + " The table output shows " +
			"the rankings; use --json for the bucket-aligned series arrays.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := scope.validate(true); err != nil {
				return err
			}
			query := scope.values()
			query.Set("limit", strconv.Itoa(limit))
			return show(command.Context(), options, get(scope.namespacePath(""), query), func(response api.NamespaceOverviewResponse) error {
				fmt.Fprintf(options.output, "%s %s: %s, %s of environment time (%d %s buckets, %s)\n\n",
					response.Environment.Name, response.Namespace, statsSummary(response.Namespace, response.Stats), impactCell(response.Stats.Impact),
					len(response.Buckets), response.Bucket, dataThrough(response.DataThrough, response.Bucket))
				fmt.Fprintln(options.output, "Top by sum")
				if err := writeTable(options.output, operationHeader, rankedRows(response.TopBySum)); err != nil {
					return err
				}
				fmt.Fprintln(options.output, "\nTop by count")
				return writeTable(options.output, operationHeader, rankedRows(response.TopByCount))
			})
		},
	}
	scope.bindFlags(command, strings.Join(namespaces, ", "))
	command.Flags().IntVar(&limit, "limit", 10, fmt.Sprintf("top operations per ranking (1-%d)", maxSeriesLimit))
	return command
}

func newSeriesCommand(options *rootOptions) *cobra.Command {
	var scope scope
	var selector selector
	command := &cobra.Command{
		Use:   "series",
		Short: "Time series for a namespace or one operation",
		Long: "Mirror of the Flare operation page: stats, one row per bucket (count, sum, avg, error rate), and the window's deploys. " +
			windowHelp + " Narrow to one operation with the selector fields shown by `flare-cli metrics namespace --json`.",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := errors.Join(scope.validate(true), selector.validate()); err != nil {
				return err
			}
			query := scope.values()
			selector.apply(query)
			return show(command.Context(), options, get(scope.namespacePath("/series"), query), func(response api.OperationSeriesResponse) error {
				rows, err := seriesRows(response.Buckets, response.Bucket, response.Series)
				if err != nil {
					return err
				}
				fmt.Fprintf(options.output, "%s %s: %s (%d %s buckets, %s)\n\n",
					response.Environment.Name, response.Namespace, statsSummary(response.Namespace, response.Stats),
					len(response.Buckets), response.Bucket, dataThrough(response.DataThrough, response.Bucket))
				if err := writeTable(options.output, append([]string{"TIME"}, statsHeader...), rows); err != nil {
					return err
				}
				if len(response.Changes) == 0 {
					return nil
				}
				fmt.Fprintln(options.output, "\nDeploys")
				return writeTable(options.output, deployHeader, deployRows(response.Changes))
			})
		},
	}
	scope.bindFlags(command, strings.Join(namespaces, ", "))
	selector.bindFlags(command)
	return command
}

func newQueryCommand(options *rootOptions) *cobra.Command {
	var scope scope
	var selector selector
	var limit, minCount int
	var sort, direction string
	var groupBy []string
	var series bool
	command := &cobra.Command{
		Use:   "query",
		Short: "Generic metrics query: filter, group, rank, optionally with series",
		Long: "Filter on any of namespace, service, target, and operation; group by any subset of them; rank the " +
			"groups by " + strings.Join(querySorts, ", ") + "; and optionally attach a series to the total and to each " +
			"group. The other metrics commands are presets of this one. " + windowHelp + " " + dimensionHelp,
		RunE: func(command *cobra.Command, _ []string) error {
			groups := strings.Join(groupBy, ",")
			maxLimit := maxQueryLimit
			if series {
				maxLimit = maxSeriesLimit
			}
			if err := errors.Join(scope.validate(false), selector.validate(), validGroupBy(groups), oneOf("sort", sort, querySorts),
				oneOf("direction", direction, directions), inRange("limit", limit, 1, maxLimit)); err != nil {
				return err
			}
			if series && !options.json {
				return errors.New("--series requires --json")
			}
			if minCount < 0 {
				return errors.New("min-count must be 0 or more")
			}
			query := scope.values()
			if scope.Namespace != "" {
				query.Set("namespace", scope.Namespace)
			}
			selector.apply(query)
			query.Set("sort", sort)
			query.Set("direction", direction)
			query.Set("limit", strconv.Itoa(limit))
			if len(groupBy) > 0 {
				query.Set("group_by", groups)
			}
			if series {
				query.Set("series", "true")
			}
			if minCount > 0 {
				query.Set("min_count", strconv.Itoa(minCount))
			}
			return show(command.Context(), options, get(scope.environmentPath("/metrics"), query), func(response api.QueryResponse) error {
				return writeQuery(options, scope.Namespace, response)
			})
		},
	}
	scope.bindFlags(command, "filter: "+strings.Join(namespaces, ", "))
	selector.bindFlags(command)
	command.Flags().StringSliceVar(&groupBy, "group-by", nil, "group by dimensions: "+strings.Join(dimensions, ", ")+" (repeatable or comma separated)")
	command.Flags().StringVar(&sort, "sort", "sum", "rank groups by "+strings.Join(querySorts, ", "))
	command.Flags().StringVar(&direction, "direction", "desc", "asc or desc")
	command.Flags().IntVar(&limit, "limit", 10, fmt.Sprintf("groups to return (1-%d, or 1-%d with --series)", maxQueryLimit, maxSeriesLimit))
	command.Flags().BoolVar(&series, "series", false, "attach a bucketed series to the total and each group (requires --json)")
	command.Flags().IntVar(&minCount, "min-count", 0, "ignore groups with a lower count (useful with --sort error_rate)")
	return command
}

// validGroupBy parses group_by as the server does, so nothing it accepts is
// rejected here. The cutset is Ruby's String#strip whitespace, which unlike
// strings.TrimSpace leaves non-ASCII spaces in place.
func validGroupBy(groups string) error {
	for _, dimension := range strings.Split(groups, ",") {
		if dimension = strings.Trim(dimension, " \t\n\v\f\r"); dimension == "" {
			continue
		}
		if err := oneOf("group-by", dimension, dimensions); err != nil {
			return err
		}
	}
	return nil
}

func writeQuery(options *rootOptions, namespace string, response api.QueryResponse) error {
	fmt.Fprintf(options.output, "%s: %s (%s)\n",
		response.Environment.Name, statsSummary(namespace, response.Total.Stats), dataThrough(response.DataThrough, response.Bucket))
	if len(response.Groups) == 0 {
		return nil
	}
	fmt.Fprintln(options.output)
	header := []string{"LABEL"}
	for _, dimension := range response.GroupBy {
		header = append(header, strings.ToUpper(dimension))
	}
	header = append(append(header, statsHeader...), "IMPACT")
	rows := make([][]string, 0, len(response.Groups))
	for _, group := range response.Groups {
		row := []string{group.Label}
		for _, dimension := range response.GroupBy {
			row = append(row, selectorValue(group.Selector, dimension))
		}
		rows = append(rows, append(append(row, statsCells(group.Count, group.Sum, group.Avg, group.ErrorRate)...), impactCell(group.Impact)))
	}
	header, rows = withSloColumn(response.Sort, header, rows, func(row int) api.SloRates { return response.Groups[row].SloRates })
	return writeTable(options.output, header, rows)
}
