package command

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/agent"
	"github.com/verygoodsoftwarellc/flare-cli/internal/config"
)

const defaultIngestURL = "https://ingest.flare.am"

// The agent's settings. Each flag falls back to an environment variable, so
// `agent install` can hand them to the service in its env file.
type agentOptions struct {
	project, environment, hostname, root string
	disks                                []string
}

func (options *agentOptions) bindDestination(command *cobra.Command) {
	command.Flags().StringVar(&options.project, "project", os.Getenv("FLARE_PROJECT"), "project key your app reports as, like shop (FLARE_PROJECT)")
	command.Flags().StringVar(&options.environment, "environment", envOr("FLARE_ENVIRONMENT", "production"), "environment key your app reports as (FLARE_ENVIRONMENT)")
}

func (options *agentOptions) bindHost(command *cobra.Command, root bool) {
	command.Flags().StringVar(&options.hostname, "hostname", os.Getenv("FLARE_HOSTNAME"), "what this host is called in Flare (FLARE_HOSTNAME, default the system's)")
	command.Flags().StringSliceVar(&options.disks, "disk", splitList(envOr("FLARE_DISKS", "/")), "disk paths to report, comma-separated or repeated (FLARE_DISKS)")
	options.root = "/"
	if root {
		command.Flags().StringVar(&options.root, "root", envOr("FLARE_HOST_ROOT", "/"), "where the host's / is mounted, when running in a container (FLARE_HOST_ROOT)")
	}
}

func (options *agentOptions) sampler() *agent.Sampler {
	return &agent.Sampler{Reader: agent.NewReader(options.root, options.disks), Hostname: agent.Hostname(options.hostname, options.root)}
}

func newAgentCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{
		Use:   "agent",
		Short: "Send this host's CPU, memory, swap and disk use to Flare",
		Long: "Reports what a Linux server or container is using once a minute, the way the flare gem does from inside a Ruby " +
			"app, for boxes without one: a database server, a whole Kamal host. It uses your app's FLARE_KEY (and FLARE_URL, not " +
			"--api-url), and --project and --environment should match what the app reports as so the host shows up beside it. " +
			"Under a container's CPU or memory limit the numbers are against that limit.",
	}

	var run agentOptions
	runCommand := &cobra.Command{
		Use:     "run",
		Short:   "Send metrics every minute until stopped",
		Example: "  FLARE_KEY=... flare-cli agent run --project shop",
		RunE: func(command *cobra.Command, _ []string) error {
			destination, err := run.destination(os.Getenv("FLARE_KEY"))
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			(&agent.Agent{Destination: destination, Sampler: run.sampler(), Interval: time.Minute, Log: options.errors, HTTP: agent.NewHTTPClient()}).Run(ctx)
			return nil
		},
	}
	run.bindDestination(runCommand)
	run.bindHost(runCommand, true)

	var check agentOptions
	checkCommand := &cobra.Command{
		Use:   "check",
		Short: "Print what this host would send, without sending it",
		RunE: func(command *cobra.Command, _ []string) error {
			sampler := check.sampler()
			sampler.Sample(time.Now())
			time.Sleep(time.Second)
			metrics := sampler.Sample(time.Now())
			if len(metrics) == 0 {
				return errors.New("nothing readable here: the agent reads Linux's /proc and /sys")
			}
			if options.json {
				return json.NewEncoder(options.output).Encode(metrics)
			}
			fmt.Fprintf(options.output, "%s would send:\n\n", sampler.Hostname)
			rows := make([][]string, 0, len(metrics))
			for _, metric := range metrics {
				rows = append(rows, []string{metric.Target, metric.Operation, agentValue(metric)})
			}
			return writeTable(options.output, []string{"RESOURCE", "MEASURE", "VALUE"}, rows)
		},
	}
	check.bindHost(checkCommand, true)

	var install agentOptions
	var dryRun bool
	installCommand := &cobra.Command{
		Use:   "install",
		Short: "Run the agent as a systemd service on this host",
		Long: "Writes /etc/flare/agent.env (owner-only, with FLARE_KEY and these settings) and " +
			"/etc/systemd/system/flare-agent.service, then starts flare-agent. Needs root. The key comes from FLARE_KEY or a " +
			"pipe, so it stays out of your shell history. Run it again to change settings.",
		Example: "  printf %s \"$FLARE_KEY\" | sudo flare-cli agent install --project shop --disk /,/data",
		RunE: func(command *cobra.Command, _ []string) error {
			installer := agent.NewInstaller()
			values := install.envValues()
			binary, err := os.Executable()
			if err != nil {
				return err
			}
			if dryRun {
				if _, err := install.destination("dry-run"); err != nil {
					return err
				}
				values["FLARE_KEY"] = "<your key>"
				fmt.Fprintf(options.output, "# %s (mode 0600)\n%s\n# %s\n%s", installer.EnvPath, installer.EnvFile(values), installer.UnitPath, installer.Unit(binary))
				return nil
			}
			if err := requireSystemdRoot(); err != nil {
				return err
			}
			// Piped in, never typed: a typed key would echo into scrollback.
			key := strings.TrimSpace(os.Getenv("FLARE_KEY"))
			if key == "" && !isTerminal(options.input) {
				line, _ := bufio.NewReader(options.input).ReadString('\n')
				key = strings.TrimSpace(line)
			}
			if _, err := install.destination(key); err != nil {
				return err
			}
			values["FLARE_KEY"] = key
			if err := installer.Install(command.Context(), binary, values); err != nil {
				return err
			}
			fmt.Fprintf(options.output, "flare-agent is running and reports %s to %s / %s once a minute.\n", agent.Hostname(install.hostname, "/"), install.project, install.environment)
			fmt.Fprintln(options.output, "Logs: journalctl -u flare-agent -f")
			return nil
		},
	}
	install.bindDestination(installCommand)
	install.bindHost(installCommand, false)
	installCommand.Flags().BoolVar(&dryRun, "dry-run", false, "print the files instead of writing them")

	uninstallCommand := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the flare-agent service and remove its files",
		RunE: func(command *cobra.Command, _ []string) error {
			if err := requireSystemdRoot(); err != nil {
				return err
			}
			if err := agent.NewInstaller().Uninstall(command.Context()); err != nil {
				return err
			}
			fmt.Fprintln(options.output, "flare-agent is stopped and removed.")
			return nil
		},
	}

	parent.AddCommand(runCommand, checkCommand, installCommand, uninstallCommand)
	return parent
}

// destination checks what sending needs: a key, a project, and a URL the
// key may go to.
func (options *agentOptions) destination(key string) (agent.Destination, error) {
	if strings.TrimSpace(key) == "" {
		return agent.Destination{}, errors.New("FLARE_KEY is not set: use the same key as your app's flare gem")
	}
	if strings.TrimSpace(options.project) == "" {
		return agent.Destination{}, errors.New("--project (or FLARE_PROJECT) is required: the project key your app reports as")
	}
	url := envOr("FLARE_URL", defaultIngestURL)
	if err := config.ValidateURL(url); err != nil {
		return agent.Destination{}, fmt.Errorf("FLARE_URL %q: %v", url, err)
	}
	return agent.Destination{URL: url, Key: strings.TrimSpace(key), Project: options.project, Environment: options.environment}, nil
}

// What `agent run` reads back from the service's env file.
func (options *agentOptions) envValues() map[string]string {
	return map[string]string{
		"FLARE_PROJECT": options.project, "FLARE_ENVIRONMENT": options.environment, "FLARE_HOSTNAME": options.hostname,
		"FLARE_DISKS": strings.Join(options.disks, ","), "FLARE_URL": os.Getenv("FLARE_URL"),
	}
}

func isTerminal(input any) bool {
	file, ok := input.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func requireSystemdRoot() error {
	if runtime.GOOS != "linux" {
		return errors.New("this manages a systemd service, so it runs on Linux; use `agent run` elsewhere")
	}
	if os.Geteuid() != 0 {
		return errors.New("this writes to /etc and manages a service, so it needs root: run it with sudo")
	}
	return nil
}

func agentValue(metric agent.Metric) string {
	switch metric.Operation {
	case "used_pct", "throttled_pct":
		return fmt.Sprintf("%.1f%%", float64(metric.SumMS)/100)
	case "millicores":
		return fmt.Sprintf("%.2f cores", float64(metric.SumMS)/1000)
	case "total_bytes":
		if metric.SumMS >= 1<<30 {
			return fmt.Sprintf("%.1f GB", float64(metric.SumMS)/(1<<30))
		}
		return fmt.Sprintf("%d MB", metric.SumMS>>20)
	}
	return fmt.Sprint(metric.SumMS)
}

func splitList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
