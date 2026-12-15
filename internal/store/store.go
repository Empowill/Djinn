// Package store keeps the entities of Djinn in one SQLite database, by protobuf reflection: one table per message,
// its id as primary key, the fields it is searched by as columns, and the whole message as a binary payload. A
// field that is not searched by lives only in the payload, so adding one needs no migration.
//
// Every change goes through Tx, which writes the command that caused it to the journal in the same transaction.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/empowill/djinn/internal/logx"
)

// File is the database of the machine, in the data directory.
const File = "djinn.db"

var (
	// ErrNotFound is returned by Get when no entity has the id.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate is returned by Put when another entity has the same values in a unique group of fields.
	ErrDuplicate = errors.New("duplicate")
	// ErrUnmigrated is wrapped by the error of each use of an entity, the journal, the samples or the gate intervals
	// whose migration failed at Open: Djinn started without it, with a warning, never a stop (Q42).
	ErrUnmigrated = errors.New("not migrated at start")
)

// Store is the database. It is safe for concurrent use: transactions run one at a time.
type Store struct {
	db     *sql.DB
	tables map[protoreflect.FullName]*table
	// failed holds why the migration of a part failed at Open, by its name (part): written by migrate only.
	failed map[string]error

	hooksMu sync.RWMutex
	hooks   []func([]proto.Message)

	held logx.Held // the transaction that holds the one connection (Watch)
}

// OnCommit calls f after each committed transaction that changed entities, with what it put and deleted, in
// order; a deleted entity may hold its id only. f runs in the writer's goroutine, after the commit: it must be
// quick, and must neither keep nor change the messages.
func (s *Store) OnCommit(f func([]proto.Message)) {
	s.hooksMu.Lock()
	defer s.hooksMu.Unlock()
	s.hooks = append(s.hooks, f)
}

// Open opens the database file at path, creating it and its directory if needed, in WAL mode. An empty path
// opens a database in memory, for tests. The tables of entities are created, and the columns they lack added;
// nothing is ever dropped. A database of a newer Schema opens too, with a warning (schema.go). A step of the migration
// that fails is a warning too: the store opens without that part, whose every use returns ErrUnmigrated (Q42).
//
// Each entity is a message with a string id field. Its singular string fields named *_id are indexed, and each
// (djinn.v1.unique) option becomes a unique index, ignoring case on text.
func Open(ctx context.Context, path string, entities ...proto.Message) (*Store, error) {
	dsn := ":memory:"
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		// synchronous(FULL): a committed write survives a power cut, not only a crash of Djinn. Djinn writes
		// little, so one fsync per transaction costs nothing worth saving.
		q := url.Values{"_pragma": {"journal_mode(WAL)", "busy_timeout(5000)", "synchronous(" + durability() + ")"}}
		dsn = "file:" + filepath.ToSlash(path) + "?" + q.Encode()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: an in-memory database lives in it, and writes are serialized without SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, tables: map[protoreflect.FullName]*table{}}
	if err := s.migrate(ctx, path, entities); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// durability is how SQLite syncs a commit to the disk: FULL, an fsync per transaction, except in tests (go test, and
// the djinn processes they start with DJINN_TEST=1), where NORMAL leaves the fsync to the checkpoints. A commit still
// survives a crash of Djinn, which the tests kill; only a power cut, which no test makes, could lose the last ones.
// An fsync costs ~20 ms on a machine busy with workers: a test writing 400 events waited 8 s on them (W124).
func durability() string {
	if testing.Testing() || os.Getenv("DJINN_TEST") == "1" {
		return "NORMAL"
	}
	return "FULL"
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// The parts of the store that migrate apart from the entities, as their errors name them.
const (
	partJournal   = "the journal"
	partSamples   = "the samples"
	partIntervals = "the gate intervals"
)

// part names an entity as a part of the store.
func part(name protoreflect.FullName) string { return "entity " + string(name) }

// migrate makes each part of the store in a step of its own: the journal, the samples, the gate intervals, then each
// entity, its table, columns and indexes. A step that fails is undone alone, and is a warning: Djinn goes on, and
// only that part's uses fail, with ErrUnmigrated (usable). The next start tries it again. migrate returns an error only
// for an entity this Djinn defines wrong, which its tests catch, or a database that takes no transaction at all.
func (s *Store) migrate(ctx context.Context, path string, entities []proto.Message) error {
	names := map[string]bool{"command": true, "sample": true, "gate_interval": true, schemaTable: true}
	tables := make([]*table, len(entities))
	for i, e := range entities {
		t, err := newTable(e.ProtoReflect().Descriptor())
		if err != nil {
			return err
		}
		if names[t.name] {
			return fmt.Errorf("entity %s: table %s is taken", t.md.FullName(), t.name)
		}
		names[t.name] = true
		tables[i] = t
	}
	s.failed = map[string]error{}
	return s.tx(ctx, func(tx *sql.Tx) error {
		have := s.schema(ctx, tx, path)
		step := func(name string, fn func() error) {
			if err := savepoint(ctx, tx, fn); err != nil {
				s.failed[name] = err
				logx.L().Warn("database migration step failed: Djinn goes on without it, whose uses fail",
					"path", path, "part", name, "err", err)
			}
		}
		step(partJournal, func() error {
			if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS command (
				seq INTEGER PRIMARY KEY AUTOINCREMENT,
				id TEXT NOT NULL UNIQUE,
				actor TEXT NOT NULL,
				at TEXT NOT NULL,
				method TEXT NOT NULL,
				request BLOB NOT NULL
			)`); err != nil {
				return fmt.Errorf("create the journal: %w", err)
			}
			// The pages and exports read the commands of the API only, a few among the workers' events (CommandsOf).
			if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS command_method ON command (method)`); err != nil {
				return fmt.Errorf("index the journal: %w", err)
			}
			return nil
		})
		step(partSamples, func() error { return s.migrateSamples(ctx, tx) })
		step(partIntervals, func() error { return s.migrateIntervals(ctx, tx) })
		for i, t := range tables {
			delete(s.tables, t.md.FullName())
			step(part(t.md.FullName()), func() error {
				if err := t.create(ctx, tx, entities[i].ProtoReflect().Type()); err != nil {
					return err
				}
				s.tables[t.md.FullName()] = t
				return nil
			})
		}
		raise(ctx, tx, path, have)
		return nil
	})
}

// savepoint runs fn in a savepoint of tx: when fn fails, what it did is undone, and the transaction goes on.
func savepoint(ctx context.Context, tx *sql.Tx, fn func() error) error {
	if _, err := tx.ExecContext(ctx, `SAVEPOINT migrate_step`); err != nil {
		return err
	}
	err := fn()
	if err == nil {
		if _, err = tx.ExecContext(ctx, `RELEASE migrate_step`); err == nil {
			return nil
		}
	}
	// ROLLBACK TO undoes the step and keeps the savepoint open: RELEASE ends it.
	if _, rerr := tx.ExecContext(ctx, `ROLLBACK TO migrate_step`); rerr != nil {
		return errors.Join(err, fmt.Errorf("undo the step: %w", rerr))
	}
	if _, rerr := tx.ExecContext(ctx, `RELEASE migrate_step`); rerr != nil {
		return errors.Join(err, fmt.Errorf("end the step: %w", rerr))
	}
	return err
}

// usable returns nil when the part migrated at Open, and an error wrapping ErrUnmigrated, with why, when it failed.
func (s *Store) usable(name string) error {
	if err := s.failed[name]; err != nil {
		return fmt.Errorf("%s unavailable: %w: %w", name, ErrUnmigrated, err)
	}
	return nil
}

// Reader is the store or a transaction: what Get and List read from.
type Reader interface {
	query(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	table(md protoreflect.MessageDescriptor) (*table, error)
	usable(name string) error
}

// Counted is r counting in n the statements read through it: a test pins how many reads a path takes.
func Counted(r Reader, n *atomic.Int64) Reader { return &counted{r: r, n: n} }

type counted struct {
	r Reader
	n *atomic.Int64
}

func (c *counted) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.n.Add(1)
	return c.r.query(ctx, query, args...)
}

func (c *counted) table(md protoreflect.MessageDescriptor) (*table, error) { return c.r.table(md) }

func (c *counted) usable(name string) error { return c.r.usable(name) }

func (s *Store) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := s.db.QueryContext(ctx, query, args...)
	if took := time.Since(start); took > logx.Slow {
		// Waiting for the connection, or the query itself: its SQL, never its arguments.
		logx.L().Warn("database query slow", "took", took.Round(time.Millisecond), "sql", logx.Cut(query, 80))
	}
	return rows, err
}

func (s *Store) table(md protoreflect.MessageDescriptor) (*table, error) {
	if err := s.usable(part(md.FullName())); err != nil {
		return nil, err
	}
	t, ok := s.tables[md.FullName()]
	if !ok {
		return nil, fmt.Errorf("%s is not an entity of the store", md.FullName())
	}
	return t, nil
}

// Where filters List: each key is an indexed field, compared for equality, ignoring case on text.
type Where map[string]any

// Get returns the entity of type T with this id, or an error wrapping ErrNotFound.
func Get[T proto.Message](ctx context.Context, r Reader, id string) (T, error) {
	var zero T
	m := zero.ProtoReflect().Type().New().Interface().(T)
	if err := get(ctx, r, id, m); err != nil {
		return zero, err
	}
	return m, nil
}

// getManyChunk is how many ids GetMany asks in one statement, well under SQLite's limit on bound values.
const getManyChunk = 500

// GetMany returns the entities of type T with these ids, by id, in a statement per 500 ids where Get takes one per
// id: an id the store lacks is not in the map.
func GetMany[T proto.Message](ctx context.Context, r Reader, ids []string) (map[string]T, error) {
	var zero T
	mt := zero.ProtoReflect().Type()
	t, err := r.table(mt.Descriptor())
	if err != nil {
		return nil, err
	}
	out := make(map[string]T, len(ids))
	for chunk := range slices.Chunk(ids, getManyChunk) {
		if err := getChunk(ctx, r, t, mt, chunk, func(id string, m proto.Message) { out[id] = m.(T) }); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// getChunk calls add on the entities of t with these ids, in one statement.
func getChunk(
	ctx context.Context, r Reader, t *table, mt protoreflect.MessageType, ids []string, add func(string, proto.Message),
) error {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	marks := strings.Repeat("?,", len(ids))
	rows, err := r.query(ctx, `SELECT id, payload FROM `+quote(t.name)+` WHERE id IN (`+marks[:len(marks)-1]+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var payload []byte
		if err := rows.Scan(&id, &payload); err != nil {
			return err
		}
		m := mt.New().Interface()
		if err := proto.Unmarshal(payload, m); err != nil {
			return err
		}
		add(id, m)
	}
	return rows.Err()
}

// List returns the entities of type T that match where, oldest first: ids are UUIDv7, ordered by time.
func List[T proto.Message](ctx context.Context, r Reader, where Where) ([]T, error) {
	var zero T
	mt := zero.ProtoReflect().Type()
	var out []T
	err := list(ctx, r, mt, where, "id", func(m proto.Message) bool { out = append(out, m.(T)); return true })
	return out, err
}

// Values returns the indexed text field named field of the entities of type T that match where, in no order, the empty
// ones left out: read from the columns, through the index of a unique group of where's fields and field when there is
// one, where List reads and decodes every entity.
func Values[T proto.Message](ctx context.Context, r Reader, where Where, field string) ([]string, error) {
	var zero T
	mt := zero.ProtoReflect().Type()
	t, conds, args, err := conditions(r, mt, where)
	if err != nil {
		return nil, err
	}
	if fd := t.column(field); fd == nil || fd.Kind() != protoreflect.StringKind {
		return nil, fmt.Errorf("%s: %s is not an indexed text field", mt.Descriptor().Name(), field)
	}
	// The conditions of a unique group's index (table.unique), word for word: SQLite reads a partial index only for a
	// query that repeats them.
	for _, k := range append(slices.Sorted(maps.Keys(where)), field) {
		if t.column(k).Kind() == protoreflect.StringKind {
			conds = append(conds, quote(k)+" <> ''")
		}
	}
	rows, err := r.query(ctx, `SELECT `+quote(field)+` FROM `+quote(t.name)+` WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Each is List for a type known at run time only: it calls f on the entities of type mt that match where, oldest
// first, until f returns false.
func Each(ctx context.Context, r Reader, mt protoreflect.MessageType, where Where, f func(proto.Message) bool) error {
	return list(ctx, r, mt, where, "id", f)
}

// Indexed names the fields of md that a Where may hold, id first: its table's columns.
func Indexed(r Reader, md protoreflect.MessageDescriptor) ([]string, error) {
	t, err := r.table(md)
	if err != nil {
		return nil, err
	}
	names := []string{"id"}
	for _, fd := range t.columns {
		names = append(names, string(fd.Name()))
	}
	return names, nil
}

// After narrows a ListAfter to the entities whose indexed integer field Field is past From, and whose payload holds
// each of Contains: a filter on the encoded bytes that skips decoding the others, which the caller checks again
// once decoded, as an entity may hold the bytes elsewhere.
type After struct {
	Field    string
	From     int64
	Contains [][]byte
}

// ListAfter is List narrowed by after, in the order of its field: through an index on where's fields and after's,
// it reads only the entities past From, where List reads them all.
func ListAfter[T proto.Message](ctx context.Context, r Reader, where Where, after After) ([]T, error) {
	var zero T
	mt := zero.ProtoReflect().Type()
	var out []T
	err := listAfter(ctx, r, mt, where, after, func(m proto.Message) bool { out = append(out, m.(T)); return true })
	return out, err
}

// InSubset returns the entities of type T in its subset name (djinn.v1.subset) whose first field of the subset's order
// is among values, read through the subset's index: a statement per 500 values, which reads the subset's rows only,
// where a List with Where reads every row of each value. The entities of one value come in the subset's order.
func InSubset[T proto.Message](ctx context.Context, r Reader, name string, values []string) ([]T, error) {
	var zero T
	mt := zero.ProtoReflect().Type()
	t, err := r.table(mt.Descriptor())
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(t.subsets, func(s *subset) bool { return s.name == name })
	if i < 0 {
		return nil, fmt.Errorf("%s has no subset %q", mt.Descriptor().Name(), name)
	}
	sub := t.subsets[i]
	order := make([]string, len(sub.by))
	for i, f := range sub.by {
		order[i] = quote(f)
	}
	var out []T
	for chunk := range slices.Chunk(values, getManyChunk) {
		args := make([]any, len(chunk))
		for i, v := range chunk {
			args[i] = v
		}
		marks := strings.Repeat("?,", len(chunk))
		// INDEXED BY: without the statistics of ANALYZE, SQLite may prefer the index of the first field, which reads
		// every row of each value; this one holds the subset's rows only.
		q := `SELECT payload FROM ` + quote(t.name) + ` INDEXED BY ` + quote(sub.index(t)) + ` WHERE ` + order[0] +
			` IN (` + marks[:len(marks)-1] + `) AND ` + sub.where() + ` ORDER BY ` + strings.Join(order, ", ")
		rows, err := r.query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		err = decode(rows, mt, func(m proto.Message) bool {
			if sub.holds(m.ProtoReflect()) {
				out = append(out, m.(T))
			}
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Oldest calls f on the entities of type T that match where, the first written first, until f returns false: an
// entity put again keeps its place. Through the index on where's field, it reads no further than f asks.
func Oldest[T proto.Message](ctx context.Context, r Reader, where Where, f func(T) bool) error {
	var zero T
	return list(ctx, r, zero.ProtoReflect().Type(), where, "rowid", func(m proto.Message) bool { return f(m.(T)) })
}

// Latest calls f on the entities of type T that match where, the last written first, until f returns false: an entity
// put again keeps its place. It reads no further than f asks, where List reads everything.
func Latest[T proto.Message](ctx context.Context, r Reader, where Where, f func(T) bool) error {
	var zero T
	return list(ctx, r, zero.ProtoReflect().Type(), where, "rowid DESC", func(m proto.Message) bool { return f(m.(T)) })
}

func get(ctx context.Context, r Reader, id string, m proto.Message) error {
	md := m.ProtoReflect().Descriptor()
	t, err := r.table(md)
	if err != nil {
		return err
	}
	rows, err := r.query(ctx, `SELECT payload FROM `+quote(t.name)+` WHERE id = ?`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return fmt.Errorf("%s %s: %w", md.Name(), id, ErrNotFound)
	}
	var payload []byte
	if err := rows.Scan(&payload); err != nil {
		return err
	}
	return proto.Unmarshal(payload, m)
}

// list calls add on the entities of type mt that match where, in order (an ORDER BY clause), until add returns false.
func list(ctx context.Context, r Reader, mt protoreflect.MessageType, where Where, order string, add func(proto.Message) bool) error {
	t, conds, args, err := conditions(r, mt, where)
	if err != nil {
		return err
	}
	return query(ctx, r, mt, t, conds, args, order, add)
}

func listAfter(ctx context.Context, r Reader, mt protoreflect.MessageType, where Where, after After, add func(proto.Message) bool) error {
	t, conds, args, err := conditions(r, mt, where)
	if err != nil {
		return err
	}
	fd := t.column(after.Field)
	if fd == nil || fd.Kind() == protoreflect.StringKind {
		return fmt.Errorf("%s: %s is not an indexed integer field", mt.Descriptor().Name(), after.Field)
	}
	conds = append(conds, quote(after.Field)+" > ?")
	args = append(args, after.From)
	for _, b := range after.Contains {
		conds = append(conds, "instr(payload, ?) > 0")
		args = append(args, b)
	}
	return query(ctx, r, mt, t, conds, args, quote(after.Field), add)
}

// conditions gives the table of mt and where as SQL conditions, each field indexed.
func conditions(r Reader, mt protoreflect.MessageType, where Where) (*table, []string, []any, error) {
	t, err := r.table(mt.Descriptor())
	if err != nil {
		return nil, nil, nil, err
	}
	keys := make([]string, 0, len(where))
	for k := range where {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	conds := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys))
	for _, k := range keys {
		if t.column(k) == nil {
			return nil, nil, nil, fmt.Errorf("%s: %s is not an indexed field", mt.Descriptor().Name(), k)
		}
		conds = append(conds, quote(k)+" = ?")
		args = append(args, where[k])
	}
	return t, conds, args, nil
}

// query decodes the payloads of t's rows that meet conds, in order, until add returns false.
func query(
	ctx context.Context, r Reader, mt protoreflect.MessageType, t *table, conds []string, args []any, order string,
	add func(proto.Message) bool,
) error {
	q := `SELECT payload FROM ` + quote(t.name)
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	rows, err := r.query(ctx, q+" ORDER BY "+order, args...)
	if err != nil {
		return err
	}
	return decode(rows, mt, add)
}

// decode decodes the payloads of rows, a payload a row, and closes them, until add returns false.
func decode(rows *sql.Rows, mt protoreflect.MessageType, add func(proto.Message) bool) error {
	defer rows.Close()
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return err
		}
		m := mt.New().Interface()
		if err := proto.Unmarshal(payload, m); err != nil {
			return err
		}
		if !add(m) {
			return nil
		}
	}
	return rows.Err()
}

// Tx is a transaction: it reads what it wrote, and writes the journal and the entities together.
type Tx struct {
	ctx     context.Context
	tx      *sql.Tx
	s       *Store
	journal string
	method  string // The journal's method, for the log.
	changed []proto.Message
}

// Tx runs fn in a transaction, committed when fn returns nil and rolled back otherwise. A change must follow the
// command that caused it: call Journal before Put.
func (s *Store) Tx(ctx context.Context, fn func(*Tx) error) error {
	t := &Tx{ctx: ctx, s: s}
	asked := time.Now()
	var began time.Time
	err := s.tx(ctx, func(tx *sql.Tx) error {
		began = time.Now()
		s.held.Take()
		defer s.held.Give()
		if waited := began.Sub(asked); waited > logx.Slow {
			logx.L().Warn("database waited", "took", waited.Round(time.Millisecond))
		}
		t.tx = tx
		return fn(t)
	})
	// A transaction that holds the one connection long holds up every other call (W504).
	if !began.IsZero() && time.Since(began) > logx.Slow {
		logx.Took(slog.LevelWarn, "transaction held the database", began, "method", t.method)
	}
	if err != nil {
		return err
	}
	if len(t.changed) > 0 {
		s.hooksMu.RLock()
		hooks := s.hooks
		s.hooksMu.RUnlock()
		for _, f := range hooks {
			f(t.changed)
		}
	}
	return nil
}

// Watch logs, until ctx ends, a transaction that holds the database's one connection past logx.HeldLong: every
// other call waits for it. Past logx.HeldFrozen it dumps the goroutines to dir (logx.Held.Watch).
func (s *Store) Watch(ctx context.Context, dir string) { s.held.Watch(ctx, "database", dir) }

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

func (tx *Tx) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return tx.tx.QueryContext(ctx, query, args...)
}

func (tx *Tx) table(md protoreflect.MessageDescriptor) (*table, error) { return tx.s.table(md) }

func (tx *Tx) usable(name string) error { return tx.s.usable(name) }

// Journal writes the command received: who sent it, the full name of its method, and the request as is.
func (tx *Tx) Journal(actor, method string, req proto.Message) error {
	if err := tx.s.usable(partJournal); err != nil {
		return err
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.tx.ExecContext(tx.ctx, `INSERT INTO command (id, actor, at, method, request) VALUES (?, ?, ?, ?, ?)`,
		id.String(), actor, at, method, b); err != nil {
		return fmt.Errorf("journal %s: %w", method, err)
	}
	tx.journal, tx.method = id.String(), method
	return nil
}

// JournalID returns the identifier of the last command journaled in this transaction, or empty before Journal.
// A newly created entity may use it as its identifier, tying creation to its command without extra stored fields.
func (tx *Tx) JournalID() string { return tx.journal }

// Put inserts or replaces an entity. It returns an error wrapping ErrDuplicate when another entity has the same
// values in a unique group.
func (tx *Tx) Put(m proto.Message) error {
	if tx.journal == "" {
		return errors.New("store: journal the command before changing an entity")
	}
	t, err := tx.s.table(m.ProtoReflect().Descriptor())
	if err != nil {
		return err
	}
	if err := t.put(tx.ctx, tx.tx, m); err != nil {
		return err
	}
	tx.changed = append(tx.changed, m)
	return nil
}

// Delete removes an entity, found by the type and the id of m. Like Put, it follows the command that caused it.
func (tx *Tx) Delete(m proto.Message) error {
	if tx.journal == "" {
		return errors.New("store: journal the command before changing an entity")
	}
	t, err := tx.s.table(m.ProtoReflect().Descriptor())
	if err != nil {
		return err
	}
	if err := t.remove(tx.ctx, tx.tx, m.ProtoReflect().Get(t.id).String()); err != nil {
		return err
	}
	tx.changed = append(tx.changed, m)
	return nil
}

// Change notes entities that changed outside of Put or Delete (such as an entity moved to another wish),
// to be reported to OnCommit hooks. Like Put, it follows the command that caused it.
func (tx *Tx) Change(ms ...proto.Message) error {
	if tx.journal == "" {
		return errors.New("store: journal the command before changing an entity")
	}
	for _, m := range ms {
		if m != nil {
			tx.changed = append(tx.changed, proto.Clone(m))
		}
	}
	return nil
}

// Command is an entry of the journal.
type Command struct {
	Seq     int64
	ID      string
	Actor   string
	At      time.Time
	Method  string
	Request []byte
}

// Commands returns the entries of the journal, oldest first, for which keep returns true. keep sees each entry
// once, in order; it may be nil to keep them all.
func Commands(ctx context.Context, r Reader, keep func(Command) bool) ([]Command, error) {
	return commands(ctx, r, `SELECT seq, id, actor, at, method, request FROM command ORDER BY seq`, keep)
}

// CommandsOf is Commands among the entries whose method starts with prefix, ASCII ("/" for the methods of the API),
// read through the index of the methods: the many entries of other methods, as the workers' events, are not read.
func CommandsOf(ctx context.Context, r Reader, prefix string, keep func(Command) bool) ([]Command, error) {
	if prefix == "" {
		return Commands(ctx, r, keep)
	}
	// The methods from prefix to the first one past those it starts: "/" to "0".
	end := prefix[:len(prefix)-1] + string(prefix[len(prefix)-1]+1)
	return commands(ctx, r, `SELECT seq, id, actor, at, method, request FROM command WHERE method >= ? AND method < ?
		ORDER BY seq`, keep, prefix, end)
}

func commands(ctx context.Context, r Reader, q string, keep func(Command) bool, args ...any) ([]Command, error) {
	if err := r.usable(partJournal); err != nil {
		return nil, err
	}
	rows, err := r.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Command
	for rows.Next() {
		var c Command
		var at string
		if err := rows.Scan(&c.Seq, &c.ID, &c.Actor, &at, &c.Method, &c.Request); err != nil {
			return nil, err
		}
		if c.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, fmt.Errorf("journal entry %d: %w", c.Seq, err)
		}
		if keep == nil || keep(c) {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// NewID returns a new UUIDv7, the identifier of every entity.
func NewID() string {
	return uuid.Must(uuid.NewV7()).String()
}

// isUnique tells whether err is the violation of a unique index.
func isUnique(err error) bool {
	var serr *sqlite.Error
	return errors.As(err, &serr) && serr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// quote quotes an identifier for SQL. Names come from proto descriptors: letters, digits and underscores.
func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
