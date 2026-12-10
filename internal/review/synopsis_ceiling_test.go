package review

import "testing"

func TestDescribingCeiling(t *testing.T) {
	cases := []struct {
		name   string
		budget float64
		worst  float64
		want   float64
	}{
		{"unset keeps the worst case", 0, 0.05, 0.05},
		{"a larger budget raises it", 0.25, 0.05, 0.25},
		{"a smaller budget never lowers it", 0.01, 0.05, 0.05},
	}
	for _, c := range cases {
		o := Options{Describing: Endpoint{MaxCostUSD: c.budget}}
		if got := o.describingCeiling(c.worst); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMaxCostAloneDoesNotMoveTheCall(t *testing.T) {
	o := Options{Model: "m", Describing: Endpoint{MaxCostUSD: 0.25}}
	if o.Describing.set() {
		t.Fatal("a budget alone must not name a different endpoint")
	}
	if got := o.describing().Model; got != "m" {
		t.Fatalf("model moved to %q", got)
	}
}
