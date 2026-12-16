package command

import (
	"net/url"
	"testing"
)

func TestMetricsQueryChecksFlagsBeforeCallingFlare(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"--sort", "impact"}, "sort must be one of count, sum, avg, error_rate, slow, slo"},
		{[]string{"--direction", "sideways"}, "direction must be one of asc, desc"},
		{[]string{"--limit", "0"}, "limit must be between 1 and 100"},
		{[]string{"--limit", "101"}, "limit must be between 1 and 100"},
		{[]string{"--limit", "26", "--series", "--json"}, "limit must be between 1 and 25"},
		{[]string{"--group-by", "host"}, "group-by must be one of namespace, service, target, operation"},
		{[]string{"--group-by", "service,Target"}, "group-by must be one of namespace, service, target, operation"},
		{[]string{"--group-by", "\u00a0target"}, "group-by must be one of namespace, service, target, operation"},
	} {
		assertRejected(t, append([]string{"metrics", "query", "-e", "7"}, test.args...), test.want)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("invalid flags sent %d requests", len(fake.requests))
	}
}

func TestMetricsQuerySendsValidFlags(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []sentCase{
		{[]string{"metrics", "query", "-e", "7", "--sort", "slo", "--direction", "asc", "--limit", "100", "--group-by", "service, target,"},
			"GET", "/api/v1/environments/7/metrics",
			url.Values{"hours": {"24"}, "sort": {"slo"}, "direction": {"asc"}, "limit": {"100"}, "group_by": {"service, target,"}}, nil},
		{[]string{"metrics", "query", "-e", "7", "--limit", "25", "--series", "--group-by", "namespace", "--group-by", "operation"},
			"GET", "/api/v1/environments/7/metrics",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"desc"}, "limit": {"25"}, "group_by": {"namespace,operation"}, "series": {"true"}}, nil},
	} {
		assertSent(t, fake, test)
	}
}
