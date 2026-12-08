package reporting

import (
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestUsageTotals_LargeMeasurementsDoNotBreakJSON(t *testing.T) {
	sum := newAccumulation()
	for range 2 {
		if err := sum.add(UsageRecord{UsageReport: protocol.UsageReport{Usage: protocol.Usage{Counts: map[string]float64{"large": 1e308, "small": 0.0000000000001, "decimal": 0.1}}}}); err != nil {
			t.Fatal(err)
		}
	}
	got := sum.result()
	if got.Counts["large"] != "2"+strings.Repeat("0", 308) || got.Counts["small"] != "0.0000000000002" || got.Counts["decimal"] != "0.2" {
		t.Fatalf("incorrect totals: %+v", got.Counts)
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatalf("legitimate measurements poisoned response: %v", err)
	}
}
