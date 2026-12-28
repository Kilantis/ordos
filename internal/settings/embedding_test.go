package settings

import "testing"

func TestReadConfig_EmbeddingThreads(t *testing.T) {
	for value, want := range map[string]int{"": 1, "\nembedding:\n  threads: 2\n": 2} {
		settings, faults := readConfig([]byte(wholeConfig + value))
		if len(faults) != 0 || settings.Embedding.Threads != want {
			t.Fatalf("%q: %+v %v, want %d threads", value, settings.Embedding, faults, want)
		}
	}
	for _, value := range []string{"0", "-1", "257", "many"} {
		if _, faults := readConfig([]byte(wholeConfig + "\nembedding:\n  threads: " + value + "\n")); len(faults) != 1 {
			t.Fatalf("invalid thread limit %s: %v", value, faults)
		}
	}
}
