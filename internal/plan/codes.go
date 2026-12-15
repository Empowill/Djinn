package plan

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"connectrpc.com/connect"
)

// series is a series of codes: its letter, how many digits its numbers have at least, the last one it gives, and what
// a code of it names.
type series struct {
	letter string
	digits int
	last   int
	what   string
}

// The series of codes: the questions, tasks, azimas and tilasms of a wish, and the comments of a tilasm (W1962). The
// questions and the work go to 100,000: they grow with every day of a wish, one read of them costs a second or two
// there, and a wish that has used them is mute. The others end at 10,000, as they multiply: each tilasm by the
// questions and tasks it is matched with and by its comments, each azima by its line in the brief, and the comments of
// a tilasm leave for its page, and for the Djinn, in one message (W1971). An end is raised without pain, and never
// lowered once a wish holds codes past it. The protos' patterns spell them too, as no constant reaches them:
// TestCodePatterns holds them to it.
var (
	questionSeries = series{"Q", 2, 100000, "question"}
	workSeries     = series{"W", 1, 100000, "task"}
	azimaSeries    = series{"T", 1, 10000, "azima"}
	tilasmSeries   = series{"L", 2, 10000, "tilasm"}
	commentSeries  = series{"C", 1, 10000, "comment"}
)

// The codes as a person or an agent types them, any case.
var (
	questionCode = regexp.MustCompile(`^[Qq]([0-9]{2,5}|100000)$`)
	tilasmCode   = regexp.MustCompile(`^[Ll]([0-9]{2,4}|10000)$`)
	taskCode     = regexp.MustCompile(`^([Ww]([0-9]{1,5}|100000)|[Tt]([0-9]{1,4}|10000))$`)
)

// IsTaskCode tells whether s is the code of a task or an azima, any case: W12, T07.
func IsTaskCode(s string) bool { return taskCode.MatchString(s) }

// taskSeries is the series of the tasks' codes lettered letter: the azimas' for T, the work's for any other.
func taskSeries(letter string) series {
	if letter == azimaSeries.letter {
		return azimaSeries
	}
	s := workSeries
	s.letter = letter
	return s
}

// number is the number of a code of the series, any case: 12 for W12. 0 for the code of another series, none, or one
// past its last, which a plan file or an import may have given and which takes no code of the series.
func (s series) number(code string) int {
	var n int
	if _, err := fmt.Sscanf(strings.ToUpper(code), s.letter+"%d", &n); err != nil || n > s.last {
		return 0
	}
	return n
}

// next is the code after the highest of codes. Refused once the series is at its last: owner names whose codes they
// are, "this wish".
func (s series) next(codes []string, owner string) (string, error) {
	last := 0
	for _, c := range codes {
		last = max(last, s.number(c))
	}
	if last >= s.last {
		return "", connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("%s has used its %d %s codes", owner, s.last, s.what))
	}
	return fmt.Sprintf("%s%0*d", s.letter, s.digits, last+1), nil
}

// CompareCodes orders codes as a person reads them: by letter, then by number, T2 before T10, Q999 before Q1000.
func CompareCodes(a, b string) int {
	split := func(s string) (string, int) {
		i := strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' })
		if i < 0 {
			return strings.ToUpper(s), -1
		}
		n, err := strconv.Atoi(s[i:])
		if err != nil {
			return strings.ToUpper(s), -1
		}
		return strings.ToUpper(s[:i]), n
	}
	pa, na := split(a)
	pb, nb := split(b)
	return cmp.Or(strings.Compare(pa, pb), cmp.Compare(na, nb), strings.Compare(a, b))
}
