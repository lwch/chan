package chanlun

import "testing"

func TestStrokeStrengths(t *testing.T) {
	strokes := []Stroke{
		{Direction: Up, Start: Point{Index: 1, Price: 10}, End: Point{Index: 4, Price: 16.5}},
		{Direction: Down, Start: Point{Index: 4, Price: 16.5}, End: Point{Index: 8, Price: 12}},
	}
	got := strokeStrengths(strokes)
	if len(got) != 2 {
		t.Fatalf("unexpected count: %d", len(got))
	}
	if got[0].Change != 6.5 || got[0].Magnitude != 6.5 || got[0].Direction != Up {
		t.Fatalf("first stroke strength mismatch: %+v", got[0])
	}
	if got[1].Change != -4.5 || got[1].Magnitude != 4.5 || got[1].Direction != Down {
		t.Fatalf("second stroke strength mismatch: %+v", got[1])
	}
}

func TestSegmentStrengths(t *testing.T) {
	segments := []Segment{
		{Direction: Up, Start: Point{Index: 1, Price: 10}, End: Point{Index: 8, Price: 16.5}},
		{Direction: Down, Start: Point{Index: 8, Price: 16.5}, End: Point{Index: 20, Price: 12}},
	}
	got := segmentStrengths(segments)
	want := []StrokeStrength{
		{Direction: Up, Start: segments[0].Start, End: segments[0].End, Change: 6.5, Magnitude: 6.5},
		{Direction: Down, Start: segments[1].Start, End: segments[1].End, Change: -4.5, Magnitude: 4.5},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("segment strengths: got %+v, want %+v", got, want)
	}
	if len(segmentStrengths(nil)) != 0 {
		t.Fatal("empty segments must have no strengths")
	}
}
func TestFormatStrokeStrengthLabel(t *testing.T) {
	tests := []struct {
		name     string
		strength StrokeStrength
		want     string
	}{
		{name: "up", strength: StrokeStrength{Change: 12.345, Magnitude: 12.345}, want: "+12.35"},
		{name: "down", strength: StrokeStrength{Change: -0.01234, Magnitude: 0.01234}, want: "-0.01234"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatStrokeStrengthLabel(tt.strength); got != tt.want {
				t.Fatalf("format mismatch: got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStrokeDivergences(t *testing.T) {
	strengths := []StrokeStrength{
		{Direction: Up, End: Point{Index: 1, Price: 10}, Magnitude: 8},
		{Direction: Down, End: Point{Index: 2, Price: 4}, Magnitude: 6},
		{Direction: Up, End: Point{Index: 3, Price: 11}, Magnitude: 5}, // divergence
		{Direction: Down, End: Point{Index: 4, Price: 3}, Magnitude: 7},
		{Direction: Up, End: Point{Index: 5, Price: 12}, Magnitude: 6},  // no divergence
		{Direction: Down, End: Point{Index: 6, Price: 2}, Magnitude: 5}, // divergence
	}

	got := strokeDivergences(strengths)
	if len(got) != 2 {
		t.Fatalf("unexpected divergence count: %d", len(got))
	}
	if got[0].StrokeIndex != 2 || got[0].End.Index != 3 {
		t.Fatalf("unexpected first divergence: %+v", got[0])
	}
	if got[1].StrokeIndex != 5 || got[1].End.Index != 6 {
		t.Fatalf("unexpected second divergence: %+v", got[1])
	}
}

func TestSegmentDivergences(t *testing.T) {
	tests := []struct {
		name   string
		prices []float64
		want   bool
	}{
		{"upward divergence", []float64{0, 10, 6, 11}, true},
		{"downward divergence", []float64{10, 0, 4, -1}, true},
		{"equal strength", []float64{0, 10, 1, 11}, false},
		{"no new extreme", []float64{0, 10, 7, 9}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			segments := make([]Segment, 3)
			for i := range segments {
				direction := Up
				if tt.prices[i+1] < tt.prices[i] {
					direction = Down
				}
				segments[i] = Segment{Direction: direction,
					Start: Point{Index: i, Price: tt.prices[i]}, End: Point{Index: i + 1, Price: tt.prices[i+1]}}
			}
			got := segmentDivergences(segmentStrengths(segments))
			if (len(got) > 0) != tt.want || (tt.want && (got[0].SegmentIndex != 2 || got[0].End != segments[2].End)) {
				t.Fatalf("segment divergences: %+v", got)
			}
		})
	}
	if len(segmentDivergences(nil)) != 0 {
		t.Fatal("empty segments must have no divergences")
	}
}

func TestLastDivergence(t *testing.T) {
	tests := []struct {
		name   string
		prices []float64
		want   bool
	}{
		{"empty", nil, false},
		{"one stroke", []float64{0, 10}, false},
		{"two strokes", []float64{0, 10, 6}, false},
		{"upward divergence", []float64{0, 10, 6, 11}, true},
		{"downward divergence", []float64{10, 0, 4, -1}, true},
		{"equal strength", []float64{0, 10, 1, 11}, false},
		{"equal extreme", []float64{0, 10, 6, 10}, false},
		{"no new extreme", []float64{0, 10, 7, 9}, false},
		{"stronger move", []float64{0, 10, 0, 11}, false},
		{"only earlier stroke diverges", []float64{0, 10, 6, 11, 8}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var strokes []Stroke
			var segments []Segment
			for i := 0; i+1 < len(tt.prices); i++ {
				direction := Up
				if tt.prices[i+1] < tt.prices[i] {
					direction = Down
				}
				start, end := Point{Index: i, Price: tt.prices[i]}, Point{Index: i + 1, Price: tt.prices[i+1]}
				strokes = append(strokes, Stroke{Direction: direction, Start: start, End: end})
				segments = append(segments, Segment{Direction: direction, Start: start, End: end})
			}
			if got := IsLastStrokeDivergent(strokes); got != tt.want {
				t.Errorf("last stroke divergence = %v, want %v", got, tt.want)
			}
			if got := IsLastSegmentDivergent(segments); got != tt.want {
				t.Errorf("last segment divergence = %v, want %v", got, tt.want)
			}
		})
	}
}
