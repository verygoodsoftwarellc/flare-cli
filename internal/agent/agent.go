package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/verygoodsoftwarellc/flare-cli/internal/version"
)

// Where metrics go: the same key, ingest URL, project and environment the
// app's flare gem uses, so a host shows up beside the app.
type Destination struct {
	URL, Key, Project, Environment string
}

type Agent struct {
	Destination Destination
	Sampler     *Sampler
	Interval    time.Duration
	Log         io.Writer
	HTTP        *http.Client
	// HandoffPath, when set, is rewritten after each minute delivered
	// (HandoffName) and removed when Run returns.
	HandoffPath string
	gzip        *gzip.Writer
}

// NewHTTPClient never follows a redirect, so the key and body only ever go
// to the URL configured.
func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

// Run samples now and every Interval until ctx ends. A failed send is logged
// and the next interval tries again: the agent never exits over one.
func (agent *Agent) Run(ctx context.Context) {
	fmt.Fprintf(agent.Log, "Reporting %s to %s / %s every %s\n", agent.Sampler.Hostname, agent.Destination.Project, agent.Destination.Environment, agent.Interval)
	ticker := time.NewTicker(agent.Interval)
	defer ticker.Stop()
	// The first sample can be empty where only CPU is readable, since CPU
	// needs two readings; after that, nothing means nothing readable.
	// Said once per stretch of nothing.
	samples, warned, warnedHandoff := 0, false, false
	var written os.FileInfo
	// The app picks the host back up at its next flush.
	defer func() { removeHandoff(agent.HandoffPath, written) }()
	for {
		metrics := agent.Sampler.Sample(time.Now())
		samples++
		if len(metrics) > 0 {
			warned = false
		} else if samples > 1 && !warned {
			fmt.Fprintf(agent.Log, "flare agent: nothing to send: is /proc readable under %s?\n", agent.Sampler.Reader.Root)
			warned = true
		}
		err := agent.Send(ctx, metrics)
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(agent.Log, "flare agent: %v\n", err)
		}
		if err == nil && len(metrics) > 0 && agent.HandoffPath != "" {
			info, err := writeHandoff(agent.HandoffPath, handoffFor(agent.Sampler.Hostname, metrics))
			if err == nil {
				written = info
			} else if !warnedHandoff {
				fmt.Fprintf(agent.Log, "flare agent: %v: an app on this machine using the flare gem will report this host too\n", err)
				warnedHandoff = true
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Send posts metrics as the gem's MetricSubmitter does.
func (agent *Agent) Send(ctx context.Context, metrics []Metric) error {
	if len(metrics) == 0 {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"project": agent.Destination.Project, "environment": agent.Destination.Environment, "metrics": metrics,
	})
	if err != nil {
		return err
	}
	var body bytes.Buffer
	if agent.gzip == nil {
		agent.gzip = gzip.NewWriter(&body)
	} else {
		agent.gzip.Reset(&body)
	}
	agent.gzip.Write(payload)
	agent.gzip.Close()

	endpoint, err := url.Parse(agent.Destination.URL)
	if err != nil {
		return err
	}
	// Appended to the escaped path, so an encoded slash stays encoded.
	escaped := strings.TrimSuffix(endpoint.EscapedPath(), "/") + "/api/metrics"
	if endpoint.Path, err = url.PathUnescape(escaped); err != nil {
		return err
	}
	endpoint.RawPath = escaped
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), &body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+agent.Destination.Key)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Content-Encoding", "gzip")
	request.Header.Set("User-Agent", "flare-cli/"+version.Current()+" agent")
	response, err := agent.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	detail, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	hint := ""
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		hint = " (check FLARE_KEY)"
	}
	return errors.New("metrics rejected: " + response.Status + hint + ": " + strings.TrimSpace(string(detail[:min(len(detail), 300)])))
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:8]
}
