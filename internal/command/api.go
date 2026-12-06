package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
)

// maxInput caps a request body or field read from a file or stdin.
const maxInput = 10 << 20

func newAPICommand(options *rootOptions) *cobra.Command {
	var method, input string
	var headers []string
	var fieldArgs []fieldArgument
	var paginate bool
	command := &cobra.Command{
		Use:   "api <path>",
		Short: "Make an authenticated request to Flare's REST API",
		Long: "Calls any Flare API endpoint with your token, like `gh api`, and prints the response body (pretty-printed " +
			"when it's JSON). The path may leave out /api/v1: `organizations` and `/api/v1/organizations` are the same. " +
			"It must be on the Flare server you use (--api-url or FLARE_API_URL); URLs to other hosts are refused.\n\n" +
			"-f key=value adds a string field. -F key=value adds a typed one: true, false, null and numbers become JSON " +
			"values, @file reads the value from a file and @- from stdin. A key ending in [] collects its values into an " +
			"array in the order given. Repeated query fields keep all values in flag order. For a repeated scalar key in a JSON body, the last flag wins. " +
			"Fields go in the query string for GET and DELETE and in a JSON body otherwise; with --input the body " +
			"is that file (or - for stdin) and fields go in the query string. Put values containing # or & in fields " +
			"rather than in the path.\n\n" +
			"The method is GET, or POST when there are fields or --input, unless -X says otherwise: add -X GET to send fields as a query. A response that " +
			"isn't 2xx prints its body on stderr and exits 1. --paginate follows pagination.next and prints each page.",
		Example: "  flare-cli api organizations\n" +
			"  flare-cli api 'environments?project_id=12' --paginate\n" +
			"  flare-cli api -X GET overviews -f environment_ids=7,8 -F hours=168\n" +
			"  flare-cli api -X GET environments/7/errors -f operation=UsersController#show\n" +
			"  flare-cli api environments/7/trace_rules -F dry_run=true -f capture=errors",
		Args: func(command *cobra.Command, args []string) error {
			if len(args) != 1 {
				return fmt.Errorf("give one path, e.g. `%s organizations`", command.CommandPath())
			}
			return nil
		},
		RunE: func(command *cobra.Command, args []string) error {
			settings, err := options.config()
			if err != nil {
				return err
			}
			endpoint, query, err := apiPath(settings.APIURL, args[0])
			if err != nil {
				return err
			}
			fields, err := parseFields(fieldArgs, options.input, input == "-")
			if err != nil {
				return err
			}
			header, err := parseHeaders(headers)
			if err != nil {
				return err
			}
			if method == "" {
				method = http.MethodGet
				if len(fields) > 0 || input != "" {
					method = http.MethodPost
				}
			}
			method = strings.ToUpper(method)
			if paginate && method != http.MethodGet {
				return errors.New("--paginate works only with GET")
			}

			var body []byte
			switch {
			case input != "":
				if body, err = readInput(input, options.input); err != nil {
					return err
				}
				addQueryFields(query, fields)
			case method == http.MethodGet || method == http.MethodDelete:
				addQueryFields(query, fields)
			case len(fields) > 0:
				if body, err = json.Marshal(bodyFields(fields)); err != nil {
					return err
				}
			}

			client, err := options.clientFor(settings)
			if err != nil {
				return err
			}
			call := apiCall{client: client, method: method, path: endpoint, query: query, body: body, header: header}
			return call.run(command, options, paginate)
		},
	}
	command.Flags().StringVarP(&method, "method", "X", "", "HTTP method (default GET, or POST with fields or --input)")
	command.Flags().VarP(fieldFlag{args: &fieldArgs, name: "-f"}, "raw-field", "f", "add a string field key=value (repeatable)")
	command.Flags().VarP(fieldFlag{args: &fieldArgs, name: "-F"}, "field", "F", "add a typed field key=value: true, false, null, numbers, @file or @- (repeatable)")
	command.Flags().StringArrayVarP(&headers, "header", "H", nil, "add a request header \"Name: value\" (repeatable)")
	command.Flags().StringVar(&input, "input", "", "send this file as the JSON request body (- for stdin)")
	command.Flags().BoolVar(&paginate, "paginate", false, "follow pagination.next and print every page (GET only)")
	return command
}

type apiCall struct {
	client *api.Client
	method string
	path   string
	query  url.Values
	body   []byte
	header http.Header
}

// run sends the request, and with paginate every following page, printing
// each body. A non-2xx response's body goes to stderr and fails the command.
func (call apiCall) run(command *cobra.Command, options *rootOptions, paginate bool) error {
	seen := map[string]bool{call.query.Get("cursor"): true}
	for {
		var body io.Reader
		if call.body != nil {
			body = bytes.NewReader(call.body)
		}
		response, err := call.client.Send(command.Context(), call.method, call.path, call.query, body, call.header)
		if err != nil {
			return err
		}
		if !response.OK() {
			failed := fmt.Errorf("HTTP %d: %w", response.Status, call.client.Error(response))
			return errors.Join(failed, writeBody(options.errors, response.Body))
		}
		if err := writeBody(options.output, response.Body); err != nil {
			return err
		}
		if !paginate {
			return nil
		}
		next := nextCursor(response.Body)
		if next == "" {
			return nil
		}
		if err := advanceCatalogCursor(call.query, next, seen); err != nil {
			return err
		}
	}
}

// writeBody prints JSON pretty and anything else as it is, ending in a
// newline.
func writeBody(writer io.Writer, body []byte) error {
	switch {
	case len(bytes.TrimSpace(body)) == 0:
		return nil
	case json.Valid(body):
		return writeRawJSON(writer, body)
	}
	_, err := fmt.Fprintln(writer, strings.TrimRight(string(body), "\n"))
	return err
}

func nextCursor(body []byte) string {
	var page struct {
		Pagination api.Pagination `json:"pagination"`
	}
	if json.Unmarshal(body, &page) != nil || page.Pagination.Next == nil {
		return ""
	}
	return *page.Pagination.Next
}

// apiPath turns the path argument into an API path and its query. A path
// without /api/ gets /api/v1 in front; an absolute URL must point at the
// configured server, so the token never goes anywhere else.
func apiPath(baseURL, raw string) (string, url.Values, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", nil, fmt.Errorf("invalid path %q: %w", raw, err)
	}
	if parsed.Scheme != "" || parsed.Host != "" {
		base, err := url.Parse(baseURL)
		if err != nil {
			return "", nil, err
		}
		if !strings.EqualFold(parsed.Scheme, base.Scheme) || !strings.EqualFold(parsed.Host, base.Host) {
			return "", nil, fmt.Errorf("api only calls %s; give a path such as /organizations", baseURL)
		}
	}
	if parsed.Fragment != "" || strings.HasSuffix(raw, "#") {
		return "", nil, errors.New("the path has a #; pass values containing # as fields, e.g. -f target=UsersController#show")
	}
	endpoint := path.Clean("/" + parsed.EscapedPath())
	if endpoint != "/api" && !strings.HasPrefix(endpoint, "/api/") {
		endpoint = "/api/v1" + strings.TrimSuffix(endpoint, "/")
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "", nil, fmt.Errorf("invalid query in %q: %w", raw, err)
	}
	return endpoint, query, nil
}

type field struct {
	key   string
	value any
}

type fieldArgument struct {
	flag  string
	value string
}

// Both field flags append to the same slice so mixed -f and -F values keep
// their order in the request.
type fieldFlag struct {
	args *[]fieldArgument
	name string
}

func (flag fieldFlag) Set(value string) error {
	*flag.args = append(*flag.args, fieldArgument{flag.name, value})
	return nil
}

func (fieldFlag) String() string { return "" }
func (fieldFlag) Type() string   { return "stringArray" }

// parseFields reads -f fields as strings and -F fields as typed values.
// stdinUsed is true when --input already takes stdin.
func parseFields(arguments []fieldArgument, stdin io.Reader, stdinUsed bool) ([]field, error) {
	fields := make([]field, 0, len(arguments))
	for _, argument := range arguments {
		key, value, err := splitField(argument.flag, argument.value)
		if err != nil {
			return nil, err
		}
		var parsed any = value
		if argument.flag == "-F" {
			parsed, err = typedValue(value, stdin, &stdinUsed)
			if err != nil {
				return nil, fmt.Errorf("field %s: %w", key, err)
			}
		}
		fields = append(fields, field{key, parsed})
	}
	return fields, nil
}

func splitField(flag, raw string) (string, string, error) {
	key, value, found := strings.Cut(raw, "=")
	if !found || key == "" {
		return "", "", fmt.Errorf("%s takes key=value, got %q", flag, raw)
	}
	return key, value, nil
}

func typedValue(value string, stdin io.Reader, stdinUsed *bool) (any, error) {
	switch {
	case value == "true":
		return true, nil
	case value == "false":
		return false, nil
	case value == "null":
		return nil, nil
	case value == "@-":
		if *stdinUsed {
			return nil, errors.New("stdin can be read only once")
		}
		*stdinUsed = true
		data, err := readLimited(stdin, "stdin")
		return string(data), err
	case strings.HasPrefix(value, "@"):
		data, err := readFile(value[1:])
		return string(data), err
	case looksNumeric(value):
		return json.Number(value), nil
	}
	return value, nil
}

// looksNumeric is a JSON number: digits with an optional sign, fraction and
// exponent, and nothing like 0x1p3, Inf or a leading +.
func looksNumeric(value string) bool {
	if value == "" || !strings.ContainsAny(value[:1], "-0123456789") {
		return false
	}
	var number json.Number
	return json.Unmarshal([]byte(value), &number) == nil
}

// queryValue is how a field reads in a query string.
func queryValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	}
	return fmt.Sprint(value)
}

func addQueryFields(query url.Values, fields []field) {
	for _, field := range fields {
		query.Add(field.key, queryValue(field.value))
	}
}

// bodyFields is the JSON body: each field by key, with key[] fields
// collected into an array under key.
func bodyFields(fields []field) map[string]any {
	body := make(map[string]any, len(fields))
	for _, field := range fields {
		if key, isArray := strings.CutSuffix(field.key, "[]"); isArray {
			list, _ := body[key].([]any)
			body[key] = append(list, field.value)
			continue
		}
		body[field.key] = field.value
	}
	return body
}

func parseHeaders(headers []string) (http.Header, error) {
	header := http.Header{}
	for _, raw := range headers {
		name, value, found := strings.Cut(raw, ":")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return nil, fmt.Errorf("-H takes \"Name: value\", got %q", raw)
		}
		header.Add(name, strings.TrimSpace(value))
	}
	return header, nil
}

func readInput(name string, stdin io.Reader) ([]byte, error) {
	if name == "-" {
		return readLimited(stdin, "stdin")
	}
	return readFile(name)
}

func readFile(name string) ([]byte, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readLimited(file, name)
}

func readLimited(reader io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxInput+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > maxInput {
		return nil, fmt.Errorf("%s is larger than %d MB", name, maxInput>>20)
	}
	return data, nil
}
