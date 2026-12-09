package store

import (
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/empowill/djinn/internal/logx"
)

// marshal is the stored form of m. Protobuf refuses a string that is not UTF-8, and what a process printed may be cut
// in the middle of a character (a watcher's command, Q846): m's broken strings are repaired then, in m itself, each
// broken byte sequence becoming U+FFFD, so that what Djinn hands out after the write (the event a stream gives the
// window) is what it stored. A valid message is marshaled once, untouched.
func marshal(m proto.Message) ([]byte, error) {
	opts := proto.MarshalOptions{Deterministic: true}
	b, err := opts.Marshal(m)
	if err == nil {
		return b, nil
	}
	fields := repairUTF8(m.ProtoReflect())
	if len(fields) == 0 {
		return nil, err
	}
	logx.L().Warn("strings not in UTF-8 repaired", "message", m.ProtoReflect().Descriptor().FullName(),
		"fields", strings.Join(fields, " "))
	return opts.Marshal(m)
}

// repairUTF8 replaces each string of m that is not UTF-8, in its fields, lists and maps and in the messages they hold,
// with its valid form. It gives the full names of the fields it repaired.
func repairUTF8(m protoreflect.Message) []string {
	var repaired []string
	var set []func() // A field is changed after Range, which a change during it may confuse.
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		fixed := false
		switch {
		case fd.IsList():
			list := v.List()
			for i := range list.Len() {
				if fd.Kind() == protoreflect.StringKind {
					if s, ok := validString(list.Get(i).String()); !ok {
						list.Set(i, protoreflect.ValueOfString(s))
						fixed = true
					}
				} else if isMessage(fd) {
					repaired = append(repaired, repairUTF8(list.Get(i).Message())...)
				}
			}
		case fd.IsMap():
			fixed = repairMap(fd, v.Map(), &repaired)
		case fd.Kind() == protoreflect.StringKind:
			if s, ok := validString(v.String()); !ok {
				set = append(set, func() { m.Set(fd, protoreflect.ValueOfString(s)) })
				fixed = true
			}
		case isMessage(fd):
			repaired = append(repaired, repairUTF8(v.Message())...)
		}
		if fixed {
			repaired = append(repaired, string(fd.FullName()))
		}
		return true
	})
	for _, f := range set {
		f()
	}
	return repaired
}

// repairMap repairs the strings of a map field: its keys, its values, and the messages it holds. It says whether a
// key or a value of its own was repaired.
func repairMap(fd protoreflect.FieldDescriptor, mp protoreflect.Map, repaired *[]string) bool {
	type entry struct {
		old protoreflect.MapKey
		key protoreflect.MapKey
		val protoreflect.Value
	}
	var changed []entry
	mp.Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
		e, fixed := entry{old: k, key: k, val: v}, false
		if fd.MapKey().Kind() == protoreflect.StringKind {
			if s, ok := validString(k.String()); !ok {
				e.key, fixed = protoreflect.ValueOfString(s).MapKey(), true
			}
		}
		switch {
		case fd.MapValue().Kind() == protoreflect.StringKind:
			if s, ok := validString(v.String()); !ok {
				e.val, fixed = protoreflect.ValueOfString(s), true
			}
		case isMessage(fd.MapValue()):
			*repaired = append(*repaired, repairUTF8(v.Message())...)
		}
		if fixed {
			changed = append(changed, e)
		}
		return true
	})
	for _, e := range changed {
		mp.Clear(e.old)
		mp.Set(e.key, e.val)
	}
	return len(changed) > 0
}

func isMessage(fd protoreflect.FieldDescriptor) bool {
	return fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind
}

// validString is s with each broken byte sequence replaced by U+FFFD, and whether s was valid already.
func validString(s string) (string, bool) {
	if utf8.ValidString(s) {
		return s, true
	}
	return strings.ToValidUTF8(s, string(utf8.RuneError)), false
}
