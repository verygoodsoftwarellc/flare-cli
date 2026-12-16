package command

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/verygoodsoftwarellc/flare-cli/internal/config"
	"github.com/zalando/go-keyring"
)

func TestAuthStatusNamesTheTokenItUsed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var sent string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/organizations" {
			t.Errorf("unexpected request %s", request.URL)
		}
		sent = request.Header.Get("Authorization")
		_, _ = writer.Write([]byte(`{"organizations":[],"pagination":{"next":null}}`))
	}))
	defer server.Close()
	t.Setenv("FLARE_API_URL", server.URL)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, stored, envToken, sent, using string
	}{
		{name: "credential store", stored: "keyring", sent: "flare_pat_stored", using: "the token in the OS credential store"},
		{name: "config file", stored: "file", sent: "flare_pat_stored", using: "the token in " + path},
		{name: "FLARE_TOKEN over the credential store", stored: "keyring", envToken: "flare_pat_env", sent: "flare_pat_env", using: "FLARE_TOKEN"},
		{name: "FLARE_TOKEN over the config file", stored: "file", envToken: "flare_pat_env", sent: "flare_pat_env", using: "FLARE_TOKEN"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			keyring.MockInit()
			if test.stored == "keyring" {
				settings, err := config.Load("")
				if err != nil {
					t.Fatal(err)
				}
				if fallback, err := settings.StoreToken("flare_pat_stored"); err != nil || fallback {
					t.Fatalf("store in mock keyring: fallback %v, err %v", fallback, err)
				}
			} else {
				stored := &config.Config{APIURL: server.URL, Token: "flare_pat_stored", TokenBackend: "file", TokenAPIURL: server.URL}
				if err := stored.Save(); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("FLARE_TOKEN", test.envToken)
			sent = ""

			output := &bytes.Buffer{}
			command := newAuthCommand(&rootOptions{name: "flare-cli", output: output, errors: &bytes.Buffer{}})
			command.SetArgs([]string{"status"})
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}

			if sent != "Bearer "+test.sent {
				t.Fatalf("sent %q, want %q", sent, "Bearer "+test.sent)
			}
			want := "Authenticated with " + server.URL + " using " + test.using + "\n"
			if output.String() != want {
				t.Fatalf("output %q, want %q", output.String(), want)
			}
		})
	}
}
