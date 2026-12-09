package store

import (
	"maps"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
)

// cut is a word whose last letter, two bytes long, is cut after its first byte, as mrwatch cut a note at 200 bytes
// (Q846).
const cut, repaired = "coup\xc3", "coup\uFFFD"

// TestPutRepairsUTF8: a message whose strings are not all UTF-8 is journaled and stored, each broken byte sequence
// replaced by U+FFFD, in the message itself too; protobuf refused it before, and the write failed.
func TestPutRepairsUTF8(t *testing.T) {
	t.Parallel()
	s := open(t)
	q := &planv1.Question{
		Id: NewID(), WishId: NewID(), Code: "Q1", Text: "caf\xc3\xa9 " + cut, Options: []string{"ok", cut},
		Rounds: []*planv1.Round{{Note: cut}},
	}
	err := s.Tx(t.Context(), func(tx *Tx) error {
		if err := tx.Journal("test", "/test.v1.TestService/Put", q); err != nil {
			return err
		}
		return tx.Put(q)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Get[*planv1.Question](t.Context(), s, q.GetId())
	if err != nil {
		t.Fatal(err)
	}
	want := &planv1.Question{
		Id: q.GetId(), WishId: q.GetWishId(), Code: "Q1", Text: "caf\xc3\xa9 " + repaired, Options: []string{"ok", repaired},
		Rounds: []*planv1.Round{{Note: repaired}},
	}
	if !proto.Equal(got, want) {
		t.Errorf("stored %v\nwant %v", got, want)
	}
	if !proto.Equal(q, want) {
		t.Errorf("the message put is %v, want it repaired as stored", q)
	}
}

// TestRepairUTF8: map keys and values are repaired too, and the fields repaired are named; a valid message is left as
// it is.
func TestRepairUTF8(t *testing.T) {
	t.Parallel()
	m := &planv1.WishPush{Forgotten: map[string]string{"main": cut, cut: "abc"}}
	fields := repairUTF8(m.ProtoReflect())
	if want := map[string]string{"main": repaired, repaired: "abc"}; !maps.Equal(m.GetForgotten(), want) {
		t.Errorf("forgotten = %q, want %q", m.GetForgotten(), want)
	}
	if want := []string{"plan.v1.WishPush.forgotten"}; !slices.Equal(fields, want) {
		t.Errorf("repaired %q, want %q", fields, want)
	}
	// Keys that repair to one, or to a key held already: no value is lost, a valid key keeps its name.
	r := "\uFFFD"
	m = &planv1.WishPush{Forgotten: map[string]string{"\xff": "one", "\xfe": "two", r: "\xfd"}}
	repairUTF8(m.ProtoReflect())
	if want := map[string]string{r: r, r + " (2)": "two", r + " (3)": "one"}; !maps.Equal(m.GetForgotten(), want) {
		t.Errorf("forgotten = %q, want %q", m.GetForgotten(), want)
	}
	valid := &planv1.Question{Text: "caf\xc3\xa9", Options: []string{"a"}, Rounds: []*planv1.Round{{Note: "b"}}}
	before := proto.CloneOf(valid)
	if fields := repairUTF8(valid.ProtoReflect()); len(fields) != 0 || !proto.Equal(valid, before) {
		t.Errorf("a valid message was repaired: %q, %v", fields, valid)
	}
}
