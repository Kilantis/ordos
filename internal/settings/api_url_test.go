package settings

import (
	"strings"
	"testing"
)

func TestConfig_APIURL(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"http://project.example:8080", "http://project.example:8080"},
		{"https://ordos.EXAMPLE/", "https://ordos.example"},
		{"https://ordos.EXAMPLE:443/", "https://ordos.example"},
		{"http://[::1]:80", "http://[::1]"},
		{"http://[::1]:8080", "http://[::1]:8080"},
		{"project.example:8080", ""},
		{"ftp://project.example", ""},
		{"http:///missing-host", ""},
		{"https://user:password@project.example", ""},
		{"https://project.example/api", ""},
		{"https://project.example?query=yes", ""},
		{"https://project.example#fragment", ""},
	} {
		t.Run(tc.value, func(t *testing.T) {
			config := strings.Replace(wholeConfig, "api-url: http://172.17.0.1:8080", "api-url: "+tc.value, 1)
			got, faults := readConfig([]byte(config))
			if tc.want == "" {
				if len(faults) != 1 || faults[0].Field != "api-url" {
					t.Fatalf("URL faults: %+v", faults)
				}
			} else if len(faults) != 0 || got.APIURL != tc.want {
				t.Fatalf("API URL=%q faults=%+v, want %q", got.APIURL, faults, tc.want)
			}
		})
	}
}

func TestConfig_WorkerAPIURLDefaultsToAPIURL(t *testing.T) {
	got, faults := readConfig([]byte(wholeConfig))
	if len(faults) != 0 || got.WorkerAPIURL != "" || got.WorkerURL() != got.APIURL {
		t.Fatalf("worker URL = %+v %+v, want it to default to api-url", got, faults)
	}
}

func TestConfig_WorkerAPIURLOverridesWorkerURL(t *testing.T) {
	config := wholeConfig + "worker-api-url: http://172.17.0.1:9090/\n"
	got, faults := readConfig([]byte(config))
	if len(faults) != 0 {
		t.Fatalf("faults: %+v", faults)
	}
	if got.WorkerAPIURL != "http://172.17.0.1:9090" {
		t.Fatalf("worker-api-url = %q, want it normalized like api-url", got.WorkerAPIURL)
	}
	if got.APIURL != "http://172.17.0.1:8080" || got.WorkerURL() != "http://172.17.0.1:9090" {
		t.Fatalf("api-url = %q, WorkerURL() = %q", got.APIURL, got.WorkerURL())
	}
}

func TestConfig_WorkerAPIURLRejectsAnInvalidOrigin(t *testing.T) {
	config := wholeConfig + "worker-api-url: not-an-origin\n"
	_, faults := readConfig([]byte(config))
	if len(faults) != 1 || faults[0].Field != "worker-api-url" {
		t.Fatalf("invalid worker-api-url accepted: %+v", faults)
	}
}

// The listen socket serves one certificate: a worker-api-url naming a
// different host still shares it, so it must use https:// whenever https is
// enabled, exactly like api-url.
func TestConfig_WorkerAPIURLRequiresAnHTTPSOriginWhenHTTPSIsEnabled(t *testing.T) {
	config := httpsBase(t) + "worker-api-url: http://172.17.0.1:9090\n"
	_, faults := readConfig([]byte(config))
	if len(faults) != 1 || faults[0].Field != "worker-api-url" {
		t.Fatalf("http:// worker-api-url accepted with https enabled: %+v", faults)
	}
	config = httpsBase(t) + "worker-api-url: https://172.17.0.1:9090\n"
	_, faults = readConfig([]byte(config))
	if len(faults) != 0 {
		t.Fatalf("https:// worker-api-url refused: %+v", faults)
	}
}

func TestConfig_RejectsSeparateContainerAddress(t *testing.T) {
	_, faults := readConfig([]byte(wholeConfig + "\ncontainer-address: project.example:8080"))
	if len(faults) != 1 || faults[0].Field != "container-address" {
		t.Fatalf("obsolete address accepted: %+v", faults)
	}
}

func TestConfig_RequiresAPIURLWithWildcardBind(t *testing.T) {
	for _, listen := range []string{":8080", "0.0.0.0:8080", "[::]:8080"} {
		config := strings.Replace(wholeConfig, "api-url: http://172.17.0.1:8080\n", "", 1)
		config = strings.Replace(config, "listen: 127.0.0.1:8080", "listen: '"+listen+"'", 1)
		got, faults := readConfig([]byte(config))
		if len(faults) != 1 || faults[0].Field != "api-url" || got.APIURL != "" || (len(got.Listen) != 1 || got.Listen[0] != listen) {
			t.Fatalf("listen %q: %+v faults=%+v", listen, got, faults)
		}
	}
}
