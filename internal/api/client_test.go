package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestGetAuthenticatesAndDecodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer flare_pat_test" {
			t.Fatalf("unexpected authorization header %q", request.Header.Get("Authorization"))
		}
		if request.URL.Query().Get("limit") != "10" {
			t.Fatalf("unexpected query %q", request.URL.RawQuery)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"organizations": []map[string]any{{"id": 1, "name": "Flare"}}})
	}))
	defer server.Close()

	client := New(server.URL, "flare_pat_test")
	var response OrganizationsResponse
	if err := client.Get(context.Background(), "/api/v1/organizations", url.Values{"limit": {"10"}}, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Organizations) != 1 || response.Organizations[0].Name != "Flare" {
		t.Fatalf("unexpected response %#v", response)
	}
}

func TestGetExplainsRateLimit(t *testing.T) {
	testCases := []struct {
		name       string
		retryAfter string
		wantHint   string
	}{
		{"seconds", "12", "; retry in 12s"},
		{"large delay", "18446744073709551616", "; retry in 18446744073709551616s"},
		{"date", "Fri, 31 Dec 2027 23:59:59 GMT", "; retry after Fri, 31 Dec 2027 23:59:59 GMT"},
		{"legacy RFC 850 date", "Friday, 31-Dec-27 23:59:59 GMT", "; retry after Fri, 31 Dec 2027 23:59:59 GMT"},
		{"legacy asctime date", "Fri Dec 31 23:59:59 2027", "; retry after Fri, 31 Dec 2027 23:59:59 GMT"},
		{"invalid", "soon", ""},
		{"absent", "", ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				if testCase.retryAfter != "" {
					writer.Header().Set("Retry-After", testCase.retryAfter)
				}
				writer.WriteHeader(http.StatusTooManyRequests)
				_, _ = writer.Write([]byte(`{"detail":"Rate limit exceeded","request_id":"abc"}`))
			}))
			defer server.Close()

			client := New(server.URL, "flare_pat_test")
			err := client.Get(context.Background(), "/api/v1/overviews", nil, &map[string]any{})
			want := "Rate limit exceeded" + testCase.wantHint + " (request abc)"
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
}

func TestGetAddsAuthHintOnlyToUnauthorizedErrors(t *testing.T) {
	status := http.StatusUnauthorized
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(status)
		_, _ = writer.Write([]byte(`{"detail":"A valid personal access token is required.","request_id":"abc"}`))
	}))
	defer server.Close()

	client := New(server.URL, "flare_pat_expired")
	client.AuthHint = "Run `flare-cli auth login`."
	err := client.Get(context.Background(), "/api/v1/organizations", nil, &map[string]any{})
	if err == nil || err.Error() != "A valid personal access token is required. Run `flare-cli auth login`. (request abc)" {
		t.Fatalf("unexpected unauthorized error %v", err)
	}

	status = http.StatusNotFound
	err = client.Get(context.Background(), "/api/v1/organizations", nil, &map[string]any{})
	if err == nil || strings.Contains(err.Error(), "auth login") {
		t.Fatalf("hint should only follow 401s, got %v", err)
	}
}

func TestGetAddsScopeHintToForbiddenErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"detail":"This token requires the traces:read scope.","request_id":"abc"}`))
	}))
	defer server.Close()

	client := New(server.URL, "flare_pat_old")
	client.AuthHint = "Run `flare-cli auth login` to sign in again."
	client.ScopeHint = "Run `flare-cli auth login` to get a new token, and tick this scope if it's offered as a box."
	err := client.Get(context.Background(), "/api/v1/traces", nil, &map[string]any{})
	if err == nil || err.Error() != "This token requires the traces:read scope. Run `flare-cli auth login` to get a new token, and tick this scope if it's offered as a box. (request abc)" {
		t.Fatalf("unexpected forbidden error %v", err)
	}
}

func TestOnlyScopeRefusalsGetTheScopeHint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"detail":"You need to be an admin or owner to manage environments."}`))
	}))
	defer server.Close()

	client := New(server.URL, "flare_pat_test")
	client.ScopeHint = "Run `flare-cli auth login`."
	_, err := client.Do(context.Background(), http.MethodPut, "/api/v1/environments/1/alert_policy", nil, map[string]any{"enabled": true})
	if err == nil || err.Error() != "You need to be an admin or owner to manage environments." {
		t.Fatalf("unexpected forbidden error %v", err)
	}
}

func TestDoSendsJSONAndReturnsTheBodyAsSent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil || body["count"] != 10.0 {
			t.Errorf("body %v (%v)", body, err)
		}
		if request.Method != http.MethodPost || request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s with content type %q", request.Method, request.Header.Get("Content-Type"))
		}
		_, _ = writer.Write([]byte(`{"id":3, "unknown":1.50}`))
	}))
	defer server.Close()

	body, err := New(server.URL, "flare_pat_test").Do(context.Background(), http.MethodPost, "/api/v1/trace_rules/3/extend", nil, map[string]any{"count": 10})
	if err != nil || string(body) != `{"id":3, "unknown":1.50}` {
		t.Fatalf("body %s, err %v", body, err)
	}
}

func TestRedirectsStayOnTheServer(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("the request reached another server with Authorization %q", request.Header.Get("Authorization"))
	}))
	defer other.Close()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/away":
			http.Redirect(writer, request, other.URL+"/x", http.StatusTemporaryRedirect)
		case "/here":
			http.Redirect(writer, request, server.URL+"/done", http.StatusTemporaryRedirect)
		default:
			_, _ = writer.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	client := New(server.URL, "flare_pat_test")
	if _, err := client.Send(context.Background(), http.MethodPost, "/away", nil, strings.NewReader(`{"a":1}`), nil); err == nil ||
		!strings.Contains(err.Error(), "refusing a redirect") {
		t.Fatalf("err = %v, want a refused redirect", err)
	}
	if response, err := client.Send(context.Background(), http.MethodGet, "/here", nil, nil, nil); err != nil || !response.OK() {
		t.Fatalf("same-server redirect: %v %+v", err, response)
	}
}
