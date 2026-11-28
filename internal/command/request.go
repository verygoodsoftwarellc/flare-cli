package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// request is one call to the API.
type request struct {
	method string
	path   string
	query  url.Values
	body   any
}

func get(path string, query url.Values) request {
	return request{method: http.MethodGet, path: path, query: query}
}

// show makes the request and, with --json, prints the response body as the
// API sent it, pretty-printed, so no field is lost. Otherwise it decodes the
// body into T and renders it for people.
func show[T any](ctx context.Context, options *rootOptions, call request, render func(T) error) error {
	client, err := options.client()
	if err != nil {
		return err
	}
	body, err := client.Do(ctx, call.method, call.path, call.query, call.body)
	if err != nil {
		return err
	}
	if options.json {
		return writeRawJSON(options.output, body)
	}
	var response T
	if err := json.Unmarshal(body, &response); err != nil {
		return fmt.Errorf("decode Flare response: %w", err)
	}
	return render(response)
}

// writeRawJSON pretty-prints a JSON body without decoding it, keeping every
// field and number exactly as sent.
func writeRawJSON(writer io.Writer, body []byte) error {
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, bytes.TrimSpace(body), "", "  "); err != nil {
		return fmt.Errorf("decode Flare response: %w", err)
	}
	pretty.WriteByte('\n')
	_, err := writer.Write(pretty.Bytes())
	return err
}

// writeFields prints label/value pairs as an aligned block, skipping empty
// values. Values are made printable like table cells.
func writeFields(writer io.Writer, fields [][2]string) error {
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	for _, field := range fields {
		if field[1] == "" {
			continue
		}
		fmt.Fprintf(table, "%s:\t%s\n", field[0], printable(field[1]))
	}
	return table.Flush()
}

// environmentPath is an endpoint under one environment.
func environmentPath(environmentID int64, endpoint string) string {
	return "/api/v1/environments/" + strconv.FormatInt(environmentID, 10) + endpoint
}

// recordPath is a record found by its own id, such as /api/v1/errors/12.
func recordPath(collection string, id int64, endpoint string) string {
	return "/api/v1/" + collection + "/" + strconv.FormatInt(id, 10) + endpoint
}

// idArgument parses the one positional id a view command takes.
func idArgument(name string) cobra.PositionalArgs {
	return func(command *cobra.Command, args []string) error {
		if len(args) != 1 {
			return fmt.Errorf("give one %s id, e.g. `%s 123`", name, command.CommandPath())
		}
		if id, err := strconv.ParseInt(args[0], 10, 64); err != nil || id <= 0 {
			return fmt.Errorf("%s id must be a positive whole number, got %q", name, args[0])
		}
		return nil
	}
}

func parseID(args []string) int64 {
	id, _ := strconv.ParseInt(args[0], 10, 64)
	return id
}

func requireEnvironment(environmentID int64) error {
	if environmentID <= 0 {
		return errors.New("environment is required")
	}
	return nil
}

func oneOf(name, value string, allowed []string) error {
	if !slices.Contains(allowed, value) {
		return fmt.Errorf("%s must be one of %s", name, strings.Join(allowed, ", "))
	}
	return nil
}

func validHours(hours int) error {
	if !slices.Contains(allowedHours, hours) {
		return fmt.Errorf("hours must be one of %s", joinInts(allowedHours))
	}
	return nil
}

func validLimit(limit, maximum int) error {
	if limit < 1 || limit > maximum {
		return fmt.Errorf("limit must be between 1 and %d", maximum)
	}
	return nil
}

func maxLength(name, value string) error {
	if utf8.RuneCountInString(value) > maxFilterLength {
		return fmt.Errorf("%s accepts at most %d characters", name, maxFilterLength)
	}
	return nil
}

// pageFlags are the cursor and limit every newest-first list takes.
type pageFlags struct {
	limit  int
	cursor string
}

func (page *pageFlags) bind(command *cobra.Command, noun string) {
	command.Flags().IntVar(&page.limit, "limit", defaultListLimit, fmt.Sprintf("%s per page (1-%d)", noun, maxListLimit))
	command.Flags().StringVar(&page.cursor, "cursor", "", "next page, from a previous run with the same flags (pagination.next with --json)")
}

func (page pageFlags) apply(query url.Values) {
	query.Set("limit", strconv.Itoa(page.limit))
	if page.cursor != "" {
		query.Set("cursor", page.cursor)
	}
}

// nextPageHint says how to get the next page, on stderr so tables stay clean.
// Flare's cursors are URL-safe tokens; one with anything else in it is
// never echoed, so a bad server can't put control codes on the terminal or
// shell syntax in a command people copy.
func nextPageHint(options *rootOptions, noun string, next *string) {
	if next == nil || *next == "" {
		return
	}
	if strings.Trim(*next, cursorCharacters) != "" {
		fmt.Fprintf(options.errors, "More %s: the next cursor has unexpected characters; see pagination.next with --json\n", noun)
		return
	}
	fmt.Fprintf(options.errors, "More %s: run the same command with --cursor %s\n", noun, *next)
}

// cursorCharacters are what base64url and URL-safe tokens use.
const cursorCharacters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_=.~"

const (
	defaultListLimit = 50
	maxListLimit     = 100
)

// truncate shortens text to at most limit characters for a table cell.
func truncate(text string, limit int) string {
	runes := []rune(printable(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func optionalTime(value *string) string {
	if value == nil {
		return ""
	}
	return localTime(*value)
}

func formatInt(value *int64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(*value, 10)
}
