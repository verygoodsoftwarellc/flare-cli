package command

import (
	"net/url"
	"testing"
)

func TestMetricsNamespaceChecksDirectionBeforeCallingFlare(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, direction := range []string{"up", "ASC", " desc", ""} {
		assertRejected(t, []string{"metrics", "namespace", "-e", "7", "-n", "web", "--direction", direction},
			"direction must be one of asc, desc")
	}
	if len(fake.requests) != 0 {
		t.Fatalf("invalid direction sent %d requests", len(fake.requests))
	}
}

func TestMetricsNamespaceSendsValidDirection(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []sentCase{
		{[]string{"metrics", "namespace", "-e", "7", "-n", "web", "--direction", "asc"},
			"GET", "/api/v1/environments/7/namespaces/web/operations",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"asc"}, "q": {""}, "limit": {"25"}}, nil},
		{[]string{"metrics", "namespace", "-e", "7", "-n", "db", "--direction", "desc"},
			"GET", "/api/v1/environments/7/namespaces/db/operations",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"desc"}, "q": {""}, "limit": {"25"}}, nil},
	} {
		assertSent(t, fake, test)
	}
}
