package plan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/store"
)

// putCoded stores entities with codes of their own, as years of work would have left them.
func putCoded(t *testing.T, s *store.Store, entities ...proto.Message) {
	t.Helper()
	if err := s.Tx(t.Context(), func(tx *store.Tx) error {
		for _, e := range entities {
			if err := tx.Journal(actor, "test/coded", e); err != nil {
				return err
			}
			if err := tx.Put(e); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestCodesGoToLastCode: a wish whose questions had reached Q999 was mute, Djinn refusing any new one (W1962). Each
// series of codes goes on past its former end, to LastCode, the last code given; the one after is refused.
func TestCodesGoToLastCode(t *testing.T) {
	t.Parallel()
	for _, series := range []struct {
		name  string
		last  int // where the series once ended
		width int
		// put stores the one coded code in a wish of its own, and next makes the one after and says its code.
		put  func(wish, tilasm, code string) proto.Message
		next func(t *testing.T, c clients, wish, tilasm string) (string, error)
	}{
		{"Q", 999, 2,
			func(wish, _, code string) proto.Message {
				return &planv1.Question{Id: store.NewID(), WishId: wish, Code: code, Text: "Which store?"}
			},
			func(t *testing.T, c clients, wish, _ string) (string, error) {
				res, err := c.questions.Ask(t.Context(), connect.NewRequest(&planv1.QuestionServiceAskRequest{WishId: wish, Text: "And now?"}))
				if err != nil {
					return "", err
				}
				return res.Msg.GetQuestion().GetCode(), nil
			}},
		{"L", 999, 2,
			func(wish, _, code string) proto.Message {
				return &planv1.Tilasm{Id: store.NewID(), WishId: wish, Code: code, Title: "The lamp"}
			},
			func(t *testing.T, c clients, wish, _ string) (string, error) {
				return nextTilasmCode(t.Context(), c.store, wish)
			}},
		{"C", 9999, 1,
			func(wish, tilasm, code string) proto.Message {
				return &planv1.TilasmComment{Id: store.NewID(), WishId: wish, TilasmId: tilasm, Code: code, Text: "Say so."}
			},
			func(t *testing.T, c clients, _, tilasm string) (string, error) {
				res, err := c.tilasms.PutComment(t.Context(), connect.NewRequest(&planv1.TilasmServicePutCommentRequest{TilasmId: tilasm, Text: "Again."}))
				if err != nil {
					return "", err
				}
				return res.Msg.GetComment().GetCode(), nil
			}},
		{"W", 9999, 1,
			func(wish, _, code string) proto.Message {
				return &planv1.Task{Id: store.NewID(), WishId: wish, Code: code, Title: "Rub the lamp"}
			},
			func(t *testing.T, c clients, wish, _ string) (string, error) {
				return NextTaskNumber(t.Context(), c.store, wish, "W")
			}},
		{"T", 9999, 1,
			func(wish, _, code string) proto.Message {
				return &planv1.Task{Id: store.NewID(), WishId: wish, Code: code, Title: "The lamp", Kind: planv1.TaskKind_TASK_KIND_AZIMA}
			},
			func(t *testing.T, c clients, wish, _ string) (string, error) {
				return NextTaskNumber(t.Context(), c.store, wish, "T")
			}},
	} {
		t.Run(series.name, func(t *testing.T) {
			t.Parallel()
			c := serve(t)
			for _, tc := range []struct {
				stored int
				want   string // "" when refused
			}{
				{0, fmt.Sprintf("%s%0*d", series.name, series.width, 1)},
				{series.last, fmt.Sprintf("%s%d", series.name, series.last+1)},
				{LastCode - 1, fmt.Sprintf("%s%d", series.name, LastCode)},
				{LastCode, ""},
			} {
				wish, tilasm := c.wish(t), &planv1.Tilasm{Id: store.NewID(), Title: "The lamp"}
				if series.name == "C" {
					tilasm.WishId, tilasm.Code = wish, "L01"
					putCoded(t, c.store, tilasm)
				}
				if tc.stored > 0 {
					putCoded(t, c.store, series.put(wish, tilasm.GetId(), fmt.Sprintf("%s%0*d", series.name, series.width, tc.stored)))
				}
				got, err := series.next(t, c, wish, tilasm.GetId())
				if tc.want == "" {
					if code(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "used its 100000 ") {
						t.Errorf("after %s%d: %q, %v; want resource_exhausted", series.name, tc.stored, got, err)
					}
					continue
				}
				if err != nil || got != tc.want {
					t.Errorf("after %s%d: %q, %v; want %s", series.name, tc.stored, got, err, tc.want)
				}
			}
		})
	}
}

// TestQuestionPastQ999: a question past Q999 is one like the others, found by its code, held by its code, listed after
// Q999, and carried to another machine.
func TestQuestionPastQ999(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := serve(t)
	wish := c.wish(t)
	putCoded(t, c.store, &planv1.Question{Id: store.NewID(), WishId: wish, Code: "Q999", Text: "Which store?"})
	asked := c.ask(t, wish, "sqlite", "files")
	if asked.GetCode() != "Q1000" {
		t.Fatalf("after Q999: %s, want Q1000", asked.GetCode())
	}
	res, err := c.questions.Answer(ctx, connect.NewRequest(&planv1.QuestionServiceAnswerRequest{
		Question: &planv1.QuestionRef{Ref: &planv1.QuestionRef_Code{Code: "Q1000"}}, Choice: planv1.Choice_CHOICE_A, WishId: wish,
	}))
	if err != nil || res.Msg.GetQuestion().GetId() != asked.GetId() {
		t.Errorf("answered by its code: %v, %v", res, err)
	}
	if got, err := Decision(ctx, c.store, wish, "q1000"); err != nil || got != "Q1000" {
		t.Errorf("as a decision: %q, %v", got, err)
	}
	if questions, tasks := SplitQuestions([]string{"W10000,Q1000", "Q100000 T07"}); !slices.Equal(questions, []string{"Q1000", "Q100000"}) ||
		!slices.Equal(tasks, []string{"W10000", "T07"}) {
		t.Errorf("after: questions %v, tasks %v", questions, tasks)
	}

	exp, err := c.wishes.Export(ctx, connect.NewRequest(&planv1.WishServiceExportRequest{WishId: wish, File: t.TempDir() + "/wish.json"}))
	if err != nil {
		t.Fatal(err)
	}
	other := serve(t)
	if _, err := other.wishes.Import(ctx, connect.NewRequest(&planv1.WishServiceImportRequest{File: exp.Msg.GetFile()})); err != nil {
		t.Fatal(err)
	}
	if next := other.ask(t, wish); next.GetCode() != "Q1001" {
		t.Errorf("after the import: %s, want Q1001", next.GetCode())
	}
}

// TestCodePatterns: each pattern of the protos that takes a code takes the series' last one, LastCode, and none past
// it: no constant reaches a proto, so a pattern kept narrower would refuse a code Djinn gave.
func TestCodePatterns(t *testing.T) {
	t.Parallel()
	patterns := map[string]bool{}
	var walk func(protoreflect.MessageDescriptors)
	walk = func(mds protoreflect.MessageDescriptors) {
		for i := range mds.Len() {
			walk(mds.Get(i).Messages())
			for j := range mds.Get(i).Fields().Len() {
				fd := mds.Get(i).Fields().Get(j)
				rules, ok := proto.GetExtension(fd.Options(), validate.E_Field).(*validate.FieldRules)
				if !ok {
					continue
				}
				for _, p := range []string{rules.GetString().GetPattern(), rules.GetRepeated().GetItems().GetString().GetPattern()} {
					if p != "" {
						patterns[p] = true
					}
				}
			}
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		walk(f.Messages())
		return true
	})
	found := map[string]int{}
	for p := range patterns {
		re := regexp.MustCompile(p)
		if re.MatchString("Z12") {
			continue // A name of any sort, not a code.
		}
		for _, letter := range []string{"Q", "W", "T", "L", "C"} {
			if !re.MatchString(letter + "12") {
				continue
			}
			found[letter]++
			for n, want := range map[int]bool{999: true, 1000: true, 9999: true, 10000: true, LastCode - 1: true, LastCode: true, LastCode + 1: false, 10 * LastCode: false} {
				if c := fmt.Sprintf("%s%d", letter, n); re.MatchString(c) != want {
					t.Errorf("%s takes %s: %v, want %v", p, c, !want, want)
				}
			}
		}
	}
	for _, letter := range []string{"Q", "W", "T", "L", "C"} {
		if found[letter] == 0 {
			t.Errorf("no pattern takes %s12: where do the protos name one?", letter)
		}
	}
}

func TestCompareCodes(t *testing.T) {
	t.Parallel()
	codes := []string{"T10", "W2", "T2", "t3", "T01", "W10", "Q1000", "Q101", "Q999", "Q100000", "Q100", "Q01"}
	slices.SortFunc(codes, CompareCodes)
	if want := []string{"Q01", "Q100", "Q101", "Q999", "Q1000", "Q100000", "T01", "T2", "t3", "T10", "W2", "W10"}; !slices.Equal(codes, want) {
		t.Errorf("%v, want %v", codes, want)
	}
}
