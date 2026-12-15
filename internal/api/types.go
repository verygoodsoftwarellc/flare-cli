package api

type Pagination struct {
	Next     *string `json:"next"`
	Previous *string `json:"previous"`
}

type Organization struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Project struct {
	ID             int64  `json:"id"`
	OrganizationID int64  `json:"organization_id"`
	Name           string `json:"name"`
}

type Environment struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	Name      string `json:"name"`
	// Kind is production or other.
	Kind string `json:"kind,omitempty"`
}

// Selector identifies one operation (or one group of a generic query)
// precisely enough to pass back as a filter. Blank parts are omitted by the
// server.
type Selector struct {
	Namespace string `json:"namespace,omitempty"`
	Service   string `json:"service,omitempty"`
	Target    string `json:"target,omitempty"`
	Operation string `json:"operation,omitempty"`
}

type Metric struct {
	Operation string    `json:"operation,omitempty"`
	Selector  *Selector `json:"selector,omitempty"`
	Impact    float64   `json:"impact"`
	Count     int64     `json:"count"`
	Sum       int64     `json:"sum"`
	Avg       float64   `json:"avg"`
	ErrorRate float64   `json:"error_rate"`
	// UnderMs is the bucket edge 50%, 95% and 99% of measured requests
	// finished within, keyed "50", "95" and "99", on web and job namespace
	// rows. It is null when fewer than 90% were measured, and a percent is
	// null past the last edge.
	UnderMs map[string]*float64 `json:"under_ms,omitempty"`
}

type Namespace struct {
	Namespace  string   `json:"namespace"`
	Impact     float64  `json:"impact"`
	Count      int64    `json:"count"`
	Sum        int64    `json:"sum"`
	Avg        float64  `json:"avg"`
	ErrorRate  float64  `json:"error_rate"`
	Operations []Metric `json:"operations"`
}

// Window describes the time range a metrics response covers. Bucket is
// minute (1h/6h), hour (24h-168h), or day (672h).
type Window struct {
	Hours       int    `json:"hours"`
	Bucket      string `json:"bucket,omitempty"`
	AsOf        string `json:"as_of"`
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
}

type Overview struct {
	Environment Environment `json:"environment"`
	Window
	Changes     []Change    `json:"changes,omitempty"`
	DataThrough *string     `json:"data_through"`
	Namespaces  []Namespace `json:"namespaces"`
}

// Stats are totals over a window: sum and avg in milliseconds, error_rate a percentage.
type Stats struct {
	Count      int64   `json:"count"`
	Sum        int64   `json:"sum"`
	Avg        float64 `json:"avg"`
	ErrorCount int64   `json:"error_count"`
	ErrorRate  float64 `json:"error_rate"`
	// Impact is present only where the server reports it (groups and the
	// namespace total); a pointer keeps a reported zero distinct from absent.
	Impact *float64 `json:"impact,omitempty"`
}

// Series holds one value per entry of the response's Buckets, zero-filled.
// Per-bucket avg is Sum[i]/Count[i]; per-bucket error rate is ErrorCount[i]/Count[i].
type Series struct {
	Count      []int64 `json:"count"`
	Sum        []int64 `json:"sum"`
	ErrorCount []int64 `json:"error_count"`
}

// SeriesEnvelope is shared by every series-shaped response. Buckets lists the
// bucket start times every Series in the response is aligned to.
type SeriesEnvelope struct {
	Environment Environment `json:"environment"`
	Namespace   string      `json:"namespace"`
	Window
	Buckets     []string `json:"buckets"`
	DataThrough *string  `json:"data_through"`
	Stats       Stats    `json:"stats"`
	Series      Series   `json:"series"`
}

type OperationSeriesResponse struct {
	SeriesEnvelope
	Selector Selector `json:"selector"`
	Changes  []Change `json:"changes,omitempty"`
}

type RankedOperation struct {
	Operation string    `json:"operation"`
	Selector  *Selector `json:"selector,omitempty"`
	Stats
	Series Series `json:"series"`
}

// QueryTotal is the filtered set's totals, with a series when requested.
type QueryTotal struct {
	Stats
	Series *Series `json:"series,omitempty"`
}

type QueryGroup struct {
	Selector Selector `json:"selector"`
	Label    string   `json:"label"`
	Stats
	Series *Series `json:"series,omitempty"`
}

// QueryResponse is the generic GET /api/v1/environments/:environment_id/metrics
// result. Buckets is present only when series were requested.
type QueryResponse struct {
	Environment Environment `json:"environment"`
	Window
	Buckets     []string     `json:"buckets,omitempty"`
	Filter      Selector     `json:"filter"`
	GroupBy     []string     `json:"group_by"`
	Sort        string       `json:"sort"`
	Direction   string       `json:"direction"`
	Limit       int          `json:"limit"`
	MinCount    int          `json:"min_count"`
	DataThrough *string      `json:"data_through"`
	Total       QueryTotal   `json:"total"`
	Groups      []QueryGroup `json:"groups"`
}

type NamespaceOverviewResponse struct {
	SeriesEnvelope
	TopBySum   []RankedOperation `json:"top_by_sum"`
	TopByCount []RankedOperation `json:"top_by_count"`
}

type OrganizationsResponse struct {
	Organizations []Organization `json:"organizations"`
	Pagination    Pagination     `json:"pagination"`
}

type ProjectsResponse struct {
	Projects   []Project  `json:"projects"`
	Pagination Pagination `json:"pagination"`
}

type EnvironmentsResponse struct {
	Environments []Environment `json:"environments"`
	Pagination   Pagination    `json:"pagination"`
}

type OverviewsResponse struct {
	Overviews []Overview `json:"overviews"`
}

type NamespaceResponse struct {
	Environment Environment `json:"environment"`
	Namespace   string      `json:"namespace"`
	Window
	Operations []Metric   `json:"operations"`
	Pagination Pagination `json:"pagination"`
}

// Change is a deploy detected from the revision the Flare gem reports.
// FinishedAt and RolloutSeconds are null while it is still rolling out, and
// Bucket, the start of the series bucket it began in, is null when it began
// before the window.
type Change struct {
	ID               int64    `json:"id"`
	Kind             string   `json:"kind"`
	Title            string   `json:"title"`
	Revision         string   `json:"revision"`
	PreviousRevision *string  `json:"previous_revision"`
	Rollback         bool     `json:"rollback"`
	OccurredAt       string   `json:"occurred_at"`
	FinishedAt       *string  `json:"finished_at"`
	RolloutSeconds   *float64 `json:"rollout_seconds"`
	Bucket           *string  `json:"bucket"`
}

// ChangesResponse is GET /api/v1/environments/:id/changes.
type ChangesResponse struct {
	Environment Environment `json:"environment"`
	Window
	Changes []Change `json:"changes"`
}

// Integration is a Slack channel or webhook an environment's alerts go to,
// never its URL or secret.
type Integration struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Urgent  bool   `json:"urgent"`
	HeadsUp bool   `json:"heads_up"`
}

type IntegrationsResponse struct {
	Environment  Environment   `json:"environment"`
	Integrations []Integration `json:"integrations"`
}

// ErrorSummary is one distinct error; Count is its events in the window.
type ErrorSummary struct {
	ID              int64    `json:"id"`
	Fingerprint     string   `json:"fingerprint"`
	ErrorClass      string   `json:"error_class"`
	Message         string   `json:"message"`
	Location        string   `json:"location"`
	Operation       string   `json:"operation"`
	State           string   `json:"state"`
	FirstSeenAt     string   `json:"first_seen_at"`
	LastSeenAt      string   `json:"last_seen_at"`
	Count           int64    `json:"count"`
	FailedPercent   *float64 `json:"failed"`
	FailedOperation string   `json:"failed_operation"`
	URL             string   `json:"url"`
}

type ErrorsResponse struct {
	Environment Environment      `json:"environment"`
	Hours       int              `json:"hours"`
	WindowStart string           `json:"window_start"`
	State       string           `json:"state"`
	Sort        string           `json:"sort"`
	Operation   *string          `json:"operation"`
	StateCounts map[string]int64 `json:"state_counts"`
	Errors      []ErrorSummary   `json:"errors"`
	Pagination  Pagination       `json:"pagination"`
}

type ErrorDetail struct {
	ErrorSummary
	Unhandled          int64  `json:"unhandled"`
	FirstRevision      string `json:"first_revision"`
	ResolvedAt         string `json:"resolved_at"`
	ResolvedInRevision string `json:"resolved_in_revision"`
}

// ErrorSample is one stored occurrence. ID is null for the occurrence Flare
// kept once the samples expired.
type ErrorSample struct {
	ID         *int64 `json:"id"`
	OccurredAt string `json:"occurred_at"`
	Revision   string `json:"revision"`
	HexTraceID string `json:"hex_trace_id"`
}

type Frame struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Method string `json:"method"`
	App    bool   `json:"app"`
}

// ErrorOccurrence is one occurrence's details. Available is false once they
// expire, and Message then says why.
type ErrorOccurrence struct {
	ErrorSample
	TraceID       *int64            `json:"trace_id"`
	Available     bool              `json:"available"`
	Message       string            `json:"message"`
	Handled       *bool             `json:"handled"`
	Route         string            `json:"route"`
	Host          string            `json:"host"`
	Cause         map[string]string `json:"cause"`
	Backtrace     []Frame           `json:"backtrace"`
	OmittedFrames int               `json:"omitted_frames"`
}

type ErrorOperation struct {
	Operation string `json:"operation"`
	Count     int64  `json:"count"`
}

type ErrorResponse struct {
	Environment Environment      `json:"environment"`
	Error       ErrorDetail      `json:"error"`
	Hours       int              `json:"hours"`
	Bucket      string           `json:"bucket"`
	WindowStart string           `json:"window_start"`
	Operations  []ErrorOperation `json:"operations"`
	Samples     []ErrorSample    `json:"samples"`
	Sample      *ErrorOccurrence `json:"sample"`
}

// TraceSummary is one captured trace. CaptureReason is slow, error, baseline
// or match, or null when its rule kept every request.
type TraceSummary struct {
	ID            int64   `json:"id"`
	EnvironmentID int64   `json:"environment_id"`
	RootName      string  `json:"root_name"`
	StartedAt     string  `json:"started_at"`
	DurationMs    float64 `json:"duration_ms"`
	SpanCount     int64   `json:"span_count"`
	Rule          string  `json:"rule"`
	CaptureReason string  `json:"capture_reason"`
}

type TracesResponse struct {
	Environment Environment    `json:"environment"`
	Traces      []TraceSummary `json:"traces"`
	Pagination  Pagination     `json:"pagination"`
}

// Span is one span in tree order. Count is set when repeated siblings were
// collapsed into it, with their total duration.
type Span struct {
	Depth      int     `json:"depth"`
	Name       string  `json:"name"`
	Label      string  `json:"label"`
	Kind       string  `json:"kind"`
	OffsetMs   float64 `json:"offset_ms"`
	DurationMs float64 `json:"duration_ms"`
	Source     string  `json:"source"`
	Count      int     `json:"count"`
}

type TraceResponse struct {
	Trace     TraceSummary `json:"trace"`
	Available bool         `json:"available"`
	Message   string       `json:"message"`
	Collapsed bool         `json:"collapsed"`
	Truncated bool         `json:"truncated"`
	Spans     []Span       `json:"spans"`
}

// TextNote is any part of a response that says what it means in Text, such
// as how long until an active trace rule fills.
type TextNote struct {
	Text string `json:"text"`
}

// String is the note's text, or nothing when there is no note.
func (note *TextNote) String() string {
	if note == nil {
		return ""
	}
	return note.Text
}

type TraceRule struct {
	ID                 int64     `json:"id"`
	EnvironmentID      int64     `json:"environment_id"`
	Name               string    `json:"name"`
	Capture            string    `json:"capture"`
	Keeps              string    `json:"keeps"`
	FilterDescriptions []string  `json:"filter_descriptions"`
	RequestedCount     int64     `json:"requested_count"`
	CapturedCount      int64     `json:"captured_count"`
	BaselineCount      int64     `json:"baseline_count"`
	Status             string    `json:"status"`
	Reason             string    `json:"reason"`
	StartedBy          string    `json:"started_by"`
	StartedAt          string    `json:"started_at"`
	ExpiresAt          string    `json:"expires_at"`
	Estimate           *TextNote `json:"estimate"`
	// Result is started or already_active, from create.
	Result string `json:"result"`
}

// TraceRuleDetail is one rule with what its traces say. Extend and stop
// return only the TraceRule part to a token without traces:read.
type TraceRuleDetail struct {
	TraceRule
	Analysis *struct {
		Summary *struct {
			Headline string `json:"headline"`
		} `json:"summary"`
	} `json:"analysis"`
	Health   *TextNote      `json:"health"`
	FixCheck *TextNote      `json:"fix_check"`
	Traces   []TraceSummary `json:"traces"`
}

type TraceRulesResponse struct {
	Environment Environment `json:"environment"`
	TraceRules  []TraceRule `json:"trace_rules"`
}

// TracePick is an operation a dry run would start tracing, or why it can't.
type TracePick struct {
	Namespace     string    `json:"namespace"`
	Target        string    `json:"target"`
	Reason        string    `json:"reason"`
	Keeps         string    `json:"keeps"`
	Estimate      *TextNote `json:"estimate"`
	Error         string    `json:"error"`
	AlreadyActive *int64    `json:"already_active"`
}

// TraceSuggestion is what to trace instead when nothing qualified.
type TraceSuggestion struct {
	Message string `json:"message"`
}

// StartTracingResponse is POST environments/:id/trace_rules, started or a
// dry run.
type StartTracingResponse struct {
	Environment Environment      `json:"environment"`
	TraceRules  []TraceRule      `json:"trace_rules"`
	Errors      []string         `json:"errors"`
	Message     string           `json:"message"`
	Suggestion  *TraceSuggestion `json:"suggestion"`
	DryRun      bool             `json:"dry_run"`
	WouldStart  []TracePick      `json:"would_start"`
}

// Alert is one alert, shaped like an incident in a webhook body. Which of
// the optional parts are present depends on its kind.
type Alert struct {
	ID         int64   `json:"id"`
	Kind       string  `json:"kind"`
	Severity   string  `json:"severity"`
	State      string  `json:"state"`
	Namespace  string  `json:"namespace"`
	Service    string  `json:"service"`
	Target     string  `json:"target"`
	Operation  string  `json:"operation"`
	StartedAt  string  `json:"started_at"`
	ResolvedAt *string `json:"resolved_at"`
	// SloTarget, BurnRate and FailureRate are set on burn alerts; the rates
	// are keyed by window, such as 1h and 5m, null when a window had none.
	SloTarget   *float64            `json:"slo_target"`
	BurnRate    map[string]*float64 `json:"burn_rate"`
	FailureRate map[string]*float64 `json:"failure_rate"`
	// PriorCount and WindowMinutes are set on silence alerts.
	PriorCount    *int64  `json:"prior_count"`
	WindowMinutes int64   `json:"window_minutes"`
	Change        *Change `json:"change"`
	SuspectChange *Change `json:"suspect_change"`
	Error         *struct {
		ID         int64  `json:"id"`
		ErrorClass string `json:"error_class"`
		Message    string `json:"message"`
		Location   string `json:"location"`
	} `json:"error"`
	URL string `json:"url"`
}

type AlertsResponse struct {
	Environment Environment `json:"environment"`
	Alerts      []Alert     `json:"alerts"`
	Pagination  Pagination  `json:"pagination"`
}

// AlertLevel is a level's name, null for an older target that isn't one,
// and its target percentage.
type AlertLevel struct {
	Level     *string  `json:"level"`
	SloTarget *float64 `json:"slo_target"`
}

// AlertOverride is one operation's own level (null: the environment's) or
// mute (MutedUntil null: until someone unmutes it).
type AlertOverride struct {
	Namespace string  `json:"namespace"`
	Service   *string `json:"service"`
	Target    string  `json:"target"`
	Operation string  `json:"operation"`
	AlertLevel
	Muted      bool    `json:"muted"`
	MutedUntil *string `json:"muted_until"`
}

type AlertPolicy struct {
	Environment Environment `json:"environment"`
	Enabled     bool        `json:"enabled"`
	AlertLevel
	DeployRegressions bool            `json:"deploy_regressions"`
	Overrides         []AlertOverride `json:"overrides"`
}

// AlertOverrideResponse is the operation after an override was set or
// removed; Override is null when it follows the environment again.
type AlertOverrideResponse struct {
	Environment      Environment    `json:"environment"`
	Operation        string         `json:"operation"`
	EnvironmentLevel AlertLevel     `json:"environment_level"`
	Override         *AlertOverride `json:"override"`
}
