package settings

import "testing"

func TestIndexSettings(t *testing.T) {
	settings, faults := readConfig([]byte(wholeConfig + "\ndata-directory: project-data\n"))
	if len(faults) != 0 || settings.Knowledge != (Index{IndexPath: "project-data/knowledge", SearchThreads: 2}) ||
		settings.Memory != (Index{IndexPath: "project-data/memory", SearchThreads: 2}) || settings.Embedding != (Embedding{Threads: 1}) {
		t.Fatalf("index defaults: %+v %+v %+v %v", settings.Knowledge, settings.Memory, settings.Embedding, faults)
	}
	settings, faults = readConfig([]byte(wholeConfig + "\nknowledge:\n  index-path: /srv/knowledge\n  search-threads: 4\nmemory:\n  index-path: /srv/memory\n  search-threads: 3\nembedding:\n  threads: 2\n"))
	if len(faults) != 0 || settings.Knowledge != (Index{IndexPath: "/srv/knowledge", SearchThreads: 4}) ||
		settings.Memory != (Index{IndexPath: "/srv/memory", SearchThreads: 3}) || settings.Embedding != (Embedding{Threads: 2}) {
		t.Fatalf("index overrides: %+v %+v %+v %v", settings.Knowledge, settings.Memory, settings.Embedding, faults)
	}
	for _, value := range []string{"0", "-1", "257", "many"} {
		if _, faults := readConfig([]byte(wholeConfig + "\nembedding:\n  threads: " + value + "\n")); len(faults) != 1 {
			t.Fatalf("invalid thread limit %s: %v", value, faults)
		}
	}
}
