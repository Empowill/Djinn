package dictation

import "math"

// The segmenter cuts speech by the energy of the sound, in frames of 20 ms at 16 kHz. Adapted from the developer's
// own live dictation (game_test, dictee-live/moteur/decoupage.py, W164): the noise floor follows only the frames
// close to it (under floorFollow times the floor); a guard lifts it when the noise rises at once (no frame of the
// last floorWindow seconds close to it: the floor becomes their minimum). A frame is speech when its energy is above
// threshold times the floor, and above minThreshold.
const (
	sampleRate   = 16000
	frameSeconds = 0.02
	threshold    = 4.0
	minThreshold = 0.004
	floorFollow  = 1.5
	floorWindow  = 2.0
	// silenceEnd seconds of silence end an utterance.
	silenceEnd = 0.5
	// After speculate seconds of silence, the final text is computed already: it is the final if the silence lasts.
	speculate = 0.2
	// An utterance longer than maxUtterance seconds is cut.
	maxUtterance = 15.0
)

type segmentKind int

const (
	// segStart: speech starts at at (the start of its first frame).
	segStart segmentKind = iota
	// segSilence: speech has been silent for speculate seconds; end is the end of its last spoken frame.
	segSilence
	// segResume: speech starts again after a segSilence: the speculated text is stale.
	segResume
	// segEnd: the utterance from start to end is over.
	segEnd
)

// segment is an event of the segmenter, in samples since the start of the stream.
type segment struct {
	kind       segmentKind
	at         int
	start, end int
}

type segmenter struct {
	frame    int
	rest     []float32
	total    int
	floor    float64
	hasFloor bool
	window   []float64
	frames   int
	speaking bool
	start    int
	last     int
	silenced bool
}

func newSegmenter() *segmenter {
	return &segmenter{
		frame:  int(math.Round(frameSeconds * sampleRate)),
		window: make([]float64, int(math.Round(floorWindow/frameSeconds))),
	}
}

// push reads samples at 16 kHz and returns the events they bring.
func (s *segmenter) push(samples []float32) []segment {
	var out []segment
	buf := append(s.rest, samples...)
	base := s.total - len(s.rest)
	s.total += len(samples)
	t := s.frame
	i := 0
	for ; i+t <= len(buf); i += t {
		var sum float64
		for _, x := range buf[i : i+t] {
			sum += float64(x) * float64(x)
		}
		rms := math.Sqrt(sum / float64(t))
		frameEnd := base + i + t
		if !s.hasFloor {
			s.floor, s.hasFloor = rms, true
		}
		spoken := rms > math.Max(minThreshold, s.floor*threshold)
		s.window[s.frames%len(s.window)] = rms
		s.frames++
		if rms < s.floor*floorFollow {
			s.floor = s.floor*0.95 + rms*0.05
		} else if s.frames >= len(s.window) {
			low := s.window[0]
			for _, v := range s.window[1:] {
				low = math.Min(low, v)
			}
			if low > s.floor*floorFollow {
				s.floor = low
			}
		}
		switch {
		case spoken:
			if !s.speaking {
				s.speaking = true
				s.start = frameEnd - t
				out = append(out, segment{kind: segStart, at: s.start})
			} else if s.silenced {
				out = append(out, segment{kind: segResume, at: frameEnd})
			}
			s.silenced = false
			s.last = frameEnd
		case s.speaking:
			quiet := float64(frameEnd-s.last) / sampleRate
			if !s.silenced && quiet >= speculate {
				s.silenced = true
				out = append(out, segment{kind: segSilence, at: frameEnd, end: s.last})
			}
			if quiet >= silenceEnd {
				out = append(out, segment{kind: segEnd, start: s.start, end: s.last})
				s.speaking, s.silenced = false, false
			}
		}
		if s.speaking && float64(frameEnd-s.start)/sampleRate >= maxUtterance {
			s.last = frameEnd
			out = append(out, segment{kind: segEnd, start: s.start, end: s.last})
			s.speaking, s.silenced = false, false
		}
	}
	s.rest = append(s.rest[:0:0], buf[i:]...)
	return out
}

// finish ends the stream: the utterance under way, if any, ends.
func (s *segmenter) finish() []segment {
	if !s.speaking {
		return nil
	}
	s.speaking, s.silenced = false, false
	return []segment{{kind: segEnd, start: s.start, end: s.last}}
}
