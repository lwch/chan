package chanlun

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestAnalyzeValidation(t *testing.T) {
	tests := []Candle{
		{Open: 2, High: 1, Low: 0, Close: 1},
		{Open: 1, High: 2, Low: 0, Close: -1},
		{Open: 1, High: 0, Low: 2, Close: 1},
		{Open: 1, High: math.NaN(), Low: 0, Close: 1},
		{Open: 1, High: math.Inf(1), Low: 0, Close: 1},
	}
	for _, c := range tests {
		if _, err := Analyze([]Candle{c}); err == nil {
			t.Errorf("expected error for %+v", c)
		}
	}
	if result, err := Analyze(nil); err != nil || len(result.Strokes) != 0 || len(result.Segments) != 0 || len(result.Centers) != 0 || len(result.StrokeCenters) != 0 {
		t.Fatalf("empty input: %+v, %v", result, err)
	}
}

func TestNormalizeContainment(t *testing.T) {
	candles := []Candle{
		{High: 3, Low: 1},
		{High: 4, Low: 2},
		{High: 3.5, Low: 2.5},
		{High: 2, Low: 1},
		{High: 1.8, Low: 1.2},
	}
	got := normalize(candles)
	want := []bar{
		{high: 3, low: 1, highIndex: 0, lowIndex: 0},
		{high: 4, low: 2.5, highIndex: 1, lowIndex: 2},
		{high: 1.8, low: 1, highIndex: 4, lowIndex: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestStrictStrokes(t *testing.T) {
	prices := []float64{5, 4, 3, 4, 5, 6, 7, 6, 5, 4, 3, 4}
	candles := make([]Candle, len(prices))
	for i, p := range prices {
		candles[i] = Candle{Date: time.Date(2024, time.January, i+1, 0, 0, 0, 0, time.UTC), Open: p, High: p + 1, Low: p, Close: p}
	}
	got, err := Analyze(candles)
	if err != nil {
		t.Fatal(err)
	}
	want := []Stroke{
		{Up, Point{2, 3}, Point{6, 8}},
		{Down, Point{6, 8}, Point{10, 3}},
	}
	if !reflect.DeepEqual(got.Strokes, want) {
		t.Fatalf("strokes: got %+v, want %+v", got.Strokes, want)
	}

	short := []fractal{{Point{1, 0}, 1, false}, {Point{4, 10}, 4, true}}
	if got := makeStrokes(short); len(got) != 0 {
		t.Fatalf("fractal spacing 3 must not make a stroke: %+v", got)
	}
}

func TestStrokeReversalInvalidatedByNewExtreme(t *testing.T) {
	fs := []fractal{
		{Point{1, 2}, 1, false}, {Point{5, 10}, 5, true},
		{Point{9, 4}, 9, false}, {Point{11, 12}, 11, true},
		{Point{15, 3}, 15, false},
	}
	want := []Stroke{{Up, Point{1, 2}, Point{11, 12}}, {Down, Point{11, 12}, Point{15, 3}}}
	if got := makeStrokes(fs); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestStrokeCannotIgnoreEarlierExtreme(t *testing.T) {
	fs := []fractal{
		{Point{1, 0}, 1, false}, {Point{3, 10}, 3, true},
		{Point{5, 9}, 5, true}, {Point{7, 11}, 7, true},
	}
	want := []Stroke{{Up, Point{1, 0}, Point{7, 11}}}
	if got := makeStrokes(fs); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func strokesFromPrices(prices ...float64) []Stroke {
	result := make([]Stroke, 0, len(prices)-1)
	for i := 1; i < len(prices); i++ {
		d := Up
		if prices[i] < prices[i-1] {
			d = Down
		}
		result = append(result, Stroke{d, Point{i - 1, prices[i-1]}, Point{i, prices[i]}})
	}
	return result
}

func TestSegmentWithoutGap(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 5, 12, 7, 9, 4)
	got := makeSegments(strokes)
	want := []Segment{{Up, Point{0, 0}, Point{3, 12}, 0, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got := makeSegments(strokes[:5]); len(got) != 0 {
		t.Fatalf("unconfirmed segment: %+v", got)
	}
}

func TestSegmentSkipsInvalidInitialStart(t *testing.T) {
	for _, sign := range []float64{1, -1} {
		prices := []float64{10, 0, 11, -1, 13, 5, 14, 7, 9, 4}
		for i := range prices {
			prices[i] *= sign
		}
		strokes := strokesFromPrices(prices...)
		got := makeSegments(strokes)
		if len(got) == 0 || got[0].StartStroke != 3 || got[0].EndStroke != 5 {
			t.Fatalf("sign %v: initial invalidated starts were not skipped: %+v", sign, got)
		}
	}
}

func TestSegmentDoesNotSkipUnconfirmedValidStart(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 5, 12, 7, 9)
	if got := makeSegments(strokes); len(got) != 0 {
		t.Fatalf("unconfirmed start must not be skipped: %+v", got)
	}
}

func TestSegmentStartBreakAfterConfirmation(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 5, 12, 7, 9, 4, 11, -1)
	got := makeSegments(strokes)
	if len(got) == 0 || got[0].StartStroke != 0 || got[0].EndStroke != 2 {
		t.Fatalf("later price action must not discard an already confirmed start: %+v", got)
	}
}

func TestSegmentStartBreakSplitsShanghai(t *testing.T) {
	prices := []float64{
		3723.85, 3448.44, 3708.94, 3356.56, 3500.29, 3023.30, 3290.26, 2863.65,
		3424.84, 3155.19, 3296, 2934.09, 3099.92, 2885.09, 3226.08, 3031.54,
		3310.49, 3216.99, 3396.17, 3229.45, 3418.95, 3168.57, 3276.55, 3144.25,
		3322.13, 2923.51, 3089.77, 2882.02, 2976.27, 2635.09, 3090.05, 2984.12,
		3174.27, 2904.04, 2986.24, 2689.70, 3674.40, 3167.74, 3509.82, 3227.36,
		3494.87, 3346.47, 3418.95, 3140.98, 3439.05, 3040.69, 3313.51, 3277.55,
		3417.31, 3332.49, 3888.60, 3732.84, 4025.70, 3922.58, 4034.08, 3816.58,
		3936.31, 3815.84, 4190.87, 4002.78, 4197.23, 3794.68, 4258.86, 3927.85,
		4175.35, 3741.11, 3995.18, 3455.04,
	}
	for _, sign := range []float64{1, -1} {
		values := make([]float64, len(prices))
		for i, price := range prices {
			values[i] = sign * price
		}
		strokes := strokesFromPrices(values...)
		got := makeSegments(strokes)
		want := [][2]int{{0, 6}, {7, 7}, {8, 28}, {29, 35}}
		if len(got) < len(want) {
			t.Fatalf("sign %v: missing split segments: %+v", sign, got)
		}
		for i, span := range want {
			if got[i].StartStroke != span[0] || got[i].EndStroke != span[1] {
				t.Fatalf("sign %v: segment %d has wrong endpoints: %+v", sign, i, got[i])
			}
		}
		short := makeSegments(strokes[:29])
		if len(short) != 1 {
			t.Fatalf("sign %v: split confirmed before reverse fractal: %+v", sign, short)
		}
	}
}

func TestSegmentExtendsAcrossUnconfirmedReversal(t *testing.T) {
	prices := []float64{
		3587.03, 3062.74, 3335.99, 3091.46, 3220.84, 3041.62, 3219.74, 2691.02,
		2915.30, 2653.11, 2827.34, 2449.20, 2676.48, 2590.21, 2703.51, 2440.91,
		3288.45, 2838.38, 2956.78, 2822.19, 3048.48, 2879.69, 2965.63, 2733.92,
		3042.93, 2857.32, 3127.17, 2685.27, 3058.90, 2878.54, 3074.26, 2646.80,
		2854.96, 2758.25, 2914.28, 2802.47, 3456.97, 3174.66, 3456.72, 3220.54,
		3350.59, 3208.03, 3361.83, 3209.91, 3465.73, 3325.17, 3637.10, 3446.55,
		3731.69, 3328.31, 3478.14, 3344.97, 3495.91, 3373.09, 3497.12, 3384.70,
		3629.29, 3503.18, 3614.36, 3485.05, 3576.47, 3312.72, 3544.09, 3394.97,
		3723.85, 3448.44, 3708.94, 3356.56, 3500.29, 3023.30, 3290.26, 2863.65,
	}
	for _, sign := range []float64{1, -1} {
		values := make([]float64, len(prices))
		for i, price := range prices {
			values[i] = sign * price
		}
		strokes := strokesFromPrices(values...)
		short := makeSegments(strokes[:15])
		if len(short) != 0 {
			t.Fatalf("sign %v: invalidated segment must not remain confirmed: %+v", sign, short)
		}
		got := makeSegments(strokes)
		if len(got) < 2 || got[0].StartStroke != 0 || got[0].EndStroke != 14 ||
			got[1].StartStroke != 15 {
			t.Fatalf("sign %v: unconfirmed reversal was not absorbed: %+v", sign, got)
		}
	}
}

func TestInvalidatedSegmentBecomesPending(t *testing.T) {
	prices := []float64{
		11864.11, 9865.87, 11560.35, 10202.23, 11134.55, 10460.20,
		10780.53, 9693.80, 11045.96, 9119.60, 9990.03, 9799.65,
		10418.44, 9987.41, 10295.40, 9950.14, 13806.69, 12677.44,
		13700.25, 12448.32, 13398.25, 12851.22, 14532.90, 13726.86,
		14536.08, 13169.25, 16207.75, 14681.64, 16374.02, 13068.56,
		14733.90, 9979.06,
	}
	for _, sign := range []float64{1, -1} {
		values := make([]float64, len(prices))
		for i, price := range prices {
			values[i] = sign * price
		}
		strokes := strokesFromPrices(values...)
		before := makeSegments(strokes[:15])
		if len(before) != 2 || before[1].StartStroke != 9 || before[1].EndStroke != 11 {
			t.Fatalf("sign %v: initial segment not confirmed: %+v", sign, before)
		}
		segments := makeSegments(strokes)
		if len(segments) != 1 || segments[0].StartStroke != 0 || segments[0].EndStroke != 8 {
			t.Fatalf("sign %v: invalidated segment retained: %+v", sign, segments)
		}
		start, end, ok := pendingSegment(strokes, segments)
		if !ok || start != strokes[9].Start || end != strokes[27].End {
			t.Fatalf("sign %v: pending extension: %v %+v -> %+v", sign, ok, start, end)
		}
	}
}

func TestSegmentConsecutiveStartBreaks(t *testing.T) {
	strokes := strokesFromPrices(
		1510.17, 1154.97, 1322.98, 1066.04, 1223.82, 1116.14, 1264.48, 1025.13,
		1241.83, 1110.08, 1262.62, 1175.55, 1422.97, 1323.52, 1404.04, 1296.99,
		1362.99, 1043.02, 1190.88, 1072.42, 1264.39, 1192.07, 1263.71, 1191.55,
		1300.15, 1104.50, 1174.42, 1064.17, 1179.65, 1150.82, 1210.10, 1047.83,
		1756.18, 1471.50, 1658.69, 1546.83, 1695.64, 1341.05, 1762.82, 1596.07,
		1858.26, 1695.53, 1953.33, 1888.24, 2114.52,
	)
	got := makeSegments(strokes)
	want := [][2]int{{0, 6}, {7, 11}, {12, 16}}
	if len(got) < len(want) {
		t.Fatalf("consecutive breaks were not resolved: %+v", got)
	}
	for i, span := range want {
		if got[i].StartStroke != span[0] || got[i].EndStroke != span[1] {
			t.Fatalf("segment %d has wrong endpoints: %+v", i, got[i])
		}
	}
}

func TestSegmentInvalidatedSplitDoesNotRepeat(t *testing.T) {
	tests := []struct {
		prices []float64
		spans  [][2]int
	}{
		{
			[]float64{
				121, 111, 113, 94, 101, 85, 97, 83, 102, 84, 86, 74, 86, 68,
				74, 70, 89, 86, 103, 97, 99, 94, 96, 90, 110, 93, 96, 89, 105,
				92, 106, 102, 115, 96, 101, 94, 100, 97, 104, 97, 116, 97, 105,
				86, 97, 86, 87, 83, 94, 78, 92, 74, 77, 64, 67, 58, 71, 57, 64,
				48, 52, 40, 44, 30, 40, 30, 42, 37, 48, 35, 55, 35, 53, 51,
			},
			[][2]int{{0, 12}, {13, 39}, {40, 62}},
		},
		{
			[]float64{
				100, 115, 99, 109, 107, 116, 108, 109, 100, 111, 98, 103, 98,
				115, 114, 125, 112, 118, 101, 118, 108, 128, 122, 129, 125, 139,
				137, 152, 136, 139, 119, 137, 120, 134, 120, 124, 120, 126, 114,
				129, 119, 138, 129, 130, 117, 122, 114, 133, 129, 143,
			},
			nil,
		},
	}
	for _, tt := range tests {
		for _, sign := range []float64{1, -1} {
			values := make([]float64, len(tt.prices))
			for i, price := range tt.prices {
				values[i] = sign * price
			}
			got := makeSegments(strokesFromPrices(values...))
			if len(got) != len(tt.spans) {
				t.Fatalf("sign %v: got segments %+v, want spans %+v", sign, got, tt.spans)
			}
			for i, span := range tt.spans {
				if got[i].StartStroke != span[0] || got[i].EndStroke != span[1] {
					t.Fatalf("sign %v: segment %d has wrong endpoints: %+v", sign, i, got[i])
				}
			}
		}
	}
}

func TestSegmentFeatureContainment(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 5, 12, 7, 11, 8, 10, 4)
	if got := makeSegments(strokes[:7]); len(got) != 0 {
		t.Fatalf("contained feature must not confirm a fractal: %+v", got)
	}
	got := makeSegments(strokes)
	if len(got) == 0 || got[0].EndStroke != 2 {
		t.Fatalf("unexpected segment after feature containment: %+v", got)
	}
}

func TestSegmentGapRequiresReverseFractal(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 5, 13, 11, 12, 8, 10, 9, 11)
	if got := makeSegments(strokes[:6]); len(got) != 0 {
		t.Fatalf("gap without reverse fractal: %+v", got)
	}
	got := makeSegments(strokes)
	if len(got) == 0 || got[0].StartStroke != 0 || got[0].EndStroke != 2 {
		t.Fatalf("gap with reverse fractal: %+v", got)
	}
	invalidated := strokesFromPrices(0, 10, 5, 13, 11, 12, 8, 14, 9, 11)
	if got := makeSegments(invalidated); len(got) != 0 && got[0].EndStroke == 2 {
		t.Fatalf("new high must invalidate the candidate: %+v", got)
	}
}

func TestDownSegmentAndGap(t *testing.T) {
	strokes := strokesFromPrices(0, -10, -5, -12, -7, -9, -4)
	got := makeSegments(strokes)
	want := []Segment{{Down, Point{0, 0}, Point{3, -12}, 0, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	gap := strokesFromPrices(0, -10, -5, -13, -11, -12, -8, -10, -9, -11)
	if got := makeSegments(gap[:6]); len(got) != 0 {
		t.Fatalf("gap without reverse fractal: %+v", got)
	}
	got = makeSegments(gap)
	if len(got) == 0 || got[0].Direction != Down || got[0].EndStroke != 2 {
		t.Fatalf("gap with reverse fractal: %+v", got)
	}
}

func TestSegmentCenter(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 4, 9, 5, 11, 1, -2)
	segments := make([]Segment, len(strokes))
	for i, s := range strokes {
		segments[i] = Segment{Direction: s.Direction, Start: s.Start, End: s.End}
	}

	want := []Center{{Low: 4, High: 9, StartSegment: 0, EndSegment: 5, Start: Point{0, 0}, End: Point{6, 1}}}
	if got := makeCenters(segments); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	touching := []Segment{
		{Start: Point{Price: 0}, End: Point{Price: 2}},
		{Start: Point{Price: 2}, End: Point{Price: 4}},
		{Start: Point{Price: 4}, End: Point{Price: 2}},
	}
	if got := makeCenters(touching); len(got) != 0 {
		t.Fatalf("touching at a single price must not form a center: %+v", got)
	}
}

func TestStrokeCenters(t *testing.T) {
	strokes := strokesFromPrices(0, 10, 4, 9, 5, 11, 1, -2, 0, -1, 1)
	want := []StrokeCenter{
		{Low: 4, High: 9, StartStroke: 0, EndStroke: 5, Start: Point{0, 0}, End: Point{6, 1}},
		{Low: -1, High: 0, StartStroke: 6, EndStroke: 9, Start: Point{6, 1}, End: Point{10, 1}},
	}
	if got := makeStrokeCenters(strokes); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got := makeStrokeCenters(strokes[:2]); len(got) != 0 {
		t.Fatalf("two strokes must not form a center: %+v", got)
	}
	touching := strokesFromPrices(0, 2, 4, 2)
	if got := makeStrokeCenters(touching); len(got) != 0 {
		t.Fatalf("touching at a single price must not form a center: %+v", got)
	}
}

func TestAnalyzeEndToEnd(t *testing.T) {
	turns := []float64{0, 10, 5, 12, 7, 9, 4, 8, 2, 6, 3, 7, 4, 6, 3}
	prices := []float64{1, turns[0]}
	for i := 1; i < len(turns); i++ {
		for step := 1; step <= 4; step++ {
			prices = append(prices, turns[i-1]+(turns[i]-turns[i-1])*float64(step)/4)
		}
	}
	prices = append(prices, turns[len(turns)-1]+1)
	candles := make([]Candle, len(prices))
	for i, p := range prices {
		candles[i] = Candle{Open: p, High: p + 0.1, Low: p - 0.1, Close: p}
	}
	early, err := Analyze(candles[:27])
	if err != nil || len(early.Strokes) != 6 || len(early.Centers) != 0 || len(early.StrokeCenters) != 1 {
		t.Fatalf("stroke center without segment center: %+v, %v", early, err)
	}
	if c := early.StrokeCenters[0]; math.Abs(c.Low-4.9) > 1e-9 || math.Abs(c.High-10.1) > 1e-9 ||
		c.StartStroke != 0 || c.EndStroke != 5 {
		t.Fatalf("unexpected early stroke center: %+v", c)
	}
	got, err := Analyze(candles)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Strokes) != 14 || len(got.Segments) != 3 || len(got.Centers) != 1 {
		t.Fatalf("unexpected structures: strokes=%+v segments=%+v centers=%+v", got.Strokes, got.Segments, got.Centers)
	}
	center := got.Centers[0]
	if math.Abs(center.Low-1.9) > 1e-9 || math.Abs(center.High-7.1) > 1e-9 || center.StartSegment != 0 || center.EndSegment != 2 {
		t.Fatalf("unexpected center: %+v", center)
	}
	if len(got.StrokeCenters) != 1 {
		t.Fatalf("unexpected stroke centers: %+v", got.StrokeCenters)
	}
	strokeCenter := got.StrokeCenters[0]
	if math.Abs(strokeCenter.Low-4.9) > 1e-9 || math.Abs(strokeCenter.High-10.1) > 1e-9 ||
		strokeCenter.StartStroke != 0 || strokeCenter.EndStroke != 13 ||
		strokeCenter.Start != got.Strokes[0].Start || strokeCenter.End != got.Strokes[13].End {
		t.Fatalf("unexpected stroke center: %+v", strokeCenter)
	}
}
