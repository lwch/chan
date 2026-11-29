// Package chanlun computes Chan-style strokes, segments, and centers.
package chanlun

import (
	"fmt"
	"math"
	"time"
)

// Candle is an OHLC bar. Date is optional; bars must be supplied in chronological order.
type Candle struct {
	Date                   time.Time
	Open, High, Low, Close float64
}

// Direction is the direction of a stroke or segment.
type Direction int

const (
	Up   Direction = 1
	Down Direction = -1
)

// Point identifies a price extremum in the input candles.
type Point struct {
	Index int
	Price float64
}

// Stroke joins alternating confirmed fractals. The final stroke can extend to
// the latest extreme in its direction while it is still forming.
type Stroke struct {
	Direction  Direction
	Start, End Point
}

// Segment is a confirmed segment of consecutive strokes. Stroke indexes are inclusive.
// A start breach can produce a segment consisting of a single stroke.
type Segment struct {
	Direction              Direction
	Start, End             Point
	StartStroke, EndStroke int
}

// Center is the overlap of the first three segments, extended by later
// segments that intersect that original overlap. Segment indexes are inclusive.
type Center struct {
	Low, High                float64
	StartSegment, EndSegment int
	Start, End               Point
}

// StrokeCenter is the overlap of the first three strokes, extended by later
// strokes that intersect that original overlap. Stroke indexes are inclusive.
type StrokeCenter struct {
	Low, High              float64
	StartStroke, EndStroke int
	Start, End             Point
}

// Result contains confirmed structures. The final stroke can extend to the
// latest directional extreme and may change when more candles are supplied.
type Result struct {
	Strokes       []Stroke
	Segments      []Segment
	Centers       []Center
	StrokeCenters []StrokeCenter
}

// Analyze validates OHLC data and calculates its structures.
// Input order is used as time order; Date is not used to sort or validate bars.
func Analyze(candles []Candle) (Result, error) {
	for i, c := range candles {
		if !finite(c.Open) || !finite(c.High) || !finite(c.Low) || !finite(c.Close) {
			return Result{}, fmt.Errorf("candle %d: prices must be finite", i)
		}
		if c.High < c.Low || c.Open < c.Low || c.Open > c.High || c.Close < c.Low || c.Close > c.High {
			return Result{}, fmt.Errorf("candle %d: invalid OHLC range", i)
		}
	}
	strokes := makeStrokes(fractals(normalize(candles)))
	extendLastStroke(candles, strokes)
	segments := makeSegments(strokes)
	return Result{
		Strokes: strokes, Segments: segments, Centers: makeCenters(segments),
		StrokeCenters: makeStrokeCenters(strokes),
	}, nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type bar struct {
	high, low           float64
	highIndex, lowIndex int
}

func contains(a, b bar) bool {
	return (a.high >= b.high && a.low <= b.low) || (b.high >= a.high && b.low <= a.low)
}

func merge(a, b bar, direction Direction) bar {
	if direction == Up {
		if b.high > a.high {
			a.high, a.highIndex = b.high, b.highIndex
		}
		if b.low > a.low {
			a.low, a.lowIndex = b.low, b.lowIndex
		}
	} else {
		if b.high < a.high {
			a.high, a.highIndex = b.high, b.highIndex
		}
		if b.low < a.low {
			a.low, a.lowIndex = b.low, b.lowIndex
		}
	}
	return a
}

func normalize(candles []Candle) []bar {
	var bars []bar
	direction := Up
	for i, c := range candles {
		next := bar{high: c.High, low: c.Low, highIndex: i, lowIndex: i}
		if len(bars) == 0 {
			bars = append(bars, next)
			continue
		}
		last := &bars[len(bars)-1]
		if contains(*last, next) {
			*last = merge(*last, next, direction)
			continue
		}
		if next.high > last.high {
			direction = Up
		} else {
			direction = Down
		}
		bars = append(bars, next)
	}
	return bars
}

type fractal struct {
	point Point
	bar   int
	top   bool
}

func fractals(bars []bar) []fractal {
	var result []fractal
	for i := 1; i+1 < len(bars); i++ {
		a, b, c := bars[i-1], bars[i], bars[i+1]
		if b.high > a.high && b.high > c.high && b.low > a.low && b.low > c.low {
			result = append(result, fractal{Point{b.highIndex, b.high}, i, true})
		} else if b.low < a.low && b.low < c.low && b.high < a.high && b.high < c.high {
			result = append(result, fractal{Point{b.lowIndex, b.low}, i, false})
		}
	}
	return result
}

func moreExtreme(a, b fractal) bool {
	if a.top {
		return a.point.Price > b.point.Price
	}
	return a.point.Price < b.point.Price
}

func makeStrokes(fs []fractal) []Stroke {
	var pivots []fractal
	var pending fractal
	hasPending := false
	for _, f := range fs {
		// A new extreme can invalidate the preceding reversal.
		for len(pivots) >= 2 && f.bar-pivots[len(pivots)-1].bar < 4 &&
			f.top == pivots[len(pivots)-2].top && moreExtreme(f, pivots[len(pivots)-2]) {
			pivots = pivots[:len(pivots)-1]
			hasPending = false
		}
		if len(pivots) == 0 {
			pivots = append(pivots, f)
			hasPending = false
			continue
		}
		last := &pivots[len(pivots)-1]
		if last.top == f.top {
			if moreExtreme(f, *last) {
				*last = f
				hasPending = false
			}
			continue
		}
		if !hasPending || moreExtreme(f, pending) {
			pending, hasPending = f, true
		}
		if moreExtreme(pending, f) || f.bar-last.bar < 4 || (last.top && f.point.Price >= last.point.Price) || (!last.top && f.point.Price <= last.point.Price) {
			continue
		}
		pivots = append(pivots, f)
		hasPending = false
	}
	var result []Stroke
	for i := 1; i < len(pivots); i++ {
		direction := Up
		if pivots[i-1].top {
			direction = Down
		}
		result = append(result, Stroke{direction, pivots[i-1].point, pivots[i].point})
	}
	return result
}

func extendLastStroke(candles []Candle, strokes []Stroke) {
	if len(strokes) == 0 {
		return
	}
	last := &strokes[len(strokes)-1]
	if last.End.Index < 0 || last.End.Index >= len(candles)-1 {
		return
	}
	extreme := last.End
	for i := last.End.Index + 1; i < len(candles); i++ {
		if last.Direction == Down && candles[i].Low < extreme.Price {
			extreme = Point{Index: i, Price: candles[i].Low}
		} else if last.Direction == Up && candles[i].High > extreme.Price {
			extreme = Point{Index: i, Price: candles[i].High}
		}
	}
	last.End = extreme
}
