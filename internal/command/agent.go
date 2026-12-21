package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/verygoodsoftwarellc/flare-cli/internal/agent"
)

const defaultIngestURL = "https://ingest.flare.am"

type agentOptions struct {
	project, environment, hostname, root string
	disks                                []string
	interval                             time.Duration
}

// Flags fall back to the variables the flare gem reads, so one set of
// settings serves both.
func (options *agentOptions) bind(command *cobra.Command) {
	flags := command.Flags()
	flags.StringVar(&options.project, "project", os.Getenv("FLARE_PROJECT"), "project key the app reports as, like the gem's (FLARE_PROJECT)")
	flags.StringVar(&options.environment, "environment", envOr("FLARE_ENVIRONMENT", "production"), "environment key (FLARE_ENVIRONMENT)")
	flags.StringVar(&options.hostname, "hostname", os.Getenv("FLARE_HOSTNAME"), "what this host is called in Flare (FLARE_HOSTNAME, default the system's)")
	flags.StringVar(&options.root, "root", envOr("FLARE_HOST_ROOT", "/"), "where the host's / is mounted, for running in a container (FLARE_HOST_ROOT)")
	flags.StringSliceVar(&options.disks, "disk", []string{"/"}, "disk paths to report (repeat for more)")
	flags.DurationVar(&options.interval, "interval", time.Minute, "how often to send")
}

func (options *agentOptions) sampler() *agent.Sampler {
	start := time.Now()
	reader := agent.NewReader(options.root, options.disks, func() float64 { return float64(time.Since(start).Microseconds()) })
	return &agent.Sampler{Reader: reader, Hostname: options.host()}
}

// A container's own hostname is its id; with the host mounted at --root,
// the host's name is in its /etc/hostname.
func (options *agentOptions) host() string {
	if options.hostname != "" {
		return options.hostname
	}
	if options.root != "/" {
		if name, err := os.ReadFile(filepath.Join(options.root, "etc/hostname")); err == nil && strings.TrimSpace(string(name)) != "" {
			return strings.TrimSpace(string(name))
		}
	}
	name, _ := os.Hostname()
	return name
}

func newAgentCommand(options *rootOptions) *cobra.Command {
	parent := &cobra.Command{
		Use:   "agent",
		Short: "Send this host's CPU, memory, swap and disk use to Flare",
		Long: "Reports what a server or container is using once a minute, the way the flare gem does from inside a Ruby app, " +
			"for boxes without one: a database server, a whole Kamal host. It uses the same FLARE_KEY as the gem, and --project " +
			"and --environment should match what the app reports as, so the host shows up beside it. Under a container's CPU or " +
			"memory limit the numbers are against that limit.",
	}

	var run agentOptions
	runCommand := &cobra.Command{
		Use:   "run",
		Short: "Send metrics every minute until stopped",
		Example: "  FLARE_KEY=... flare-cli agent run --project shop\n" +
			"  docker run -e FLARE_KEY -e FLARE_PROJECT=shop -e FLARE_HOST_ROOT=/hostfs -v /:/hostfs:ro --pid host <image> agent run",
		RunE: func(command *cobra.Command, _ []string) error {
			destination, err := run.destination()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return (&agent.Agent{Destination: destination, Sampler: run.sampler(), Interval: run.interval,
				Log: options.errors, HTTP: &http.Client{Timeout: 10 * time.Second}}).Run(ctx)
		},
	}
	run.bind(runCommand)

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
			fmt.Fprintf(options.output, "%s would send:\n\n", sampler.Hostname)
			return writeAgentMetrics(options, metrics)
		},
	}
	check.bind(checkCommand)

	var install agentOptions
	var dryRun bool
	installCommand := &cobra.Command{
		Use:   "install",
		Short: "Run the agent as a systemd service on this host",
		Long: "Writes " + agent.EnvPath + " (owner-only, with FLARE_KEY) and " + agent.UnitPath + ", then enables and starts " +
			"flare-agent. Needs root. The key comes from FLARE_KEY, or it asks for it (or reads it from a pipe), so it stays out " +
			"of your shell history and sudo's environment rules.",
		Example: "  printf %s \"$FLARE_KEY\" | sudo flare-cli agent install --project shop",
		RunE: func(command *cobra.Command, _ []string) error {
			return runInstall(command.Context(), options, install, dryRun)
		},
	}
	install.bind(installCommand)
	installCommand.Flags().BoolVar(&dryRun, "dry-run", false, "print the files instead of writing them")

	parent.AddCommand(runCommand, checkCommand, installCommand)
	return parent
}

func (options *agentOptions) destination() (agent.Destination, error) {
	key := strings.TrimSpace(os.Getenv("FLARE_KEY"))
	if key == "" {
		return agent.Destination{}, errors.New("FLARE_KEY is not set: use the same key as your app's flare gem")
	}
	if strings.TrimSpace(options.project) == "" {
		return agent.Destination{}, errors.New("--project (or FLARE_PROJECT) is required: the project key your app reports as")
	}
	return agent.Destination{URL: envOr("FLARE_URL", defaultIngestURL), Key: key, Project: options.project, Environment: options.environment}, nil
}

func runInstall(ctx context.Context, options *rootOptions, install agentOptions, dryRun bool) error {
	if strings.TrimSpace(install.project) == "" {
		return errors.New("--project is required: the project key your app reports as")
	}
	key := strings.TrimSpace(os.Getenv("FLARE_KEY"))
	if key == "" && !dryRun {
		fmt.Fprint(options.errors, "Flare key (the FLARE_KEY your app uses): ")
		line, _ := bufio.NewReader(options.input).ReadString('\n')
		key = strings.TrimSpace(line)
	}
	if key == "" && !dryRun {
		return errors.New("no key: set FLARE_KEY or pipe it in, like printf %s \"$FLARE_KEY\" | sudo flare-cli agent install --project shop")
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		binary = resolved
	}
	values := map[string]string{
		"FLARE_KEY": key, "FLARE_PROJECT": install.project, "FLARE_ENVIRONMENT": install.environment,
		"FLARE_HOSTNAME": install.hostname, "FLARE_URL": os.Getenv("FLARE_URL"),
	}
	unit := agent.Unit(binary)
	if dryRun {
		values["FLARE_KEY"] = "<your key>"
		fmt.Fprintf(options.output, "# %s (mode 0600)\n%s\n# %s\n%s", agent.EnvPath, agent.EnvFile(values), agent.UnitPath, unit)
		return nil
	}
	if runtime.GOOS != "linux" {
		return errors.New("agent install sets up a systemd service, so it runs on Linux; use `agent run` elsewhere")
	}
	if os.Geteuid() != 0 {
		return errors.New("agent install writes to /etc and starts a service, so it needs root: run it with sudo")
	}
	if err := os.MkdirAll(filepath.Dir(agent.EnvPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(agent.EnvPath, []byte(agent.EnvFile(values)), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(agent.EnvPath, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(agent.UnitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "flare-agent"}} {
		if output, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
		}
	}
	fmt.Fprintf(options.output, "flare-agent is running and reports %s to %s / %s once a minute.\n", install.host(), install.project, install.environment)
	fmt.Fprintln(options.output, "Logs: journalctl -u flare-agent -f")
	return nil
}

func writeAgentMetrics(options *rootOptions, metrics []agent.Metric) error {
	table := tabwriter.NewWriter(options.output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "RESOURCE\tMEASURE\tVALUE")
	for _, metric := range metrics {
		fmt.Fprintf(table, "%s\t%s\t%s\n", metric.Target, metric.Operation, agentValue(metric))
	}
	return table.Flush()
}

func agentValue(metric agent.Metric) string {
	switch metric.Operation {
	case "used_pct", "throttled_pct":
		return fmt.Sprintf("%.1f%%", float64(metric.SumMS)/100)
	case "millicores":
		return fmt.Sprintf("%.2f cores", float64(metric.SumMS)/1000)
	default:
		return humanBytes(metric.SumMS)
	}
}

func humanBytes(bytes int64) string {
	const gib = 1 << 30
	if bytes >= gib {
		return fmt.Sprintf("%.1f GB", float64(bytes)/gib)
	}
	return fmt.Sprintf("%d MB", bytes>>20)
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
