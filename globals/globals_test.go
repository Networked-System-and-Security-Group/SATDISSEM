package globals

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadContactSchedule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "contacts.json")
	schedule := `{
		"0-1": [[7, 12]],
		"2-1": [{"start": 3, "end": 9, "range_samples": [[3, 299.792458], [9, 899.377374]]}],
		"2-3": []
	}`
	if err := os.WriteFile(path, []byte(schedule), 0o600); err != nil {
		t.Fatal(err)
	}

	nodes, err := LoadDynamicTopologyFromFile(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 4 {
		t.Fatalf("loaded %d nodes, want 4", len(nodes))
	}
	groundContact := nodes[0].DynamicNeighbors[1][0]
	if groundContact.Start != 7 || groundContact.End != 12 {
		t.Fatalf("got ground window %g to %g s, want 7 to 12 s", groundContact.Start, groundContact.End)
	}
	if got := nodes[1].GetBandwidth(0); got != 25 {
		t.Errorf("got SGL bandwidth %g MB/s, want 25", got)
	}
	if got := nodes[2].GetBandwidth(1); got != 125 {
		t.Errorf("got ISL bandwidth %g MB/s, want 125", got)
	}
	if got := groundContact.PropagationDelay(8, true); got != 0.01 {
		t.Errorf("got SGL fallback %g s, want 0.01", got)
	}
	islContact := nodes[1].DynamicNeighbors[2][0]
	if got := islContact.PropagationDelay(6, false); math.Abs(got-0.002) > 1e-12 {
		t.Errorf("got interpolated ISL propagation %g s, want 0.002", got)
	}
}
