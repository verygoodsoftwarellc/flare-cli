package command

import (
	"fmt"
	"testing"
)

const slowOverviewJSON = `{"overviews":[{` + environmentJSON + `,"namespaces":[
	{"namespace":"web","impact":100,"count":21,"sum":4200,"avg":200,"error_rate":4.76,"slow_rate":66.67,"slo_failure_rate":71.43,"operations":[
		{"operation":"ReportsController#show","impact":90,"count":17,"sum":4000,"avg":235.29,"error_rate":0,"slow_rate":76.47,"slo_failure_rate":76.47},
		{"operation":"UsersController#index","impact":10,"count":4,"sum":200,"avg":50,"error_rate":25,"slow_rate":25,"slo_failure_rate":50}]}]}]}`

func slowQueryJSON(sort string) string {
	return fmt.Sprintf(`{`+environmentJSON+`,"hours":24,"bucket":"hour","group_by":["target"],"sort":%q,"data_through":null,
	"total":{"count":21,"sum":4200,"avg":200,"error_count":1,"error_rate":4.76,"slow_count":14,"slow_rate":66.67,"slo_failure_rate":71.43},
	"groups":[
		{"selector":{"namespace":"web","target":"ReportsController#show"},"label":"ReportsController#show","count":17,"sum":4000,"avg":235.29,"error_count":0,"error_rate":0,"slow_count":13,"slow_rate":76.47,"slo_failure_rate":76.47,"impact":95.2},
		{"selector":{"namespace":"web","target":"UsersController#index"},"label":"UsersController#index","count":4,"sum":200,"avg":50,"error_count":1,"error_rate":25,"slow_count":1,"slow_rate":25,"slo_failure_rate":50,"impact":4.8}]}`, sort)
}

func TestMetricsOverviewShowsTheSloRateItRanksBy(t *testing.T) {
	newFakeFlare(t, map[string]string{"GET /api/v1/overviews": slowOverviewJSON})
	for _, test := range []struct{ sort, want string }{
		{"slow", "ENVIRONMENT  NAMESPACE  COUNT  SUM   AVG    ERROR\n" +
			"Production   web        21     4.2s  200ms  4.76%\n\n" +
			"Production web: top operations by slow\n" +
			"OPERATION               COUNT  SUM    AVG    ERROR   IMPACT  SLOW\n" +
			"ReportsController#show  17     4.0s   235ms  0.00%   90.0%   76.47%\n" +
			"UsersController#index   4      200ms  50ms   25.00%  10.0%   25.00%\n"},
		{"slo", "ENVIRONMENT  NAMESPACE  COUNT  SUM   AVG    ERROR\n" +
			"Production   web        21     4.2s  200ms  4.76%\n\n" +
			"Production web: top operations by slo\n" +
			"OPERATION               COUNT  SUM    AVG    ERROR   IMPACT  FAILED OR SLOW\n" +
			"ReportsController#show  17     4.0s   235ms  0.00%   90.0%   76.47%\n" +
			"UsersController#index   4      200ms  50ms   25.00%  10.0%   50.00%\n"},
	} {
		output, _, err := runCLI(t, "metrics", "overview", "-e", "7", "--sort", test.sort)
		if err != nil {
			t.Fatal(err)
		}
		if output != test.want {
			t.Errorf("--sort %s got:\n%s\nwant:\n%s", test.sort, output, test.want)
		}
	}
}

func TestMetricsQueryShowsTheSloRateTheServerRankedBy(t *testing.T) {
	summary := "Production: 21 requests, 4.2s total, 200ms avg, 4.76% errors (no data)\n\n"
	for _, test := range []struct{ flag, served, want string }{
		{"slow", "slow", summary +
			"LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT  SLOW\n" +
			"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%   76.47%\n" +
			"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%    25.00%\n"},
		{"slo", "slo", summary +
			"LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT  FAILED OR SLOW\n" +
			"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%   76.47%\n" +
			"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%    50.00%\n"},
		{"slow", "sum", summary +
			"LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT\n" +
			"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%\n" +
			"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%\n"},
	} {
		newFakeFlare(t, map[string]string{"GET /api/v1/environments/7/metrics": slowQueryJSON(test.served)})
		output, _, err := runCLI(t, "metrics", "query", "-e", "7", "-n", "web", "--group-by", "target", "--sort", test.flag)
		if err != nil {
			t.Fatal(err)
		}
		if output != test.want {
			t.Errorf("--sort %s, server ranked by %s, got:\n%s\nwant:\n%s", test.flag, test.served, output, test.want)
		}
	}
}

func TestMetricsTablesWithoutAnSloSortAreUnchanged(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/overviews":              slowOverviewJSON,
		"GET /api/v1/environments/7/metrics": slowQueryJSON("sum"),
	})
	output, _, err := runCLI(t, "metrics", "overview", "-e", "7", "--sort", "sum")
	if err != nil {
		t.Fatal(err)
	}
	want := "ENVIRONMENT  NAMESPACE  COUNT  SUM   AVG    ERROR\n" +
		"Production   web        21     4.2s  200ms  4.76%\n\n" +
		"Production web: top operations by sum\n" +
		"OPERATION               COUNT  SUM    AVG    ERROR   IMPACT\n" +
		"ReportsController#show  17     4.0s   235ms  0.00%   90.0%\n" +
		"UsersController#index   4      200ms  50ms   25.00%  10.0%\n"
	if output != want {
		t.Errorf("overview got:\n%s\nwant:\n%s", output, want)
	}

	output, _, err = runCLI(t, "metrics", "query", "-e", "7", "-n", "web", "--group-by", "target")
	if err != nil {
		t.Fatal(err)
	}
	want = "Production: 21 requests, 4.2s total, 200ms avg, 4.76% errors (no data)\n\n" +
		"LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT\n" +
		"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%\n" +
		"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%\n"
	if output != want {
		t.Errorf("query got:\n%s\nwant:\n%s", output, want)
	}
}
