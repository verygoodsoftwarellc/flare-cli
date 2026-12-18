package command

import (
	"testing"

	"github.com/verygoodsoftwarellc/flare-cli/internal/config"
	"github.com/zalando/go-keyring"
)

func TestAuthStatusNamesTheTokenItUsed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, stored, envToken, using string
	}{
		{name: "credential store", stored: "keyring", using: "the token in the OS credential store"},
		{name: "config file", stored: "file", using: "the token in " + path},
		{name: "FLARE_TOKEN over the credential store", stored: "keyring", envToken: "flare_pat_env", using: "FLARE_TOKEN"},
		{name: "FLARE_TOKEN over the config file", stored: "file", envToken: "flare_pat_env", using: "FLARE_TOKEN"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			keyring.MockInit()
			fake := newFakeFlare(t, nil)
			t.Setenv("FLARE_TOKEN", "")
			if test.stored == "keyring" {
				settings, err := config.Load("")
				if err != nil {
					t.Fatal(err)
				}
				if fallback, err := settings.StoreToken("flare_pat_stored"); err != nil || fallback {
					t.Fatalf("store in mock keyring: fallback %v, err %v", fallback, err)
				}
			} else {
				stored := &config.Config{APIURL: fake.URL, Token: "flare_pat_stored", TokenBackend: "file", TokenAPIURL: fake.URL}
				if err := stored.Save(); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("FLARE_TOKEN", test.envToken)

			output, _, err := runCLI(t, "auth", "status")
			if err != nil {
				t.Fatal(err)
			}

			sent := test.envToken
			if sent == "" {
				sent = "flare_pat_stored"
			}
			if request := fake.last(t); request.path != "/api/v1/organizations" || request.header.Get("Authorization") != "Bearer "+sent {
				t.Fatalf("sent %s with %q, want the %s token", request.path, request.header.Get("Authorization"), sent)
			}
			if want := "Authenticated with " + fake.URL + " using " + test.using + "\n"; output != want {
				t.Fatalf("output %q, want %q", output, want)
			}
		})
	}
}
