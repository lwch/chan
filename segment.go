package chanlun

import "math"

func bounds(s Stroke) (float64, float64) {
	return math.Min(s.Start.Price, s.End.Price), math.Max(s.Start.Price, s.End.Price)
}

// featureFractals reports reversal fractals of counter-direction strokes in
// their confirmation order. A merged feature retains the source of its extreme.
func featureFractals(strokes []Stroke, start int, direction Direction, visit func(end, confirmation int, gap bool) bool) {
	var features []bar
	mergeDirection := direction
	for i := start; i < len(strokes); i++ {
		if strokes[i].Direction == direction {
			continue
		}
		low, high := bounds(strokes[i])
		next := bar{high: high, low: low, highIndex: i, lowIndex: i}
		if len(features) > 0 {
			last := &features[len(features)-1]
			if contains(*last, next) {
				*last = merge(*last, next, mergeDirection)
				continue
			}
			if next.high > last.high {
				mergeDirection = Up
			} else {
				mergeDirection = Down
			}
		}
		features = append(features, next)
		if len(features) < 3 {
			continue
		}
		a, b, c := features[len(features)-3], features[len(features)-2], features[len(features)-1]
		if direction == Up && b.high > a.high && b.high > c.high && b.low > a.low && b.low > c.low {
			if visit(b.highIndex-1, i, a.high < b.low) {
				return
			}
		} else if direction == Down && b.low < a.low && b.low < c.low && b.high < a.high && b.high < c.high {
			if visit(b.lowIndex-1, i, a.low > b.high) {
				return
			}
		}
	}
}

func overlapsFirstThree(strokes []Stroke, start int) bool {
	if start+2 >= len(strokes) {
		return false
	}
	low, high := bounds(strokes[start])
	for i := start + 1; i <= start+2; i++ {
		l, h := bounds(strokes[i])
		low, high = math.Max(low, l), math.Min(high, h)
	}
	return low < high
}

func isExtreme(strokes []Stroke, start, end, through int, direction Direction) bool {
	price := strokes[end].End.Price
	for i := start; i <= through; i++ {
		low, high := bounds(strokes[i])
		if (direction == Up && high > price) || (direction == Down && low < price) {
			return false
		}
	}
	return true
}

func startBreak(strokes []Stroke, start, through int) int {
	price := strokes[start].Start.Price
	for i := start; i <= through; i++ {
		low, high := bounds(strokes[i])
		if (strokes[start].Direction == Up && low < price) ||
			(strokes[start].Direction == Down && high > price) {
			return i
		}
	}
	return -1
}

func findSegment(strokes []Stroke, start, minEnd int) (int, int, bool) {
	direction := strokes[start].Direction
	end, confirmed := -1, -1
	featureFractals(strokes, start+1, direction, func(candidate, confirmation int, gap bool) bool {
		if candidate < start+2 || candidate < minEnd || !isExtreme(strokes, start, candidate, confirmation, direction) {
			return false
		}
		if gap {
			reverseConfirmation := -1
			featureFractals(strokes, candidate+2, -direction, func(_ int, at int, _ bool) bool {
				reverseConfirmation = at
				return true
			})
			if reverseConfirmation < confirmation {
				return false
			}
			if !isExtreme(strokes, start, candidate, reverseConfirmation, direction) {
				return false
			}
			confirmation = reverseConfirmation
		}
		end = candidate
		confirmed = confirmation
		return true
	})
	return end, confirmed, end >= 0
}

func extremeBefore(strokes []Stroke, start, before int) int {
	end := start
	for i := start + 2; i < before; i += 2 {
		if (strokes[start].Direction == Up && strokes[i].End.Price > strokes[end].End.Price) ||
			(strokes[start].Direction == Down && strokes[i].End.Price < strokes[end].End.Price) {
			end = i
		}
	}
	return end
}

func hasFeatureFractalBefore(strokes []Stroke, start, before int) bool {
	found := false
	featureFractals(strokes[:before], start+1, strokes[start].Direction, func(end, _ int, _ bool) bool {
		found = end >= start+2
		return found
	})
	return found
}

func makeSegments(strokes []Stroke) []Segment {
	var result []Segment
	var pending []Segment
	var saved []Segment
	start := 0
	minEnd := 2
	for start+2 < len(strokes) {
		end, confirmation, ok := -1, -1, false
		if overlapsFirstThree(strokes, start) {
			end, confirmation, ok = findSegment(strokes, start, minEnd)
		}
		broken := startBreak(strokes, start, len(strokes)-1)
		if broken >= 0 && (!ok || broken <= confirmation) {
			if len(result) == 0 && len(saved) == 0 {
				start++
				minEnd = start + 2
				continue
			}
			// A later break can invalidate a pending split; never recreate that
			// split before the furthest break already being resolved.
			invalidatedSplit := minEnd > start+2 && broken < minEnd
			if invalidatedSplit && len(pending) == 0 && len(result) == 0 {
				break
			}
			if (invalidatedSplit || !hasFeatureFractalBefore(strokes, start, broken)) && (len(pending) > 0 || len(result) > 0) {
				// Keep the last confirmed result until an extended segment is confirmed.
				if len(saved) == 0 {
					saved = append([]Segment(nil), result...)
				}
				var previous Segment
				if len(pending) > 0 {
					previous = pending[len(pending)-1]
					pending = pending[:len(pending)-1]
				} else {
					previous = result[len(result)-1]
					result = result[:len(result)-1]
				}
				start = previous.StartStroke
				if broken > minEnd {
					minEnd = broken
				}
				continue
			}
			turn := extremeBefore(strokes, start, broken)
			pending = append(pending, Segment{
				Direction: strokes[start].Direction,
				Start:     strokes[start].Start, End: strokes[turn].End,
				StartStroke: start, EndStroke: turn,
			})
			start = turn + 1
			if broken > minEnd {
				minEnd = broken
			}
			continue
		}
		if !ok {
			if len(result) == 0 && len(saved) == 0 && !overlapsFirstThree(strokes, start) {
				start++
				minEnd = start + 2
				continue
			}
			break
		}
		result = append(result, pending...)
		pending = nil
		result = append(result, Segment{
			Direction: strokes[start].Direction,
			Start:     strokes[start].Start, End: strokes[end].End,
			StartStroke: start, EndStroke: end,
		})
		saved = nil
		start = end + 1
		minEnd = start + 2
	}
	if len(saved) > 0 {
		return saved
	}
	return result
}

type centerSpan struct {
	low, high   float64
	first, last int
	start, end  Point
}

func findCenterSpans[T any](items []T, points func(T) (Point, Point)) []centerSpan {
	var result []centerSpan
	for i := 0; i+2 < len(items); {
		low, high := math.Inf(-1), math.Inf(1)
		for j := i; j < i+3; j++ {
			start, end := points(items[j])
			low = math.Max(low, math.Min(start.Price, end.Price))
			high = math.Min(high, math.Max(start.Price, end.Price))
		}
		if low >= high {
			i++
			continue
		}
		end := i + 2
		for end+1 < len(items) {
			startPoint, endPoint := points(items[end+1])
			if math.Max(startPoint.Price, endPoint.Price) <= low || math.Min(startPoint.Price, endPoint.Price) >= high {
				break
			}
			end++
		}
		startPoint, _ := points(items[i])
		_, endPoint := points(items[end])
		result = append(result, centerSpan{low, high, i, end, startPoint, endPoint})
		i = end + 1
	}
	return result
}

func makeCenters(segments []Segment) []Center {
	spans := findCenterSpans(segments, func(s Segment) (Point, Point) { return s.Start, s.End })
	var result []Center
	for _, s := range spans {
		result = append(result, Center{
			Low: s.low, High: s.high, StartSegment: s.first, EndSegment: s.last,
			Start: s.start, End: s.end,
		})
	}
	return result
}

func makeStrokeCenters(strokes []Stroke) []StrokeCenter {
	spans := findCenterSpans(strokes, func(s Stroke) (Point, Point) { return s.Start, s.End })
	var result []StrokeCenter
	for _, s := range spans {
		result = append(result, StrokeCenter{
			Low: s.low, High: s.high, StartStroke: s.first, EndStroke: s.last,
			Start: s.start, End: s.end,
		})
	}
	return result
}
