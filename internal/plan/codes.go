package plan

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"connectrpc.com/connect"
)

// LastCode is the last number of every series of codes: the questions (Q), tasks (W), azimas (T) and tilasms (L) of a
// wish, and the comments (C) of a tilasm. One bound for all: the questions and tilasms once ended at 999, and a wish
// that had used them could ask no more (W1962). A request's patterns in the protos spell it too, as no constant
// reaches them: TestCodePatterns holds them to it.
const LastCode = 100000

// The number of a code, in a pattern: questions and tilasms have two digits or more, Q01, the others one or more, W1.
const (
	paddedNumber = `([0-9]{2,5}|100000)`
	plainNumber  = `([0-9]{1,5}|100000)`
)

// The codes as a person or an agent types them, any case.
var (
	questionCode = regexp.MustCompile(`^[Qq]` + paddedNumber + `$`)
	tilasmCode   = regexp.MustCompile(`^[Ll]` + paddedNumber + `$`)
	taskCode     = regexp.MustCompile(`^[WwTt]` + plainNumber + `$`)
)

// IsTaskCode tells whether s is the code of a task or an azima, any case: W12, T07.
func IsTaskCode(s string) bool { return taskCode.MatchString(s) }

// codeNumber is the number of a code lettered letter, any case: 12 for W12. 0 for the code of another series, none, or
// one past LastCode, which a plan file or an import may have given and which takes no code of the series.
func codeNumber(code, letter string) int {
	var n int
	if _, err := fmt.Sscanf(strings.ToUpper(code), letter+"%d", &n); err != nil || n > LastCode {
		return 0
	}
	return n
}

// nextCode is the code after the highest of codes lettered letter, its number on width digits at least. Refused once
// the series is at LastCode: owner names whose codes they are ("this wish"), what what they name ("question").
func nextCode(codes []string, letter string, width int, owner, what string) (string, error) {
	last := 0
	for _, c := range codes {
		last = max(last, codeNumber(c, letter))
	}
	if last >= LastCode {
		return "", connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("%s has used its %d %s codes", owner, LastCode, what))
	}
	return fmt.Sprintf("%s%0*d", letter, width, last+1), nil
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
