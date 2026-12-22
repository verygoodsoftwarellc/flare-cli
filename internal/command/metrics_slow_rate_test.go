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
	"total":{"count":21,"sum":4200,"avg":200,"error_count":1,"error_rate":4.76,"slow_rate":66.67,"slo_failure_rate":71.43},
	"groups":[
		{"selector":{"namespace":"web","target":"ReportsController#show"},"label":"ReportsController#show","count":17,"sum":4000,"avg":235.29,"error_count":0,"error_rate":0,"slow_rate":76.47,"slo_failure_rate":76.47,"impact":95.2},
		{"selector":{"namespace":"web","target":"UsersController#index"},"label":"UsersController#index","count":4,"sum":200,"avg":50,"error_count":1,"error_rate":25,"slow_rate":25,"slo_failure_rate":50,"impact":4.8}]}`, sort)
}

func TestMetricsOverviewShowsTheSloRateItRanksBy(t *testing.T) {
	newFakeFlare(t, map[string]string{"GET /api/v1/overviews": slowOverviewJSON})
	namespaces := "ENVIRONMENT  NAMESPACE  COUNT  SUM   AVG    ERROR\n" +
		"Production   web        21     4.2s  200ms  4.76%\n\n"
	for _, test := range []struct{ sort, want string }{
		{"slow", "Production web: top operations by slow\n" +
			"OPERATION               COUNT  SUM    AVG    ERROR   IMPACT  SLOW\n" +
			"ReportsController#show  17     4.0s   235ms  0.00%   90.0%   76.47%\n" +
			"UsersController#index   4      200ms  50ms   25.00%  10.0%   25.00%\n"},
		{"slo", "Production web: top operations by slo\n" +
			"OPERATION               COUNT  SUM    AVG    ERROR   IMPACT  FAILED OR SLOW\n" +
			"ReportsController#show  17     4.0s   235ms  0.00%   90.0%   76.47%\n" +
			"UsersController#index   4      200ms  50ms   25.00%  10.0%   50.00%\n"},
		{"sum", "Production web: top operations by sum\n" +
			"OPERATION               COUNT  SUM    AVG    ERROR   IMPACT\n" +
			"ReportsController#show  17     4.0s   235ms  0.00%   90.0%\n" +
			"UsersController#index   4      200ms  50ms   25.00%  10.0%\n"},
	} {
		output, _, err := runCLI(t, "metrics", "overview", "-e", "7", "--sort", test.sort)
		if err != nil {
			t.Fatal(err)
		}
		if want := namespaces + test.want; output != want {
			t.Errorf("--sort %s got:\n%s\nwant:\n%s", test.sort, output, want)
		}
	}
}

func TestMetricsQueryShowsTheSloRateTheServerRankedBy(t *testing.T) {
	summary := "Production: 21 requests, 4.2s total, 200ms avg, 4.76% errors (no data)\n\n"
	unchanged := "LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT\n" +
		"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%\n" +
		"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%\n"
	for _, test := range []struct{ flag, served, want string }{
		{"slow", "slow", "LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT  SLOW\n" +
			"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%   76.47%\n" +
			"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%    25.00%\n"},
		{"slo", "slo", "LABEL                   TARGET                  COUNT  SUM    AVG    ERROR   IMPACT  FAILED OR SLOW\n" +
			"ReportsController#show  ReportsController#show  17     4.0s   235ms  0.00%   95.2%   76.47%\n" +
			"UsersController#index   UsersController#index   4      200ms  50ms   25.00%  4.8%    50.00%\n"},
		{"slow", "sum", unchanged},
		{"sum", "sum", unchanged},
	} {
		newFakeFlare(t, map[string]string{"GET /api/v1/environments/7/metrics": slowQueryJSON(test.served)})
		output, _, err := runCLI(t, "metrics", "query", "-e", "7", "-n", "web", "--group-by", "target", "--sort", test.flag)
		if err != nil {
			t.Fatal(err)
		}
		if want := summary + test.want; output != want {
			t.Errorf("--sort %s, server ranked by %s, got:\n%s\nwant:\n%s", test.flag, test.served, output, want)
		}
	}
}

func TestMetricsNamespaceShowsTheSloRateItRanksBy(t *testing.T) {
	envelope := `{` + environmentJSON + `,"namespace":%q,"hours":24,"bucket":"hour","as_of":"2026-11-01T12:00:00Z",` +
		`"window_start":"2026-10-31T12:00:00Z","window_end":"2026-11-01T12:00:00Z","operations":[%s],"pagination":{"next":null,"previous":null}}`
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/namespaces/web/operations": fmt.Sprintf(envelope, "web",
			`{"operation":"ReportsController#show","selector":{"service":"rails","target":"ReportsController#show"},"impact":90,"count":17,"sum":4000,"avg":235.29,"error_rate":0,"slow_rate":76.47,"slo_failure_rate":76.47,"slo_threshold_ms":200,"measured":17,"under_ms":{"50":250,"95":500,"99":1000}},
			{"operation":"UsersController#index","selector":{"service":"rails","target":"UsersController#index"},"impact":10,"count":4,"sum":200,"avg":50,"error_rate":25,"slow_rate":25,"slo_failure_rate":50,"slo_threshold_ms":200,"measured":4,"under_ms":{"50":50,"95":250,"99":250}}`),
		"GET /api/v1/environments/7/namespaces/db/operations": fmt.Sprintf(envelope, "db",
			`{"operation":"reports SELECT","selector":{"service":"postgres","target":"reports","operation":"SELECT"},"impact":95,"count":30,"sum":3000,"avg":100,"error_rate":0,"slow_rate":33.33,"slo_failure_rate":33.33,"slo_threshold_ms":50},
			{"operation":"users SELECT","selector":{"service":"postgres","target":"users","operation":"SELECT"},"impact":5,"count":10,"sum":150,"avg":15,"error_rate":10,"slow_rate":0,"slo_failure_rate":10,"slo_threshold_ms":50}`),
	})
	for _, test := range []struct{ namespace, sort, want string }{
		{"web", "slow", "OPERATION               COUNT  SUM    AVG    95% UNDER  ERROR   IMPACT  SLOW\n" +
			"ReportsController#show  17     4.0s   235ms  500ms      0.00%   90.0%   76.47%\n" +
			"UsersController#index   4      200ms  50ms   250ms      25.00%  10.0%   25.00%\n"},
		{"web", "slo", "OPERATION               COUNT  SUM    AVG    95% UNDER  ERROR   IMPACT  FAILED OR SLOW\n" +
			"ReportsController#show  17     4.0s   235ms  500ms      0.00%   90.0%   76.47%\n" +
			"UsersController#index   4      200ms  50ms   250ms      25.00%  10.0%   50.00%\n"},
		{"web", "sum", "OPERATION               COUNT  SUM    AVG    95% UNDER  ERROR   IMPACT\n" +
			"ReportsController#show  17     4.0s   235ms  500ms      0.00%   90.0%\n" +
			"UsersController#index   4      200ms  50ms   250ms      25.00%  10.0%\n"},
		{"db", "slow", "OPERATION       COUNT  SUM    AVG    ERROR   IMPACT  SLOW\n" +
			"reports SELECT  30     3.0s   100ms  0.00%   95.0%   33.33%\n" +
			"users SELECT    10     150ms  15ms   10.00%  5.0%    0.00%\n"},
		{"db", "slo", "OPERATION       COUNT  SUM    AVG    ERROR   IMPACT  FAILED OR SLOW\n" +
			"reports SELECT  30     3.0s   100ms  0.00%   95.0%   33.33%\n" +
			"users SELECT    10     150ms  15ms   10.00%  5.0%    10.00%\n"},
		{"db", "sum", "OPERATION       COUNT  SUM    AVG    ERROR   IMPACT\n" +
			"reports SELECT  30     3.0s   100ms  0.00%   95.0%\n" +
			"users SELECT    10     150ms  15ms   10.00%  5.0%\n"},
	} {
		output, _, err := runCLI(t, "metrics", "namespace", "-e", "7", "-n", test.namespace, "--sort", test.sort)
		if err != nil {
			t.Fatal(err)
		}
		if output != test.want {
			t.Errorf("-n %s --sort %s got:\n%s\nwant:\n%s", test.namespace, test.sort, output, test.want)
		}
	}
}
