package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/verygoodsoftwarellc/flare-cli/internal/version"
)

// Where metrics go: the same key, ingest URL, project and environment the
// flare gem uses, so a host shows up in the app's environment.
type Destination struct {
	URL, Key, Project, Environment string
}

type Agent struct {
	Destination Destination
	Sampler     *Sampler
	Interval    time.Duration
	Log         io.Writer
	HTTP        *http.Client
}

// Run samples now and every Interval until ctx ends. A failed send is logged
// and the next interval tries again: the agent never exits over one.
func (agent *Agent) Run(ctx context.Context) error {
	fmt.Fprintf(agent.Log, "Reporting %s to %s / %s every %s\n", agent.Sampler.Hostname, agent.Destination.Project, agent.Destination.Environment, agent.Interval)
	ticker := time.NewTicker(agent.Interval)
	defer ticker.Stop()
	for {
		metrics := agent.Sampler.Sample(time.Now())
		if err := agent.Send(ctx, metrics); err != nil && ctx.Err() == nil {
			fmt.Fprintf(agent.Log, "flare agent: %v\n", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Send posts metrics the way the gem's MetricSubmitter does.
func (agent *Agent) Send(ctx context.Context, metrics []Metric) error {
	if len(metrics) == 0 {
		return nil
	}
	requestID := newRequestID()
	payload, err := json.Marshal(map[string]any{
		"request_id": requestID, "schema_version": "V1",
		"project": agent.Destination.Project, "environment": agent.Destination.Environment,
		"metrics": metrics,
	})
	if err != nil {
		return err
	}
	var body bytes.Buffer
	writer := gzip.NewWriter(&body)
	writer.Write(payload)
	writer.Close()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(agent.Destination.URL, "/")+"/api/metrics", &body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+agent.Destination.Key)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Content-Encoding", "gzip")
	request.Header.Set("X-Request-Id", requestID)
	request.Header.Set("X-Schema-Version", "V1")
	request.Header.Set("User-Agent", "flare-cli/"+version.Current()+" agent")
	response, err := agent.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	detail, _ := io.ReadAll(io.LimitReader(response.Body, 300))
	hint := ""
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		hint = " (check FLARE_KEY)"
	}
	return fmt.Errorf("metrics rejected: %s%s: %s", response.Status, hint, strings.TrimSpace(string(detail)))
}

func newRequestID() string {
	bytes := make([]byte, 16)
	rand.Read(bytes)
	bytes[6] = bytes[6]&0x0f | 0x40
	bytes[8] = bytes[8]&0x3f | 0x80
	text := hex.EncodeToString(bytes)
	return text[0:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}
