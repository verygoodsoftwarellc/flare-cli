package command

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// A token can be made with project:read or environment:read but not the
// scopes for their parents. The list commands look parents up only to name
// them, so they show the parent IDs instead of failing.
func TestCatalogListsShowParentIDsWhenParentsAreForbidden(t *testing.T) {
	for _, test := range []struct {
		name      string
		args      []string
		forbidden string
		row       []string
	}{
		{"project without org:read", []string{"project", "list"}, "/api/v1/organizations", []string{"17", "Store", "6"}},
		{"environment without org:read", []string{"environment", "list"}, "/api/v1/organizations", []string{"24", "Production", "Store", "6"}},
		{"environment without project:read", []string{"environment", "list"}, "/api/v1/projects", []string{"24", "Production", "17", "-"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog(t, test.forbidden, http.StatusForbidden)
			output, stderr, err := runCLI(t, test.args...)
			_, row, _ := strings.Cut(output, "\n")
			if got := strings.Fields(row); err != nil || stderr != "" || !reflect.DeepEqual(got, test.row) {
				t.Fatalf("want row %q; got stdout %q, stderr %q, err %v", test.row, output, stderr, err)
			}
		})
	}
}

func TestCatalogListsStillFailOnOtherErrors(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			catalog(t, "/api/v1/organizations", status)
			assertRejected(t, []string{"project", "list"}, "lookup failed")
		})
	}
	t.Run("forbidden rows", func(t *testing.T) {
		catalog(t, "/api/v1/projects", http.StatusForbidden)
		assertRejected(t, []string{"project", "list"}, "lookup failed")
	})
}

// catalog fakes the three catalog endpoints, answering path with status and
// a problem detail.
func catalog(t *testing.T, path string, status int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == path {
			writer.WriteHeader(status)
			fmt.Fprint(writer, `{"detail":"lookup failed"}`)
			return
		}
		switch request.URL.Path {
		case "/api/v1/organizations":
			fmt.Fprint(writer, `{"organizations":[{"id":6,"name":"Acme"}]}`)
		case "/api/v1/projects":
			fmt.Fprint(writer, `{"projects":[{"id":17,"name":"Store","organization_id":6}]}`)
		case "/api/v1/environments":
			fmt.Fprint(writer, `{"environments":[{"id":24,"name":"Production","project_id":17}]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("FLARE_API_URL", server.URL)
	t.Setenv("FLARE_TOKEN", "flare_pat_test")
}
