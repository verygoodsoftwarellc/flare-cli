package command

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestCatalogListWithOnlyItsOwnScope(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		body string
		row  []string
	}{
		{"project", "/api/v1/projects", `{"projects":[{"id":17,"name":"Store","organization_id":6}]}`, []string{"17", "Store", "6"}},
		{"environment", "/api/v1/environments", `{"environments":[{"id":24,"name":"Production","project_id":17}]}`, []string{"24", "Production", "17", "-"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == test.path {
					fmt.Fprint(w, test.body)
					return
				}
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"detail":"This token requires the org:read scope."}`)
			}))
			defer server.Close()
			t.Setenv("FLARE_API_URL", server.URL)
			t.Setenv("FLARE_TOKEN", "flare_pat_test")

			output, stderr, err := runCLI(t, test.name, "list")
			if err != nil {
				t.Fatal(err)
			}
			_, row, _ := strings.Cut(output, "\n")
			if got := strings.Fields(row); !reflect.DeepEqual(got, test.row) || stderr != "" {
				t.Errorf("row = %q, stderr = %q, want %q and no stderr", got, stderr, test.row)
			}

			assertRejected(t, []string{"org", "list"}, "requires the org:read scope")
		})
	}
}

func TestCatalogListDistinguishesMissingScopesFromOtherLookupErrors(t *testing.T) {
	for _, test := range []struct {
		status int
		path   string
		detail string
		row    []string
	}{
		{http.StatusForbidden, "/api/v1/organizations", "This token requires the org:read Scope.", []string{"24", "Production", "Store", "6"}},
		{http.StatusForbidden, "/api/v1/projects", "This token requires the project:read scope.", []string{"24", "Production", "17", "-"}},
		{http.StatusForbidden, "/api/v1/projects", "Project outside the scope of this organization.", nil},
		{http.StatusForbidden, "/api/v1/organizations", "", nil},
		{http.StatusUnauthorized, "/api/v1/projects", "Token no longer accepted.", nil},
		{http.StatusBadGateway, "/api/v1/organizations", "Temporary problem.", nil},
	} {
		t.Run(test.detail, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == test.path {
					w.WriteHeader(test.status)
					fmt.Fprintf(w, `{"detail":%q}`, test.detail)
					return
				}
				switch r.URL.Path {
				case "/api/v1/environments":
					fmt.Fprint(w, `{"environments":[{"id":24,"name":"Production","project_id":17}]}`)
				case "/api/v1/projects":
					fmt.Fprint(w, `{"projects":[{"id":17,"name":"Store","organization_id":6}]}`)
				default:
					fmt.Fprint(w, `{}`)
				}
			}))
			defer server.Close()
			t.Setenv("FLARE_API_URL", server.URL)
			t.Setenv("FLARE_TOKEN", "flare_pat_test")

			if test.row == nil {
				assertRejected(t, []string{"environment", "list"}, test.detail)
				return
			}
			output, stderr, err := runCLI(t, "environment", "list")
			_, row, _ := strings.Cut(output, "\n")
			if got := strings.Fields(row); err != nil || stderr != "" || !reflect.DeepEqual(got, test.row) {
				t.Fatalf("wanted row %q, got stdout %q, stderr %q, err %v", test.row, output, stderr, err)
			}
		})
	}
}
