package hooks

import "testing"

func TestProof_RejectsUnusableHeaderNames(t *testing.T) {
	for _, header := range []string{"X-Token", "X Token", "X:Token", "X-Token\r\nOther", "X-Jetón"} {
		t.Run(header, func(t *testing.T) {
			var refusal Refusal
			checkProof(&refusal, "proof", Proof{Type: ProofToken, Header: header, Secret: "secret"})
			if header == "X-Token" {
				if err := refusal.err(); err != nil {
					t.Fatal(err)
				}
				return
			}
			if len(refusal.Faults) != 1 || refusal.Faults[0].Field != "proof.header" {
				t.Fatalf("invalid header refusal = %+v", refusal.Faults)
			}
		})
	}
}
