package settings

import (
	"reflect"
	"strings"
	"testing"
)

func TestConfig_ListenAddresses(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        []string
	}{
		{"single", "127.0.0.1:8080", []string{"127.0.0.1:8080"}},
		{"multiple", "[127.0.0.1:8080, '192.0.2.10:8080', '[::1]:8080']", []string{"127.0.0.1:8080", "192.0.2.10:8080", "[::1]:8080"}},
		{"empty", "[]", nil},
		{"blank item", "[127.0.0.1:8080, '']", nil},
		{"duplicate", "[127.0.0.1:8080, 127.0.0.1:8080]", nil},
		{"mapping", "{host: localhost}", nil},
		{"nested list", "[[127.0.0.1:8080]]", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := strings.Replace(wholeConfig, "listen: 127.0.0.1:8080", "listen: "+tc.value, 1)
			got, faults := readConfig([]byte(config))
			if tc.want == nil {
				if len(faults) == 0 || !strings.HasPrefix(faults[0].Field, "listen") {
					t.Fatalf("want listen fault, got %v", faults)
				}
			} else if len(faults) != 0 || !reflect.DeepEqual(got.Listen, tc.want) {
				t.Fatalf("listen = %v, faults = %v; want %v", got.Listen, faults, tc.want)
			}
		})
	}
}
