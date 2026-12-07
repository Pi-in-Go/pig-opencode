package frontend

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type fuzzysortOracle struct {
	Generator string `json:"generator"`
	Singles   []struct {
		Query   string  `json:"query"`
		Target  string  `json:"target"`
		Matched bool    `json:"matched"`
		Score   float64 `json:"score"`
		Indexes []int   `json:"indexes"`
	} `json:"singles"`
	Orders []struct {
		Name      string   `json:"name"`
		Query     string   `json:"query"`
		Threshold float64  `json:"threshold"`
		Targets   []string `json:"targets"`
		Expected  []struct {
			Target  string  `json:"target"`
			Score   float64 `json:"score"`
			Indexes []int   `json:"indexes"`
		} `json:"expected"`
	} `json:"orders"`
}

func TestFuzzysortMatchesUpstreamV310Oracle(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "fuzzysort_v3.1.0.json"))
	if err != nil {
		t.Fatalf("read oracle fixture: %v", err)
	}
	var oracle fuzzysortOracle
	if err := json.Unmarshal(raw, &oracle); err != nil {
		t.Fatalf("decode oracle fixture: %v", err)
	}
	if len(oracle.Singles) < 60 {
		t.Fatalf("expected >= 60 single oracle cases, got %d", len(oracle.Singles))
	}

	for _, tc := range oracle.Singles {
		score, idxs, ok := fuzzysortSingleDetail(tc.Query, tc.Target)
		if ok != tc.Matched {
			t.Errorf("fuzzysort(%q, %q): matched=%v, want %v", tc.Query, tc.Target, ok, tc.Matched)
			continue
		}
		if !ok {
			continue
		}
		if math.Abs(score-tc.Score) > 1e-9 {
			t.Errorf("fuzzysort(%q, %q): score=%.12f, want %.12f", tc.Query, tc.Target, score, tc.Score)
		}
		if !reflect.DeepEqual(idxs, tc.Indexes) {
			t.Errorf("fuzzysort(%q, %q): indexes=%v, want %v", tc.Query, tc.Target, idxs, tc.Indexes)
		}
	}

	for _, grp := range oracle.Orders {
		type hit struct {
			target string
			score  float64
			idxs   []int
		}
		var hits []hit
		for _, tgt := range grp.Targets {
			sc, idxs, ok := fuzzysortSingleDetail(grp.Query, tgt)
			if !ok {
				continue
			}
			if grp.Threshold > 0 && sc < grp.Threshold {
				continue
			}
			hits = append(hits, hit{target: tgt, score: sc, idxs: idxs})
		}
		sort.SliceStable(hits, func(i, j int) bool {
			return hits[i].score > hits[j].score
		})
		if len(hits) != len(grp.Expected) {
			t.Errorf("order %s (%q): got %d hits, want %d", grp.Name, grp.Query, len(hits), len(grp.Expected))
			continue
		}
		for i, want := range grp.Expected {
			got := hits[i]
			if math.Abs(got.score-want.Score) > 1e-9 {
				t.Errorf("order %s[%d] (%q): score=%.12f, want %.12f (target %q)", grp.Name, i, got.target, got.score, want.Score, want.Target)
				continue
			}
			if got.target != want.Target {
				// Exact ties may appear in heap pop order in JS fuzzysort; verify target exists with identical score.
				foundTie := false
				for _, other := range grp.Expected {
					if other.Target == got.target && math.Abs(other.Score-got.score) <= 1e-9 {
						foundTie = true
						break
					}
				}
				if !foundTie {
					t.Errorf("order %s[%d]: target=%q (score=%.6f), want %q (score=%.6f)", grp.Name, i, got.target, got.score, want.Target, want.Score)
				}
			}
			if got.target == want.Target && !reflect.DeepEqual(got.idxs, want.Indexes) {
				t.Errorf("order %s[%d] (%q): indexes=%v, want %v", grp.Name, i, got.target, got.idxs, want.Indexes)
			}
		}
	}
}

func TestFuzzysortPortBodiesIdenticalAcrossModules(t *testing.T) {
	otherPath := filepath.Join("..", "..", "..", "components", "pig-opencode", "extensions", "pig-opencode", "fuzzysort.go")
	otherRaw, err := os.ReadFile(otherPath)
	if err != nil {
		t.Skipf("extension module fuzzysort.go not present at %s: %v", otherPath, err)
	}
	thisRaw, err := os.ReadFile("fuzzysort.go")
	if err != nil {
		t.Fatalf("read frontend fuzzysort.go: %v", err)
	}
	stripPkg := func(s string) string {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			return s[idx+1:]
		}
		return s
	}
	if stripPkg(string(thisRaw)) != stripPkg(string(otherRaw)) {
		t.Fatalf("frontend/fuzzysort.go and extensions/pig-opencode/fuzzysort.go bodies diverged; keep them identical apart from the package clause")
	}
}
