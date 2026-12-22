# Flare CLI

Read application performance data from [Flare](https://flare.am) through its REST API.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/verygoodsoftwarellc/flare-cli/main/install.sh | sh
```

That installs the latest release for macOS or Linux into `/usr/local/bin`, using sudo if it needs to, and checks it against the release's `checksums.txt`. Run it again to upgrade. To pin a version or install somewhere else:

```sh
curl -fsSL https://raw.githubusercontent.com/verygoodsoftwarellc/flare-cli/main/install.sh | FLARE_CLI_VERSION=v0.6.0 FLARE_CLI_INSTALL_DIR=~/bin sh
```

Then check it works:

```sh
flare-cli --help
```

With Go, `go install github.com/verygoodsoftwarellc/flare-cli@latest` installs it into `$(go env GOPATH)/bin` instead. Releases also attach binaries for macOS, Linux and Windows (`flare-cli_<os>_<arch>.tar.gz`, with `checksums.txt`) to the [releases page](https://github.com/verygoodsoftwarellc/flare-cli/releases).

`flare-cli` is the standalone CLI for Flare's API. The Flare Ruby gem has separate, project-local commands for configuring and diagnosing a Rails application:

```sh
bundle exec flare setup
bundle exec flare doctor
bundle exec flare status
```

## Authenticate

```sh
flare-cli auth login
```

The CLI opens Flare in your browser (and prints the URL in case it can't), uses a loopback callback with PKCE, and stores the resulting personal access token in your operating system credential store. Tokens expire, and `auth login` prints the date; run it again to get a new one. If the credential store is unavailable, it warns before falling back to a mode-0600 config file.

For automation, set `FLARE_TOKEN`; it takes priority over a stored token, and `flare-cli auth status` says which one is in use. To use a self-hosted or development server, set `FLARE_API_URL`.
To import an existing token without placing it in shell history or process arguments, pipe it to `flare-cli auth login --with-token`, which checks it with Flare before saving it.

## Daily performance check

```sh
flare-cli org list
flare-cli project list --org 123
flare-cli environment list --project 456
flare-cli environment overviews --environment 789,790 --hours 24
flare-cli metrics overview --environment 789 --hours 24
flare-cli metrics namespace --environment 789 --namespace web --sort sum
flare-cli metrics namespace-overview --environment 789 --namespace job --hours 1
flare-cli metrics series --environment 789 --namespace job --target EventJob --hours 1
flare-cli metrics query --environment 789 --namespace web --target UsersController#index --group-by operation --sort count
```

The metrics commands mirror the Flare web pages. `overview` is the environment page (per-namespace stats, top operations, and the deploys in the window). `namespace-overview` is the namespace page: stats, a time series, and the top operations by sum and by count, each with its own series. `namespace` is the paginated operations table; when there are more rows it prints the `--cursor` to pass for the next page. For web and job it adds a `95% UNDER` column, the bucket edge 95% of measured requests finished within, and `--sort under_95` ranks by it. `series` is the operation page: stats and one row per bucket for one operation, selected with `--service`, `--target`, and `--operation` from the `selector` values in `namespace --json`.

`metrics query` is the generic form the others are presets of: filter on any of namespace, service, target, and operation, group by any subset of them with `--group-by`, rank with `--sort` and `--direction` (add `--min-count` for rate sorts; `slow` and `slo` add a `SLOW` or `FAILED OR SLOW` column, as they do in `overview`), and attach series with `--series --json`.

Series use minute buckets for 1h and 6h windows, hour buckets for 24h to 168h, and day buckets for 672h. In JSON every series is `{count, sum, error_count}` arrays aligned to the response's `buckets` list; per-bucket averages are `sum / count`. The `series` table lists the window's deploys after the buckets, newest first.

## Deploys, errors and traces

```sh
flare-cli changes list --environment 789 --hours 168
flare-cli errors list --environment 789 --sort last_seen
flare-cli errors list --environment 789 --sort impact
flare-cli errors list --sort last_seen
flare-cli errors view 42
flare-cli traces list --environment 789 --namespace web --target UsersController#show
flare-cli traces view 1234
flare-cli trace-rules create --environment 789 --namespace web --target UsersController#show --dry-run
flare-cli trace-rules list --environment 789
flare-cli trace-rules view 56
```

`errors list` is the environment's Errors page, filtered with `--state` and `--operation`; leave out `--environment` to list every environment you can read that tracks errors, each row with its environment (`--operation` needs `--environment`). `errors view` adds the operations an error raised in and its latest occurrence with a backtrace. `traces view` prints a trace's spans in tree order. `trace-rules create` starts capturing traces for up to an hour (leave out `--namespace` and `--target` and Flare picks the operations); `extend` and `stop` change a rule. Starting, extending and stopping need the `traces:write` scope. Paged lists print the `--cursor` for the next page on stderr.

Add `--json` to any data command to print the API's response as it was sent, pretty-printed.

## Any endpoint

`flare-cli api` calls any endpoint with your token, like `gh api`:

```sh
flare-cli api organizations
flare-cli api 'environments?project_id=456' --paginate
flare-cli api -X GET environments/789/errors -f operation=UsersController#show
flare-cli api environments/789/trace_rules -F dry_run=true -f capture=errors
```

The path may leave out `/api/v1`. `-f` adds a string field and `-F` a typed one (`true`, `false`, `null`, numbers, `@file`, `@-`); fields go in the query string for GET and DELETE and in a JSON body otherwise, and their presence makes the default method POST. `--input` sends a file as the body, `-H` adds a header, and `--paginate` follows `pagination.next`. A response that isn't 2xx prints its body on stderr and exits 1. Run `flare-cli api --help` for the rest.

## Host metrics agent

The flare gem already sends CPU, memory, swap and disk use from inside your Ruby app. `flare-cli agent` does the same for boxes without one, like a database server or a whole Kamal host, and shows up in Flare under **Running Smoothly → Hosts**, with alerts when a disk fills or memory runs out.

It uses your app's `FLARE_KEY`. `--project` and `--environment` should match what the app reports as (the gem uses your Rails app's name, like `shop`, and `RAILS_ENV`), so the host shows up beside it.

See what it would send first:

```sh
flare-cli agent check
```

On a Linux server with systemd, install flare-cli with the script above, then install the agent as a service. The key comes from `FLARE_KEY` or a pipe, so it stays out of your shell history:

```sh
printf %s "$FLARE_KEY" | sudo flare-cli agent install --project shop
journalctl -u flare-agent -f
```

That writes `/etc/flare/agent.env` (owner-only, with the key and your settings) and `/etc/systemd/system/flare-agent.service` (a throwaway user that can read `/proc` but write nothing), then starts it. `--disk /,/data` reports more disks, `--hostname` names the host, and running it again changes them. `--dry-run` prints both files instead. To remove it: `sudo systemctl disable --now flare-agent && sudo rm /etc/systemd/system/flare-agent.service /etc/flare/agent.env`.

A Ruby app on the same server using the flare gem with the same key, project and environment leaves host metrics to the agent while the agent is delivering them, so the server shows up once, under the agent's name. Anything the agent doesn't send, like a disk only the app watches, is still sent, under that name. If the agent stops, the app picks the host back up within a minute, or within a few if the agent can't reach Flare. Apps in containers keep reporting their own container: against its CPU and memory limits, or, without limits (Kamal and Docker by default), as its share of the host's.

In a container, mount the host and point `--root` at it, so it reports the host rather than itself:

```sh
docker run -d --restart always --pid host -v /:/hostfs:ro \
  -e FLARE_KEY -e FLARE_PROJECT=shop -e FLARE_HOST_ROOT=/hostfs \
  <image with flare-cli> flare-cli agent run
```

Or run it in the foreground on any Linux box: `FLARE_KEY=... flare-cli agent run --project shop`. Under a container's CPU or memory limit, the numbers are against that limit. Disks are labeled by the path you give.

## AI clients

To connect Claude, Codex, Cursor or another AI client to Flare, use Flare's hosted MCP server: see https://flare.am/docs/mcp. `flare-cli mcp` is gone, so if you registered it with `flare-cli mcp install`, remove that entry and add the hosted server instead.
