// Clean-room tests that no print, log or traceback shows key material, written
// from ADR 0062 §8, §13 and §14 without sight of the implementation.
//
// They cover property 12 of ADR 0062 §14, but for the logs. checkMatch gives the
// text of every error that it sees to checkShowsNoKey.
package seal_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"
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

// secrets are K, and PRK and the seven keys of G1.
var secrets = sync.OnceValue(func() []secret {
	d := goldenKeys()
	list := []secret{
		{"K", goldenKey()},
		{"G1.PRK", d.prk},
		{"G1.checkKey", d.check},
		{"G1.fsinfoKey", d.fsinfo},
		{"G1.bodyKey", d.body},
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

// panicState is a fmt.State whose Write panics, so that Format is on the stack.
type panicState struct{}

func (panicState) Write([]byte) (int, error) { panic("this Write always panics") }

func (panicState) Width() (int, bool) { return 0, false }

func (panicState) Precision() (int, bool) { return 0, false }

func (panicState) Flag(int) bool { return false }

// stackOfFormat returns the traceback of a panic below v.Format.
func stackOfFormat(v fmt.Formatter) (stack string) {
	defer func() {
		stack = string(debug.Stack())
		if recover() == nil {
			stack = ""
		}
	}()
	v.Format(panicState{}, 'v')
	return ""
}

func TestTracebackShowsNoKey(t *testing.T) {
	key := newKey(t, goldenKey())
	s := mustUnlockKeyed(t, unhex(t, g2Object), key)
	inner := dereferenced(t, s).Interface()
	for _, h := range []holding{
		{"a *Key", key},
		{"a Key", *key},
		{"an encrypted sealer", s},
		{"a dereferenced encrypted sealer", inner},
	} {
		v, ok := h.value.(fmt.Formatter)
		if !ok {
			t.Errorf("%s is no fmt.Formatter, want one (ADR 0062 §8)", h.what)
			continue
		}
		stack := stackOfFormat(v)
		if !strings.Contains(stack, ".Format(") {
			t.Errorf("%s: Format did not panic with its Write, so its traceback %q shows nothing (ADR 0062 §14, property 12)", h.what, stack)
			continue
		}
		checkShowsNoKey(t, "the traceback of Format of "+h.what, stack)
		for _, secret := range secrets() {
			for i := 0; i < len(secret.key); i += 8 {
				word := secret.key[i : i+8]
				for _, n := range []uint64{binary.BigEndian.Uint64(word), binary.LittleEndian.Uint64(word)} {
					if text := strconv.FormatUint(n, 16); strings.Contains(stack, text) {
						t.Errorf("the traceback of Format of %s holds bytes %d to %d of %s as %s, want no word of a key (ADR 0062 §8):\n%s", h.what, i, i+7, secret.name, text, stack)
					}
				}
			}
		}
	}
}
