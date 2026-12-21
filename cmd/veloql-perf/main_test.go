package main

import "testing"

// A run fails only when a metric is worse than its baseline allows. A target
// that is not met is information.
func TestReportFailsOnlyOnRegression(t *testing.T) {
	base := map[string]metric{
		"latency": {Name: "latency", Value: 20, Tolerance: 0.5},
		"allocs":  {Name: "allocs", Value: 0, Slack: 0.5},
		"cost":    {Name: "cost", Value: 100, Tolerance: 0.1},
	}
	cases := []struct {
		name string
		in   []metric
		want int
	}{
		{"target unmet but at baseline", []metric{{Name: "latency", Value: 20, Budget: 12, Tolerance: 0.5}}, 0},
		{"inside tolerance", []metric{{Name: "latency", Value: 29.9}}, 0},
		{"beyond tolerance", []metric{{Name: "latency", Value: 30.1}}, 1},
		{"better than baseline", []metric{{Name: "latency", Value: 2, Budget: 12}}, 0},
		{"zero allocation baseline, still zero", []metric{{Name: "allocs", Value: 0}}, 0},
		{"zero allocation baseline, one allocation", []metric{{Name: "allocs", Value: 1}}, 1},
		{"a metric with no baseline", []metric{{Name: "new", Value: 5}}, 0},
		{"two regressions", []metric{{Name: "cost", Value: 111}, {Name: "latency", Value: 31}}, 2},
	}
	for _, c := range cases {
		if got := report(c.in, base); got != c.want {
			t.Errorf("%s: %d regressions, want %d", c.name, got, c.want)
		}
	}
}
