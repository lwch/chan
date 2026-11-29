package chanlun

import (
	"math"
	"strconv"
)

// StrokeStrength describes the move size of a confirmed stroke or segment.
type StrokeStrength struct {
	Direction Direction
	Start     Point
	End       Point
	Change    float64
	Magnitude float64
}

// StrokeDivergence marks a same-direction new extreme with weaker strength.
type StrokeDivergence struct {
	StrokeIndex int
	End         Point
}

// SegmentDivergence marks a same-direction new extreme with weaker strength.
type SegmentDivergence struct {
	SegmentIndex int
	End          Point
}

// IsLastStrokeDivergent reports whether the last confirmed stroke makes a new
// extreme with a smaller price move than the preceding same-direction stroke.
// Strokes must be consecutive and ordered as returned by Analyze. It returns
// false when fewer than three strokes are available.
func IsLastStrokeDivergent(strokes []Stroke) bool {
	if len(strokes) < 3 {
		return false
	}
	current, previous := strokes[len(strokes)-1], strokes[len(strokes)-3]
	return isDivergent(
		movementStrength(current.Direction, current.Start, current.End),
		movementStrength(previous.Direction, previous.Start, previous.End),
	)
}

// IsLastSegmentDivergent reports whether the last confirmed segment makes a
// new extreme with a smaller price move than the preceding same-direction
// segment. Segments must be consecutive and ordered as returned by Analyze.
// It returns false when fewer than three segments are available.
func IsLastSegmentDivergent(segments []Segment) bool {
	if len(segments) < 3 {
		return false
	}
	current, previous := segments[len(segments)-1], segments[len(segments)-3]
	return isDivergent(
		movementStrength(current.Direction, current.Start, current.End),
		movementStrength(previous.Direction, previous.Start, previous.End),
	)
}

func strokeStrengths(strokes []Stroke) []StrokeStrength {
	result := make([]StrokeStrength, 0, len(strokes))
	for _, stroke := range strokes {
		result = append(result, movementStrength(stroke.Direction, stroke.Start, stroke.End))
	}
	return result
}

func segmentStrengths(segments []Segment) []StrokeStrength {
	result := make([]StrokeStrength, 0, len(segments))
	for _, segment := range segments {
		result = append(result, movementStrength(segment.Direction, segment.Start, segment.End))
	}
	return result
}

func movementStrength(direction Direction, start, end Point) StrokeStrength {
	change := end.Price - start.Price
	return StrokeStrength{Direction: direction, Start: start, End: end, Change: change, Magnitude: math.Abs(change)}
}

func formatStrokeStrengthLabel(strength StrokeStrength) string {
	if strength.Change < 0 {
		return "-" + strconv.FormatFloat(strength.Magnitude, 'g', 4, 64)
	}
	return "+" + strconv.FormatFloat(strength.Magnitude, 'g', 4, 64)
}

func strokeDivergences(strengths []StrokeStrength) []StrokeDivergence {
	result := make([]StrokeDivergence, 0)
	for _, i := range divergenceIndices(strengths) {
		result = append(result, StrokeDivergence{StrokeIndex: i, End: strengths[i].End})
	}
	return result
}

func segmentDivergences(strengths []StrokeStrength) []SegmentDivergence {
	result := make([]SegmentDivergence, 0)
	for _, i := range divergenceIndices(strengths) {
		result = append(result, SegmentDivergence{SegmentIndex: i, End: strengths[i].End})
	}
	return result
}

func divergenceIndices(strengths []StrokeStrength) []int {
	var result []int
	for i := 2; i < len(strengths); i++ {
		if isDivergent(strengths[i], strengths[i-2]) {
			result = append(result, i)
		}
	}
	return result
}

func isDivergent(current, previous StrokeStrength) bool {
	if current.Direction != previous.Direction {
		return false
	}
	newExtreme := (current.Direction == Up && current.End.Price > previous.End.Price) ||
		(current.Direction == Down && current.End.Price < previous.End.Price)
	return newExtreme && current.Magnitude < previous.Magnitude
}

func divergenceEndIndices(strengths []StrokeStrength) map[int]bool {
	result := make(map[int]bool)
	for _, i := range divergenceIndices(strengths) {
		result[strengths[i].End.Index] = true
	}
	return result
}
