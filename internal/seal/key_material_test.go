// Clean-room tests that no print shows key material, and that a Key and an
// encrypted sealer reach it only through a function, written from ADR 0062 §8, §13
// and §14 without sight of the implementation.
//
// They cover property 12 of ADR 0062 §14, but for the logs. That key material is
// not passed by value to the package's other functions can only be shown by review
// (ADR 0062 §14, "What only review can show"). checkMatch gives the text of every
// error that it sees to checkShowsNoKey.
package seal_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"strata/internal/seal"
)

// secret is a key that nothing may show.
type secret struct {
	name string
	key  []byte
}

// secrets are K, PRK and the seven keys of G1, and the orderKey of an encrypted
// filesystem for the same K and id, which is K1 of ADR 0066 §12. It panics if the
// orderKey that it derives is not K1, since a search for a wrong key finds nothing.
var secrets = sync.OnceValue(func() []secret {
	const k1 = "7d5542b34497b18699645f5f4e14219c3727dbe5739e50cafadc9aa310f0ced9"
	d := goldenKeys()
	order := expand(d.prk, "strata/3/dir-order")
	if got := hex.EncodeToString(order); got != k1 {
		panic("this test derives the orderKey " + got + ", want K1 of ADR 0066 §12, " + k1)
	}
	list := []secret{
		{"K", goldenKey()},
		{"G1.PRK", d.prk},
		{"G1.checkKey", d.check},
		{"G1.fsinfoKey", d.fsinfo},
		{"G1.bodyKey", d.body},
		{"K1.orderKey", order},
	}
	for _, k := range allKinds {
		list = append(list, secret{"G1.nameKey." + kindWords[k], d.names[k]})
	}
	return list
})

// form is one way that the first 8 bytes of a key could look.
type form struct{ secret, text string }

// formsOf returns what print gives for each key. It drops a text that is the same
// for two keys, since that text says nothing about a key.
func formsOf(print func(b []byte) []string) []form {
	var forms []form
	count := map[string]int{}
	for _, s := range secrets() {
		texts := print(s.key[:8])
		slices.Sort(texts)
		for _, text := range slices.Compact(texts) {
			count[text]++
			forms = append(forms, form{s.name, text})
		}
	}
	return slices.DeleteFunc(forms, func(f form) bool { return count[f.text] > 1 })
}

// list prints each byte alone, and joins the results.
func list(format, sep string, b []byte) string {
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = fmt.Sprintf(format, v)
	}
	return strings.Join(parts, sep)
}

// baseForms are the forms that do not depend on a format.
var baseForms = sync.OnceValue(func() []form {
	return formsOf(func(b []byte) []string {
		lower := hex.EncodeToString(b)
		quoted, ascii := strconv.Quote(string(b)), strconv.QuoteToASCII(string(b))
		return []string{
			string(b),
			lower,
			strings.ToUpper(lower),
			quoted[1 : len(quoted)-1],
			ascii[1 : len(ascii)-1],
			base64.StdEncoding.EncodeToString(b[:6]),
			list("%d", " ", b),
			list("%d", ", ", b),
			list("%d", ",", b),
			list("%#v", ", ", b),
			list("%02x", " ", b),
			list("%02X", " ", b),
			list("0x%02x", " ", b),
			list("0X%02X", " ", b),
		}
	})
})

// findForm returns the first form that text holds.
func findForm(text string, sets ...[]form) (form, bool) {
	for _, forms := range sets {
		for _, f := range forms {
			if strings.Contains(text, f.text) {
				return f, true
			}
		}
	}
	return form{}, false
}

func checkShowsNoKey(t testing.TB, what, text string) {
	t.Helper()
	if f, ok := findForm(text, baseForms()); ok {
		t.Errorf("%s: %q holds %s as %q, want no byte of a key (ADR 0062 §8, §14 property 12)", what, text, f.secret, f.text)
	}
}

// printFormat is a format, and how it would print a key byte by byte. A verb that
// does not fit a value prints it again as %v or %d would, with the same flags.
type printFormat struct {
	format string
	verb   rune
	forms  [][]form
}

var printFlags = []string{"", "+", "#", " ", "0", "-", " #", "+#"}

// printFormats are every verb from ! to ~ with each of printFlags.
var printFormats = sync.OnceValue(func() []printFormat {
	bothSeps := func(formats ...string) []form {
		return formsOf(func(b []byte) []string {
			var texts []string
			for _, format := range formats {
				texts = append(texts, list(format, " ", b), list(format, ", ", b))
			}
			return texts
		})
	}
	var all []printFormat
	for _, flags := range printFlags {
		again := bothSeps("%"+flags+"v", "%"+flags+"d")
		for verb := '!'; verb <= '~'; verb++ {
			format := "%" + flags + string(verb)
			all = append(all, printFormat{format, verb, [][]form{baseForms(), again, bothSeps(format)}})
		}
	}
	return all
})

// printed returns what fmt gives for a value: the text of Sprintf, and for %w that
// of Errorf too.
func (p printFormat) printed(v any) []string {
	texts := []string{fmt.Sprintf(p.format, v)}
	if p.verb == 'w' {
		texts = append(texts, fmt.Errorf(p.format, v).Error())
	}
	return texts
}

// bare holds a key as nothing in strata may hold one.
type bare struct{ k [32]byte }

// The control: a search that does not find a bare key would show nothing.
func TestKeySearchFindsABareKey(t *testing.T) {
	for _, s := range secrets() {
		v := bare{[32]byte(s.key)}
		for _, p := range printFormats() {
			if !strings.ContainsRune("vsxdobew", p.verb) {
				continue
			}
			for _, text := range p.printed(v) {
				if f, ok := findForm(text, p.forms...); !ok || f.secret != s.name {
					t.Errorf("%s of a struct that holds %s bare prints %q, and the search finds %q; the search is broken (ADR 0062 §14, property 12)", p.format, s.name, text, f.secret)
				}
			}
		}
	}
	for _, line := range []string{
		fmt.Sprint(goldenKey()),
		string(goldenKey()),
		hex.EncodeToString(goldenKey()),
		string(primitive(json.Marshal(goldenKey()))),
		string(primitive(json.Marshal(seqID(0)))),
	} {
		if f, ok := findForm(line, baseForms()); !ok || f.secret != "K" {
			t.Errorf("the search does not find K in %q; the search is broken (ADR 0062 §14, property 12)", line)
		}
	}
}

// closed and open hold a value in an unexported and in an exported field. fmt
// cannot call a method on the first.
type closed[T any] struct{ in T }

type open[T any] struct{ In T }

type holding struct {
	what  string
	value any
}

// holdings returns v alone, and inside structs, pointers, slices and maps.
func holdings[T any](name string, v T) []holding {
	c, o := closed[T]{v}, open[T]{v}
	list, byName := []T{v}, map[string]T{"k": v}
	return []holding{
		{name, v},
		{"a pointer to " + name, &v},
		{"a slice of " + name, list},
		{"an array of " + name, [1]T{v}},
		{"a map of " + name, byName},
		{"a struct with " + name, c},
		{"a pointer to a struct with " + name, &c},
		{"a struct with a slice of " + name, closed[[]T]{list}},
		{"a struct with a map of " + name, closed[map[string]T]{byName}},
		{"a pointer to a struct with a slice of " + name, &closed[[]T]{list}},
		{"a pointer to a struct with a map of " + name, &closed[map[string]T]{byName}},
		{"a struct in a struct with " + name, closed[closed[T]]{c}},
		{"a pointer to a struct in a struct with " + name, &closed[closed[T]]{c}},
		{"a struct with a pointer to a struct with " + name, closed[*closed[T]]{&c}},
		{"a struct in a struct in a struct with " + name, closed[closed[closed[T]]]{closed[closed[T]]{c}}},
		{"a slice of structs with " + name, []closed[T]{c}},
		{"a slice of pointers to structs with " + name, []*closed[T]{&c}},
		{"a map of structs with " + name, map[string]closed[T]{"k": c}},
		{"a map of pointers to structs with " + name, map[string]*closed[T]{"k": &c}},
		{"a struct with a slice of structs with " + name, closed[[]closed[T]]{[]closed[T]{c}}},
		{"a struct with a map of structs with " + name, closed[map[string]closed[T]]{map[string]closed[T]{"k": c}}},
		{"an exported field with " + name, o},
		{"a pointer to an exported field with " + name, &o},
		{"an exported field with a slice of " + name, open[[]T]{list}},
		{"an exported field with a map of " + name, open[map[string]T]{byName}},
		{"an exported field in an exported field with " + name, open[open[T]]{o}},
		{"an exported field in an unexported one with " + name, closed[open[T]]{o}},
		{"an unexported field in an exported one with " + name, open[closed[T]]{c}},
		{"a slice of exported fields with " + name, []open[T]{o}},
		{"a map of exported fields with " + name, map[string]open[T]{"k": o}},
	}
}

// dereferenced returns the struct that s points to.
func dereferenced(t *testing.T, s seal.Sealer) reflect.Value {
	t.Helper()
	v := reflect.ValueOf(s)
	if v.Kind() != reflect.Pointer {
		t.Fatalf("the encrypted sealer is a %v, want a pointer to a struct (ADR 0062 §8)", v.Kind())
	}
	return v.Elem()
}

func checkPrintsShowNoKey(t *testing.T, h holding) {
	t.Helper()
	for _, p := range printFormats() {
		for _, text := range p.printed(h.value) {
			if f, ok := findForm(text, p.forms...); ok {
				t.Errorf("%s of %s prints %q, which holds %s as %q, want no byte of a key (ADR 0062 §8, §14 property 12)", p.format, h.what, text, f.secret, f.text)
				return // the other formats would repeat it
			}
		}
	}
}

func checkLogsShowNoKey(t *testing.T, h holding) {
	t.Helper()
	text, line := logged(h.value)
	checkShowsNoKey(t, "the slog text handler, "+h.what, text)
	checkShowsNoKey(t, "the slog JSON handler, "+h.what, line)
	out, err := json.Marshal(h.value)
	checkShowsNoKey(t, "json.Marshal of "+h.what, string(out))
	if err != nil {
		checkShowsNoKey(t, "the error of json.Marshal of "+h.what, err.Error())
	}
}

// logged returns what slog's text and JSON handlers write for v.
func logged(v any) (text, line string) {
	var a, b bytes.Buffer
	slog.New(slog.NewTextHandler(&a, nil)).Info("opened", "value", v)
	slog.New(slog.NewJSONHandler(&b, nil)).Info("opened", "value", v)
	return a.String(), b.String()
}

func TestKeyMaterialIsNeverPrinted(t *testing.T) {
	key := newKey(t, goldenKey())
	s := mustUnlockKeyed(t, unhex(t, g2Object), key)
	mustSealFsinfo(t, s, pat(5))
	mustSealKeyed(t, s, seal.KindData, []byte("strata"))
	inner := dereferenced(t, s)

	for _, c := range []struct {
		name  string
		cases []holding
	}{
		{"pointer to a Key", holdings("a *Key", key)},
		{"Key", holdings("a Key", *key)},
		{"Sealer", holdings("a Sealer", s)},
		{"dereferenced sealer", append(
			holdings[any]("a dereferenced sealer", inner.Interface()),
			holding{"a reflect.Value of a dereferenced sealer", inner},
			holding{"a struct with a reflect.Value of a dereferenced sealer", closed[reflect.Value]{inner}},
		)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, h := range c.cases {
				checkPrintsShowNoKey(t, h)
				checkLogsShowNoKey(t, h)
			}
		})
	}
}

// fixedTexts are the values that print a fixed text (ADR 0062 §8, §13).
func fixedTexts(t *testing.T) []struct {
	holding
	want string
} {
	t.Helper()
	live, spent, zero := newKey(t, goldenKey()), newKey(t, goldenKey()), new(seal.Key)
	s := mustUnlockKeyed(t, unhex(t, g2Object), live)
	mustDestroy(t, spent)
	return []struct {
		holding
		want string
	}{
		{holding{"a *Key", live}, "key"},
		{holding{"a Key", *live}, "key"},
		{holding{"a spent *Key", spent}, "key"},
		{holding{"a spent Key", *spent}, "key"},
		{holding{"a pointer to the zero Key", zero}, "key"},
		{holding{"the zero Key", *zero}, "key"},
		{holding{"an encrypted sealer", s}, keyedText},
		{holding{"a dereferenced encrypted sealer", dereferenced(t, s).Interface()}, keyedText},
	}
}

func TestKeyMaterialPrintsAFixedText(t *testing.T) {
	const letters = "abcdefghijklmnoqrstuvxyzABCDEFGHIJKLMNOPQRSUVWXYZ" // no T, p or w
	for _, c := range fixedTexts(t) {
		for _, flags := range printFlags {
			for _, verb := range letters {
				format := "%" + flags + string(verb)
				if got := fmt.Sprintf(format, c.value); got != c.want {
					t.Errorf("%s of %s prints %q, want %q (ADR 0062 §8, §13)", format, c.what, got, c.want)
				}
			}
		}

		text, line := logged(c.value)
		want := "value=" + c.want + "\n"
		if strings.Contains(c.want, " ") {
			want = "value=" + strconv.Quote(c.want) + "\n"
		}
		if !strings.HasSuffix(text, want) {
			t.Errorf("the slog text handler prints %q for %s, want it to end with %q (ADR 0062 §8)", text, c.what, want)
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Errorf("the slog JSON handler prints %q for %s, want JSON (ADR 0062 §8): %v", line, c.what, err)
		} else if record["value"] != c.want {
			t.Errorf("the slog JSON handler shows %s as %v, want %q (ADR 0062 §8)", c.what, record["value"], c.want)
		}
	}
}

// slog's text for a nil *Key is its own, and is not pinned (ADR 0062 §13).
func TestNilKeyPrints(t *testing.T) {
	var key *seal.Key
	if got := fmt.Sprintf("%v", key); got != "<nil>" {
		t.Errorf("%%v of a nil *Key prints %q, want %q (ADR 0062 §13)", got, "<nil>")
	}
	if text, line := logged(key); text == "" || line == "" {
		t.Errorf("slog prints %q and %q for a nil *Key, want a line from each handler (ADR 0062 §13)", text, line)
	}
}

// visit is a pointer, slice or map that a walk has already followed.
type visit struct {
	t      reflect.Type
	p      uintptr
	length int
}

// byteWalk is what a walk over a value reached. Each array, slice or string of
// bytes is one run.
type byteWalk struct {
	runs  [][]byte
	funcs int // the functions that are not nil
	seen  map[visit]bool
}

// walkBytes follows everything that v holds, unexported fields included, through
// any number of pointers. It stops at a function, a channel and an unsafe.Pointer.
func walkBytes(v reflect.Value) *byteWalk {
	w := &byteWalk{seen: map[visit]bool{}}
	w.walk(v)
	return w
}

// again says whether the walk was at v before, and records it. Without it, a cycle
// would not end.
func (w *byteWalk) again(v reflect.Value, length int) bool {
	at := visit{v.Type(), v.Pointer(), length}
	if w.seen[at] {
		return true
	}
	w.seen[at] = true
	return false
}

func (w *byteWalk) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			w.walk(v.Field(i))
		}
	case reflect.Array:
		w.elements(v)
	case reflect.Slice:
		if !v.IsNil() && !w.again(v, v.Len()) {
			w.elements(v)
		}
	case reflect.String:
		w.runs = append(w.runs, []byte(v.String()))
	case reflect.Map:
		if v.IsNil() || w.again(v, 0) {
			return
		}
		for entry := v.MapRange(); entry.Next(); {
			w.walk(entry.Key())
			w.walk(entry.Value())
		}
	case reflect.Pointer:
		if !v.IsNil() && !w.again(v, 0) {
			w.walk(v.Elem())
		}
	case reflect.Interface:
		if !v.IsNil() {
			w.walk(v.Elem())
		}
	case reflect.Func:
		if !v.IsNil() {
			w.funcs++
		}
	}
}

// elements takes an array or a slice of bytes as one run, and walks any other.
func (w *byteWalk) elements(v reflect.Value) {
	if v.Type().Elem().Kind() != reflect.Uint8 {
		for i := range v.Len() {
			w.walk(v.Index(i))
		}
		return
	}
	run := make([]byte, v.Len())
	for i := range run {
		run[i] = byte(v.Index(i).Uint())
	}
	w.runs = append(w.runs, run)
}

func (w *byteWalk) reached(b []byte) bool {
	return slices.ContainsFunc(w.runs, func(run []byte) bool { return bytes.Contains(run, b) })
}

// ring points to itself.
type ring struct {
	next *ring
	k    [32]byte
}

// The control: a walk that does not reach a bare key would show nothing.
func TestByteWalkFindsABareKey(t *testing.T) {
	k := seqID(0)
	one := &k
	two := &one
	three := &two
	loop := &ring{k: k}
	loop.next = loop
	for _, h := range []holding{
		{"an array", bare{k}},
		{"a slice", closed[[]byte]{goldenKey()}},
		{"a string", closed[string]{string(goldenKey())}},
		{"one pointer", closed[*[32]byte]{one}},
		{"two pointers", closed[**[32]byte]{two}},
		{"three pointers", closed[***[32]byte]{three}},
		{"an interface", closed[any]{k}},
		{"an interface that holds a pointer", closed[any]{one}},
		{"a map value", closed[map[string][32]byte]{map[string][32]byte{"k": k}}},
		{"a nested unexported struct", closed[closed[bare]]{closed[bare]{bare{k}}}},
		{"a pointer to a struct", &closed[*bare]{&bare{k}}},
		{"a slice of structs", closed[[]bare]{[]bare{{k}}}},
		{"a cycle", loop},
	} {
		if !walkBytes(reflect.ValueOf(h.value)).reached(k[:8]) {
			t.Errorf("the walk does not find K in a struct that holds it in %s; the walk is broken (ADR 0062 §8)", h.what)
		}
	}
	for _, h := range []holding{
		{"a function that returns K", closed[func() [32]byte]{func() [32]byte { return k }}},
		{"a function that returns a pointer to K", closed[func() *[32]byte]{func() *[32]byte { return one }}},
	} {
		w := walkBytes(reflect.ValueOf(h.value))
		if w.reached(k[:8]) {
			t.Errorf("the walk finds K behind %s, want it to stop there; the walk is broken (ADR 0062 §8)", h.what)
		}
		if w.funcs != 1 {
			t.Errorf("the walk meets %d functions in a struct with %s, want 1; the walk is broken (ADR 0062 §8)", w.funcs, h.what)
		}
	}
}

// ADR 0062 §8: key material "is reached only through a function".
//
// The walk shows that no receiver carries key bytes, so a traceback of a method of
// either type can show none. That key material is not passed by value to the
// package's other functions can only be shown by review (ADR 0062 §14, "What only
// review can show").
func TestKeyMaterialIsBehindAFunction(t *testing.T) {
	key := newKey(t, goldenKey())
	s := mustUnlockKeyed(t, unhex(t, g2Object), key)
	id := goldenID()
	for _, c := range []struct {
		what   string
		value  reflect.Value
		sealer bool
	}{
		{"a *Key", reflect.ValueOf(key), false},
		{"a Key", reflect.ValueOf(*key), false},
		{"an encrypted sealer", reflect.ValueOf(s), true},
		{"a dereferenced encrypted sealer", dereferenced(t, s), true},
	} {
		w := walkBytes(c.value)
		for _, secret := range secrets() {
			if w.reached(secret.key[:8]) {
				t.Errorf("%s holds %s where no function hides it, want it reached only through a function (ADR 0062 §8)", c.what, secret.name)
			}
		}
		if c.sealer && !w.reached(id[:]) {
			t.Errorf("the walk over %s does not reach its public id, so it shows nothing (ADR 0062 §8)", c.what)
		}
		if !c.sealer && w.funcs == 0 {
			t.Errorf("the walk over %s meets no function that is not nil, want the one that hides K (ADR 0062 §8)", c.what)
		}
	}
}
