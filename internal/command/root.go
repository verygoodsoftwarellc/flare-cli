package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/api"
	"github.com/verygoodsoftwarellc/flare-cli/internal/auth"
	"github.com/verygoodsoftwarellc/flare-cli/internal/config"
	"github.com/verygoodsoftwarellc/flare-cli/internal/version"
)

type rootOptions struct {
	name    string
	apiURL  string
	json    bool
	verbose bool
	output  io.Writer
	errors  io.Writer
	input   io.Reader
}

func Execute(name string) error {
	return newRootCommand(name).Execute()
}

func newRootCommand(name string) *cobra.Command {
	return newRootCommandWith(&rootOptions{name: name, output: os.Stdout, errors: os.Stderr, input: os.Stdin})
}

// newRootCommandWith builds the command tree around options, whose flag
// fields the root's persistent flags then set. Everything the commands print
// goes through a terminalWriter, since most of it is text the server sent.
func newRootCommandWith(options *rootOptions) *cobra.Command {
	options.output = &terminalWriter{writer: options.output}
	options.errors = &terminalWriter{writer: options.errors}
	command := &cobra.Command{
		Use:           options.name,
		Short:         "Inspect application performance in Flare",
		Version:       version.Current(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	command.PersistentFlags().StringVar(&options.apiURL, "api-url", "", "Flare base URL (or FLARE_API_URL)")
	command.PersistentFlags().BoolVar(&options.json, "json", false, "print raw JSON")
	command.PersistentFlags().BoolVar(&options.verbose, "verbose", false, "print request metadata")
	command.AddCommand(
		newAuthCommand(options),
		newOrganizationCommand(options),
		newProjectCommand(options),
		newEnvironmentCommand(options),
		newMetricsCommand(options),
		newChangesCommand(options),
		newErrorsCommand(options),
		newTracesCommand(options),
		newTraceRulesCommand(options),
		newIntegrationsCommand(options),
		newAlertsCommand(options),
		newAPICommand(options),
		newAgentCommand(options),
	)
	command.InitDefaultCompletionCmd()
	rejectStrayArgs(command)
	return command
}

// rejectStrayArgs turns typos and leftover arguments under subcommands into
// errors. Cobra only checks them at the root: below it, `metrics oveview`
// prints help and exits 0, and `project list 123` ignores the 123. Cobra adds
// its help command later, which keeps that command's arguments working.
func rejectStrayArgs(parent *cobra.Command) {
	for _, command := range parent.Commands() {
		switch {
		case command.HasSubCommands():
			command.Args = unknownSubcommand
			command.SuggestionsMinimumDistance = 2 // cobra's default at the root
		case command.Args == nil:
			command.Args = cobra.NoArgs
		}
		if !command.Runnable() {
			command.RunE = func(command *cobra.Command, _ []string) error { return command.Help() }
		}
		rejectStrayArgs(command)
	}
}

// unknownSubcommand is cobra.NoArgs plus the closest subcommands, the way
// cobra suggests them for typos at the root.
func unknownSubcommand(command *cobra.Command, args []string) error {
	err := cobra.NoArgs(command, args)
	if err == nil {
		return nil
	}
	if suggestions := command.SuggestionsFor(args[0]); len(suggestions) > 0 {
		return fmt.Errorf("%w\n\nDid you mean this?\n\t%s\n", err, strings.Join(suggestions, "\n\t"))
	}
	return err
}

func (options *rootOptions) config() (*config.Config, error) {
	return config.Load(options.apiURL)
}

func (options *rootOptions) client() (*api.Client, error) {
	settings, err := options.config()
	if err != nil {
		return nil, err
	}
	return options.clientFor(settings)
}

// clientFor reads the token for settings' server from the credential store.
func (options *rootOptions) clientFor(settings *config.Config) (*api.Client, error) {
	token, err := settings.TokenValue()
	if err != nil {
		return nil, options.authenticationError(err)
	}
	return options.tokenClient(settings.APIURL, token), nil
}

// tokenClient is a client whose 401 and 403 errors say how to get a working
// token.
func (options *rootOptions) tokenClient(apiURL, token string) *api.Client {
	client := options.newClient(apiURL, token)
	login := options.loginCommand()
	if os.Getenv("FLARE_TOKEN") != "" {
		client.AuthHint = fmt.Sprintf("FLARE_TOKEN was rejected; replace it, or unset it and run %s.", login)
		client.ScopeHint = "Replace FLARE_TOKEN with a token that has this scope."
	} else {
		client.AuthHint = fmt.Sprintf("Run %s to sign in again.", login)
		client.ScopeHint = fmt.Sprintf("Run %s to get a new token, and tick this scope if it's offered as a box.", login)
	}
	return client
}

func (options *rootOptions) newClient(apiURL, token string) *api.Client {
	client := api.New(apiURL, token)
	client.Verbose = options.verbose
	client.ErrWriter = options.errors
	return client
}

func (options *rootOptions) authenticationError(err error) error {
	return fmt.Errorf("%w; run %s or set FLARE_TOKEN", err, options.loginCommand())
}

// loginCommand names the sign-in command to suggest. A one-off --api-url is
// mentioned in words rather than echoed, so there is nothing to shell-quote.
func (options *rootOptions) loginCommand() string {
	login := "`" + options.name + " auth login`"
	if options.apiURL != "" {
		login += " with the same --api-url"
	}
	return login
}

// warnIfFlareTokenSet follows login and logout, which change only stored
// credentials: FLARE_TOKEN keeps winning in TokenValue.
func (options *rootOptions) warnIfFlareTokenSet() {
	if os.Getenv("FLARE_TOKEN") != "" {
		fmt.Fprintln(options.errors, "warning: FLARE_TOKEN is set and still takes priority over stored credentials; commands keep using it until you unset it")
	}
}

func newAuthCommand(options *rootOptions) *cobra.Command {
	command := &cobra.Command{Use: "auth", Short: "Manage authentication"}
	var withToken bool
	login := &cobra.Command{
		Use:   "login",
		Short: "Authenticate in your browser",
		RunE: func(command *cobra.Command, _ []string) error {
			settings, err := options.config()
			if err != nil {
				return err
			}
			token, expires := "", ""
			if withToken {
				value, err := io.ReadAll(io.LimitReader(options.input, 1024))
				if err != nil {
					return fmt.Errorf("read token from stdin: %w", err)
				}
				token = strings.TrimSpace(string(value))
				if !strings.HasPrefix(token, "flare_pat_") {
					return errors.New("stdin did not contain a Flare personal access token")
				}
				if err := verifyAuthentication(command.Context(), options.newClient(settings.APIURL, token)); err != nil {
					return fmt.Errorf("token not saved: %w", err)
				}
			} else if token, expires, err = options.browserLogin(command.Context(), settings.APIURL); err != nil {
				return err
			}
			if err := options.storeToken(settings, token); err != nil {
				return err
			}
			options.warnIfFlareTokenSet()
			fmt.Fprintf(options.output, "Authenticated with %s%s\n", settings.APIURL, expires)
			return nil
		},
	}
	login.Flags().BoolVar(&withToken, "with-token", false, "read a personal access token from stdin")
	status := &cobra.Command{
		Use:   "status",
		Short: "Show authentication status",
		RunE: func(command *cobra.Command, _ []string) error {
			settings, err := options.config()
			if err != nil {
				return err
			}
			client, err := options.clientFor(settings)
			if err != nil {
				return err
			}
			if err := verifyAuthentication(command.Context(), client); err != nil {
				return err
			}
			fmt.Fprintf(options.output, "Authenticated with %s using %s\n", client.BaseURL, tokenSourceName(settings))
			return nil
		},
	}
	logout := &cobra.Command{
		Use:   "logout",
		Short: "Remove stored credentials",
		RunE: func(_ *cobra.Command, _ []string) error {
			settings, err := options.config()
			if err != nil {
				return err
			}
			storeSkipped, err := settings.DeleteToken()
			if err != nil {
				return err
			}
			if storeSkipped {
				fmt.Fprintln(options.errors, "warning: OS credential store unavailable; any token saved there was not removed")
			}
			options.warnIfFlareTokenSet()
			fmt.Fprintln(options.output, "Logged out")
			return nil
		},
	}
	command.AddCommand(login, status, logout)
	return command
}

// browserLogin signs in with PKCE through the browser and returns the new
// token and a note saying when it expires.
func (options *rootOptions) browserLogin(ctx context.Context, apiURL string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	result, err := auth.Login(ctx, apiURL, nil, options.errors)
	if err != nil {
		return "", "", err
	}
	return result.Token, expiryNote(result.ExpiresAt), nil
}

func tokenSourceName(settings *config.Config) string {
	switch settings.TokenSource() {
	case config.TokenFromEnvironment:
		return "FLARE_TOKEN"
	case config.TokenFromFile:
		path, _ := config.Path()
		return "the token in " + path
	}
	return "the token in the OS credential store"
}

func (options *rootOptions) storeToken(settings *config.Config, token string) error {
	fallback, err := settings.StoreToken(token)
	if err != nil {
		return err
	}
	if fallback {
		path, _ := config.Path()
		fmt.Fprintf(options.errors, "warning: OS credential store unavailable; token saved mode 0600 in %s\n", path)
	}
	return nil
}

// expiryNote says when a new token stops working, in local time, or nothing if
// the server didn't send a date.
func expiryNote(expiresAt string) string {
	expires, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return ""
	}
	return " (token expires " + expires.Local().Format(time.DateOnly) + ")"
}

func verifyAuthentication(ctx context.Context, client *api.Client) error {
	var response api.OrganizationsResponse
	err := client.Get(ctx, "/api/v1/organizations", url.Values{"limit": {"1"}}, &response)
	var apiError *api.APIError
	if errors.As(err, &apiError) && apiError.Status == http.StatusForbidden {
		return nil
	}
	return err
}

func newOrganizationCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{Use: "org", Short: "Work with organizations"}
	parent.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List accessible organizations",
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := options.client()
			if err != nil {
				return err
			}
			items, err := allPages(command.Context(), client, organizationsList, url.Values{"limit": {"100"}})
			if err != nil {
				return err
			}
			if options.json {
				return writeListJSON(options.output, organizationsList, items)
			}
			organizations, err := decodeItems[api.Organization](items)
			if err != nil {
				return err
			}
			return writeTable(options.output, []string{"ID", "NAME"}, organizationRows(organizations))
		},
	})
	return parent
}

func newProjectCommand(options *rootOptions) *cobra.Command {
	var organizationID int64
	parent := &cobra.Command{Use: "project", Short: "Work with projects"}
	list := &cobra.Command{
		Use:   "list",
		Short: "List accessible projects",
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := options.client()
			if err != nil {
				return err
			}
			query := url.Values{"limit": {"100"}}
			api.AddInt(query, "organization_id", organizationID)
			items, err := allPages(command.Context(), client, projectsList, query)
			if err != nil {
				return err
			}
			if options.json {
				return writeListJSON(options.output, projectsList, items)
			}
			projects, err := decodeItems[api.Project](items)
			if err != nil {
				return err
			}
			organizations, err := listParents[api.Organization](command.Context(), client, organizationsList)
			if err != nil {
				return err
			}
			return writeTable(options.output, []string{"ID", "NAME", "ORGANIZATION"}, projectRows(projects, organizations))
		},
	}
	list.Flags().Int64Var(&organizationID, "org", 0, "filter by organization ID")
	parent.AddCommand(list)
	return parent
}

func newEnvironmentCommand(options *rootOptions) *cobra.Command {
	var projectID int64
	parent := &cobra.Command{Use: "environment", Aliases: []string{"env"}, Short: "Work with environments"}
	list := &cobra.Command{
		Use:   "list",
		Short: "List accessible environments",
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := options.client()
			if err != nil {
				return err
			}
			query := url.Values{"limit": {"100"}}
			api.AddInt(query, "project_id", projectID)
			items, err := allPages(command.Context(), client, environmentsList, query)
			if err != nil {
				return err
			}
			if options.json {
				return writeListJSON(options.output, environmentsList, items)
			}
			environments, err := decodeItems[api.Environment](items)
			if err != nil {
				return err
			}
			projects, err := listParents[api.Project](command.Context(), client, projectsList)
			if err != nil {
				return err
			}
			// Organizations are named through projects, so without any there
			// is nothing to look up.
			var organizations []api.Organization
			if len(projects) > 0 {
				organizations, err = listParents[api.Organization](command.Context(), client, organizationsList)
				if err != nil {
					return err
				}
			}
			return writeTable(options.output, []string{"ID", "NAME", "PROJECT", "ORGANIZATION"}, environmentRows(environments, projects, organizations))
		},
	}
	list.Flags().Int64Var(&projectID, "project", 0, "filter by project ID")
	parent.AddCommand(list, newOverviewCommand(options, "overviews"))
	return parent
}

func writeTable(writer io.Writer, header []string, rows [][]string) error {
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, joinCells(header))
	for _, row := range rows {
		fmt.Fprintln(table, joinCells(row))
	}
	return table.Flush()
}

func joinCells(cells []string) string {
	printed := make([]string, len(cells))
	for index, cell := range cells {
		printed[index] = printable(cell)
	}
	return strings.Join(printed, "\t")
}

// printable keeps only visible characters and spaces, for a table cell or a
// key/value column, where a tab or newline in a name would shift the columns.
func printable(text string) string {
	return visible(text, false)
}

// TerminalSafe keeps visible characters, spaces, tabs and newlines. Escape
// sequences, other control characters, line separators and invisible
// formatting characters (such as text direction overrides) are dropped, so
// text the server sent can't change how the terminal shows what follows.
func TerminalSafe(text string) string {
	return visible(text, true)
}

func visible(text string, keepLayout bool) string {
	return strings.Map(func(char rune) rune {
		if unicode.IsGraphic(char) || keepLayout && (char == '\n' || char == '\t') {
			return char
		}
		return -1
	}, text)
}

// terminalWriter passes on what TerminalSafe keeps. A character split across
// writes is held until the rest of it arrives.
type terminalWriter struct {
	writer  io.Writer
	partial []byte
}

func (terminal *terminalWriter) Write(data []byte) (int, error) {
	text := append(terminal.partial, data...)
	complete := len(text)
	for start := len(text) - 1; start >= 0 && start >= len(text)-utf8.UTFMax; start-- {
		if utf8.RuneStart(text[start]) {
			if !utf8.FullRune(text[start:]) {
				complete = start
			}
			break
		}
	}
	safe := TerminalSafe(string(text[:complete]))
	terminal.partial = append([]byte(nil), text[complete:]...)
	if _, err := io.WriteString(terminal.writer, safe); err != nil {
		return 0, err
	}
	return len(data), nil
}

func organizationRows(organizations []api.Organization) [][]string {
	rows := make([][]string, 0, len(organizations))
	for _, organization := range organizations {
		rows = append(rows, []string{fmt.Sprint(organization.ID), organization.Name})
	}
	return rows
}

func projectRows(projects []api.Project, organizations []api.Organization) [][]string {
	organizationNames := make(map[int64]string, len(organizations))
	for _, organization := range organizations {
		organizationNames[organization.ID] = organization.Name
	}

	rows := make([][]string, 0, len(projects))
	for _, project := range projects {
		organizationName := nameOrID(organizationNames[project.OrganizationID], project.OrganizationID)
		rows = append(rows, []string{fmt.Sprint(project.ID), project.Name, organizationName})
	}
	return rows
}

func environmentRows(environments []api.Environment, projects []api.Project, organizations []api.Organization) [][]string {
	organizationNames := make(map[int64]string, len(organizations))
	for _, organization := range organizations {
		organizationNames[organization.ID] = organization.Name
	}
	projectsByID := make(map[int64]api.Project, len(projects))
	for _, project := range projects {
		projectsByID[project.ID] = project
	}

	rows := make([][]string, 0, len(environments))
	for _, environment := range environments {
		project, found := projectsByID[environment.ProjectID]
		projectName := nameOrID(project.Name, environment.ProjectID)
		organizationName := "-"
		if found {
			organizationName = nameOrID(organizationNames[project.OrganizationID], project.OrganizationID)
		}
		rows = append(rows, []string{fmt.Sprint(environment.ID), environment.Name, projectName, organizationName})
	}
	return rows
}

func nameOrID(name string, id int64) string {
	if name != "" {
		return name
	}
	return fmt.Sprint(id)
}

// A list is one of the catalogs people pick ids from, fetched whole: its
// endpoint and the key its items come under.
type list struct {
	path string
	key  string
}

var (
	organizationsList = list{"/api/v1/organizations", "organizations"}
	projectsList      = list{"/api/v1/projects", "projects"}
	environmentsList  = list{"/api/v1/environments", "environments"}
)

// allPages follows the list's pages and returns every item as sent.
func allPages(ctx context.Context, client *api.Client, catalog list, query url.Values) ([]json.RawMessage, error) {
	items := []json.RawMessage{}
	seen := map[string]bool{query.Get("cursor"): true}
	for {
		var page map[string]json.RawMessage
		if err := client.Get(ctx, catalog.path, query, &page); err != nil {
			return nil, err
		}
		var pageItems []json.RawMessage
		var pagination api.Pagination
		if err := decodePart(page, catalog.key, &pageItems); err != nil {
			return nil, err
		}
		if err := decodePart(page, "pagination", &pagination); err != nil {
			return nil, err
		}
		items = append(items, pageItems...)
		if pagination.Next == nil {
			return items, nil
		}
		if err := advanceCatalogCursor(query, *pagination.Next, seen); err != nil {
			return nil, err
		}
	}
}

// decodePart decodes one key of a response, when it's there.
func decodePart(response map[string]json.RawMessage, key string, value any) error {
	part, found := response[key]
	if !found {
		return nil
	}
	if err := json.Unmarshal(part, value); err != nil {
		return fmt.Errorf("decode Flare response: %w", err)
	}
	return nil
}

// listParents fetches the catalog a list's rows belong to, only to name each
// row's parent. The rows were readable, so a 403 here means the token lacks
// the parents' scope, and the table shows parent IDs instead of failing.
func listParents[T any](ctx context.Context, client *api.Client, catalog list) ([]T, error) {
	items, err := allPages(ctx, client, catalog, url.Values{"limit": {"100"}})
	var apiError *api.APIError
	if errors.As(err, &apiError) && apiError.Status == http.StatusForbidden {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeItems[T](items)
}

func decodeItems[T any](items []json.RawMessage) ([]T, error) {
	decoded := make([]T, len(items))
	for index, item := range items {
		if err := json.Unmarshal(item, &decoded[index]); err != nil {
			return nil, fmt.Errorf("decode Flare response: %w", err)
		}
	}
	return decoded, nil
}

// writeListJSON prints every page's items as one list, each item as sent,
// with the list's key first and an empty pagination after it.
func writeListJSON(writer io.Writer, catalog list, items []json.RawMessage) error {
	key, err := json.Marshal(catalog.key)
	if err != nil {
		return err
	}
	list, err := json.Marshal(items)
	if err != nil {
		return err
	}
	body := fmt.Sprintf(`{%s:%s,"pagination":{"next":null,"previous":null}}`, key, list)
	return writeRawJSON(writer, []byte(body))
}

func advanceCatalogCursor(query url.Values, next string, seen map[string]bool) error {
	if seen[next] {
		return errors.New("pagination cursor repeated")
	}
	seen[next] = true
	query.Set("cursor", next)
	return nil
}

// formatMilliseconds and formatSum match how the Flare web pages show an
// average and a total.
func formatMilliseconds(milliseconds float64) string {
	if milliseconds < 1_000 {
		return fmt.Sprintf("%.0fms", milliseconds)
	}
	return fmt.Sprintf("%.1fs", milliseconds/1_000)
}

func formatSum(milliseconds int64) string {
	switch {
	case milliseconds < 60_000:
		return formatMilliseconds(float64(milliseconds))
	case milliseconds < 3_600_000:
		return fmt.Sprintf("%.1fm", float64(milliseconds)/60_000)
	}
	return fmt.Sprintf("%.1fh", float64(milliseconds)/3_600_000)
}
