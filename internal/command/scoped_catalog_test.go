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
				fmt.Fprint(w, `{"detail":"This token requires another read scope."}`)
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

			assertRejected(t, []string{"org", "list"}, "requires another read scope")
		})
	}
}
