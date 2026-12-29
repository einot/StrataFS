// Clean-room tests of the form byte, the first byte of every body, written from ADR 0073
// §3, §5, §16 and §18 (part C2a) and ADR 0062 §3 and §13 without sight of the
// implementation.
//
// They cover these properties of ADR 0073 §16, in both modes and with both words:
//   - 6 and 7;
//   - 9 for form 0;
//   - 10, but for what needs a sound body of form 1.
//
// They also cover the end of invariant 4 of ADR 0062 §13: Open returns new memory.
//
// Part C2b brings form 1. It changes the rows of form 1 under compression deflate, and
// TestFormSealWritesFormZero for data that shrinks.
package seal_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"testing"

	"strata/internal/seal"
)

// formChunk is the max-chunk of the sealers here, the smallest one.
const formChunk = 4096

// formCase is one sealer, and what this test knows of its filesystem.
type formCase struct {
	what      string
	s         seal.Sealer
	encrypted bool
	word      seal.Compression
	d         derived
}

// formCases are a sealer for each mode with each word.
func formCases(t *testing.T) []formCase {
	t.Helper()
	var cases []formCase
	for _, encryption := range []string{wordNone, wordAES} {
		for _, w := range compressionWords {
			lines := wordLines(encryption, w.word, fmt.Sprint(formChunk), goldenID())
			object := withRightCheck(encryption, goldenID(), lines...)
			c := formCase{
				what:      "encryption " + encryption + ", compression " + w.word,
				encrypted: encryption == wordAES,
				word:      w.c,
				d:         goldenKeys(),
			}
			if c.encrypted {
				c.s = mustUnlockKeyed(t, object, newKey(t, goldenKey()))
			} else {
				c.s = mustUnlock(t, object)
			}
			cases = append(cases, c)
		}
	}
	return cases
}

// eachForm runs f for each of formCases and each kind.
func eachForm(t *testing.T, f func(t *testing.T, c formCase, k seal.Kind)) {
	t.Helper()
	for _, c := range formCases(t) {
		for _, k := range allKinds {
			t.Run(c.what+"/"+kindWords[k], func(t *testing.T) { f(t, c, k) })
		}
	}
}

// limit is the longest plaintext of kind k (ADR 0062 §12).
func (c formCase) limit(k seal.Kind) int {
	if k == seal.KindData {
		return formChunk
	}
	return metaLimit
}

// maxBody is the longest body of kind k (ADR 0073 §3).
func (c formCase) maxBody(k seal.Kind) int {
	if c.encrypted {
		return c.limit(k) + 17
	}
	return c.limit(k) + 1
}

func (c formCase) nameOf(k seal.Kind, plaintext []byte) seal.Name {
	if c.encrypted {
		return c.d.nameOf(k, plaintext)
	}
	return plainName(plaintext)
}

// bodyOf is the body of form 0 that this test makes itself.
func (c formCase) bodyOf(k seal.Kind, plaintext []byte) []byte {
	if c.encrypted {
		return c.d.bodyOf(k, plaintext)
	}
	return plainFormZero(plaintext)
}

// unknownForms are the forms that strata does not know in part C2a (ADR 0073 §18).
func (c formCase) unknownForms() []byte {
	var forms []byte
	if c.word == seal.CompressionDeflate {
		forms = append(forms, 1)
	}
	for form := 2; form <= 255; form++ {
		forms = append(forms, byte(form))
	}
	return forms
}

// withForm returns body with another first byte, in a new array.
func withForm(form byte, body []byte) []byte {
	changed := bytes.Clone(body)
	changed[0] = form
	return changed
}

// formNoise is n bytes that no compressor makes shorter, the same ones at each call.
func formNoise(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(73)).Read(b)
	return b
}

// checkNewer opens a body in a form that strata does not know. The error must match
// ErrNewer alone, have the text of ADR 0073 §5, and hold a *FormError with the kind that was
// asked for and the first byte of the body.
func (c formCase) checkNewer(t *testing.T, what string, k seal.Kind, name seal.Name, body []byte) {
	t.Helper()
	what = fmt.Sprintf("form %d, %s (ADR 0073 §5)", body[0], what)
	checkOpenRefused(t, what, c.s, k, name, body, mNewer)
	_, err := c.s.Open(k, name, body)
	want := fmt.Sprintf("a block of kind %s has form %d: a version that this release of strata does not know", kindWords[k], body[0])
	if err != nil && err.Error() != want {
		t.Errorf("%s: Open says %q, want %q", what, err, want)
	}
	var form *seal.FormError
	if !errors.As(err, &form) {
		t.Errorf("%s: Open gives the error %v, want one that holds a *FormError", what, err)
	} else if want := (seal.FormError{Kind: k, Form: body[0]}); *form != want {
		t.Errorf("%s: the *FormError is %+v, want %+v", what, *form, want)
	}
}

// checkDamage opens a body that is damaged. The error must match ErrCorrupt alone, and hold no
// *FormError (ADR 0073 §16, property 10).
func (c formCase) checkDamage(t *testing.T, what string, k seal.Kind, name seal.Name, body []byte) {
	t.Helper()
	checkOpenRefused(t, what, c.s, k, name, body, mCorrupt)
	var form *seal.FormError
	if _, err := c.s.Open(k, name, body); errors.As(err, &form) {
		t.Errorf("%s: Open gives the error %v, which holds a *FormError, want none for damage (ADR 0073 §5)", what, err)
	}
}

// Property 6 of ADR 0073 §16, with data that shrinks and with data that does not.
//
// The exact body is compared only where no part of ADR 0073 may give another form than 0:
// with compression none, and for data that does not shrink.
func TestFormRoundTrip(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		for _, content := range []struct {
			name    string
			bytes   func(n int) []byte
			shrinks bool
		}{
			{"data that shrinks", pat, true},
			{"data that does not shrink", formNoise, false},
		} {
			for _, n := range []int{0, 1, 15, 16, 17, c.limit(k)} {
				what := fmt.Sprintf("%d bytes of %s (ADR 0073 §16, property 6)", n, content.name)
				plaintext := content.bytes(n)
				name, err := c.s.Name(k, plaintext)
				if want := c.nameOf(k, plaintext); err != nil || name != want {
					t.Errorf("%s: Name = %x, %v, want %x", what, name, err, want)
					continue
				}
				body, err := c.s.Seal(k, plaintext, name)
				if err != nil {
					t.Errorf("%s: Seal: %v, want a body", what, err)
					continue
				}
				if len(body) > c.maxBody(k) {
					t.Errorf("%s: the body has %d bytes, want at most %d (ADR 0073 §3)", what, len(body), c.maxBody(k))
				}
				if c.word == seal.CompressionNone || !content.shrinks {
					if !bytes.Equal(body, c.bodyOf(k, plaintext)) {
						t.Errorf("%s: the body of %d bytes is not the one of form 0 that this test makes (ADR 0073 §3)", what, len(body))
					}
				}
				checkOpens(t, what, c.s, k, name, body, plaintext)
			}

			long := content.bytes(c.limit(k) + 1)
			what := fmt.Sprintf("%d bytes of %s, one above the limit (ADR 0073 §16, property 6)", len(long), content.name)
			name := c.nameOf(k, long)
			checkNameRefused(t, what, c.s, k, long)
			checkSealRefused(t, what, c.s, k, long, name, mNothing)
			c.checkDamage(t, what, k, name, c.bodyOf(k, long))
		}
	})
}

// ADR 0073 §3: the largest body, for each mode and with both words.
func TestFormMaxBody(t *testing.T) {
	for _, c := range formCases(t) {
		for i := range 256 {
			k := seal.Kind(i)
			want := int64(0)
			if i >= 1 && i <= 4 {
				want = int64(c.maxBody(k))
			}
			if got := c.s.MaxBody(k); got != want {
				t.Errorf("%s: MaxBody(Kind(%d)) = %d, want %d (ADR 0073 §3)", c.what, i, got, want)
			}
		}
	}
}

// Property 7 of ADR 0073 §16, and for part C2a more than that: Seal compresses nothing yet,
// so it gives form 0 with compression deflate too, also for data that shrinks.
//
// Part C2b changes that one case. With deflate, data that shrinks then gets form 1 as data
// in both modes, and as inode-file in a plain filesystem (ADR 0073 §8). Every other case
// here stays.
func TestFormSealWritesFormZero(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		for _, content := range []struct {
			name      string
			plaintext []byte
		}{
			{"nothing", nil},
			{"6 bytes", []byte("strata")},
			{"zero bytes, which shrink most", make([]byte, c.limit(k))},
			{"a pattern, which shrinks", pat(c.limit(k))},
			{"text, which shrinks", bytes.Repeat([]byte("strata "), 500)},
			{"noise, which does not shrink", formNoise(c.limit(k))},
		} {
			what := content.name + " (ADR 0073 §16, property 7, and §18)"
			body, err := c.s.Seal(k, content.plaintext, c.nameOf(k, content.plaintext))
			if err != nil || len(body) == 0 {
				t.Errorf("%s: Seal gave %d bytes, %v, want a body", what, len(body), err)
				continue
			}
			if body[0] != 0 {
				t.Errorf("%s: the body has form %d, want 0", what, body[0])
			}
			if !bytes.Equal(body, c.bodyOf(k, content.plaintext)) {
				t.Errorf("%s: the body of %d bytes is not the one of form 0 that this test makes", what, len(body))
			}
		}
	})
}

// Property 9 of ADR 0073 §16 for form 0. This test makes each body, so it does not depend
// on Seal.
func TestFormOpenAcceptsFormZero(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		for _, n := range []int{0, 1, 15, 16, 17, 1000, c.limit(k)} {
			for _, plaintext := range [][]byte{pat(n), formNoise(n)} {
				what := fmt.Sprintf("form 0 of %d bytes (ADR 0073 §16, property 9)", n)
				checkOpens(t, what, c.s, k, c.nameOf(k, plaintext), c.bodyOf(k, plaintext), plaintext)
			}
		}
	})
}

// Property 10 of ADR 0073 §16 for a form that strata does not know: only its first byte is
// wrong, so it is damage.
func TestFormUnknownWithASoundRestIsDamage(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		for _, plaintext := range [][]byte{nil, []byte("strata"), formNoise(100)} {
			name, body := c.nameOf(k, plaintext), c.bodyOf(k, plaintext)
			for _, form := range c.unknownForms() {
				what := fmt.Sprintf("form %d, and then a sound body of %d bytes (ADR 0073 §5)", form, len(plaintext))
				c.checkDamage(t, what, k, name, withForm(form, body))
			}
		}
		full := formNoise(c.limit(k))
		for _, form := range []byte{2, 255} {
			what := fmt.Sprintf("form %d, and then a sound body of the longest plaintext (ADR 0073 §5)", form)
			c.checkDamage(t, what, k, c.nameOf(k, full), withForm(form, c.bodyOf(k, full)))
		}
	})
}

// Property 10 of ADR 0073 §16 for a form that strata does not know, whose rest is not sound:
// it is newer, and no damage.
func TestFormUnknownIsNewer(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		plaintext := []byte("strata")
		name, body := c.nameOf(k, plaintext), c.bodyOf(k, plaintext)
		altered := bytes.Clone(body)
		altered[len(altered)-1] ^= 1
		for _, form := range c.unknownForms() {
			c.checkNewer(t, "another byte is changed too", k, name, withForm(form, altered))
			for _, n := range []int{1, 15, 16, 17, 100} {
				c.checkNewer(t, fmt.Sprintf("and then %d random bytes", n), k, name, append([]byte{form}, formNoise(n)...))
			}
			c.checkNewer(t, "and then nothing, under the name of a plaintext that is not empty", k, name, []byte{form})
			if c.encrypted {
				other := c.d.sealAs(k, name, []byte("another plaintext"))
				c.checkNewer(t, "and then a rest whose tag passes, but not its name", k, name, withForm(form, other))
			}
		}

		// The longest body that a form may have (ADR 0073 §3).
		full := formNoise(c.maxBody(k))
		for _, form := range []byte{2, 255} {
			c.checkNewer(t, "a body of MaxBody bytes", k, name, withForm(form, full))
		}
	})
}

// The text of ADR 0073 §5 for data and form 2, as the ADR prints it: of a FormError itself, and
// of the error of Open.
func TestFormUnknownErrorText(t *testing.T) {
	const want = "a block of kind data has form 2: a version that this release of strata does not know"
	form := &seal.FormError{Kind: seal.KindData, Form: 2}
	if got := form.Error(); got != want {
		t.Errorf("a FormError for data and form 2 says %q, want %q (ADR 0073 §5)", got, want)
	}
	if got := form.Unwrap(); got != seal.ErrNewer {
		t.Errorf("a FormError wraps %v, want ErrNewer itself (ADR 0073 §5)", got)
	}
	checkMatch(t, "a FormError (ADR 0073 §5)", form, mNewer)
	for _, c := range formCases(t) {
		_, err := c.s.Open(seal.KindData, c.nameOf(seal.KindData, []byte("strata")), append([]byte{2}, formNoise(40)...))
		checkMatch(t, c.what+": Open of form 2 (ADR 0073 §5)", err, mNewer)
		if err != nil && err.Error() != want {
			t.Errorf("%s: Open says %q, want %q (ADR 0073 §5)", c.what, err, want)
		}
	}
}

// ADR 0073 §5: no correct release writes form 1 with compression none, so it is damage,
// whatever follows it.
func TestFormOneWithoutCompressionIsDamage(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		if c.word != seal.CompressionNone {
			return // TestFormUnknownIsNewer has these cases, until part C2b
		}
		plaintext := []byte("strata")
		name, body := c.nameOf(k, plaintext), c.bodyOf(k, plaintext)
		altered := bytes.Clone(body)
		altered[len(altered)-1] ^= 1
		for _, rest := range []struct {
			name string
			body []byte
		}{
			{"a sound body", withForm(1, body)},
			{"a body with another byte changed", withForm(1, altered)},
			{"nothing", []byte{1}},
			{"1 random byte", append([]byte{1}, formNoise(1)...)},
			{"100 random bytes", append([]byte{1}, formNoise(100)...)},
			{"random bytes up to MaxBody", withForm(1, formNoise(c.maxBody(k)))},
		} {
			c.checkDamage(t, "form 1, and then "+rest.name+" (ADR 0073 §5)", k, name, rest.body)
		}
		c.checkDamage(t, "form 1 alone, under the name of nothing (ADR 0073 §5)", k, c.nameOf(k, nil), []byte{1})
	})
}

// Property 10 of ADR 0073 §16 for the lengths. The length comes before the form, so a body
// that is too long is damage in every form. But for its first byte and its length, each of
// these bodies is sound.
func TestFormLengths(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		long := formNoise(c.limit(k) + 1)
		name, body := c.nameOf(k, long), c.bodyOf(k, long)
		if len(body) != c.maxBody(k)+1 {
			t.Fatalf("the body of this test has %d bytes, want one more than MaxBody, %d (ADR 0073 §3)", len(body), c.maxBody(k)+1)
		}
		altered := bytes.Clone(body)
		altered[len(altered)-1] ^= 1
		for form := range 256 {
			if k != seal.KindData && form > 3 && form < 254 {
				continue // the short bodies of data show every form
			}
			what := fmt.Sprintf("form %d, one byte above MaxBody (ADR 0073 §5, step 2)", form)
			c.checkDamage(t, what, k, name, withForm(byte(form), body))
			c.checkDamage(t, what+", and another byte is changed", k, name, withForm(byte(form), altered))
		}

		for _, plaintext := range [][]byte{nil, []byte("strata")} {
			name := c.nameOf(k, plaintext)
			what := fmt.Sprintf("under the name of %d bytes (ADR 0073 §5, step 2)", len(plaintext))
			c.checkDamage(t, "a nil body "+what, k, name, nil)
			c.checkDamage(t, "a body of 0 bytes "+what, k, name, []byte{})
			if !c.encrypted {
				continue
			}
			for n := 1; n <= 16; n++ {
				short := bytes.Clone(c.bodyOf(k, plaintext)[:n])
				c.checkDamage(t, fmt.Sprintf("form 0 of %d bytes %s", n, what), k, name, short)
			}
		}
	})
}

// ADR 0073 §5, step 1: a fault of the caller comes before the length and the form.
func TestFormAWrongArgumentComesFirst(t *testing.T) {
	for _, c := range formCases(t) {
		name := c.nameOf(seal.KindData, []byte("strata"))
		sound := c.bodyOf(seal.KindData, []byte("strata"))
		for _, b := range []struct {
			name string
			body []byte
		}{
			{"no body", nil},
			{"form 0", sound},
			{"form 1", withForm(1, sound)},
			{"form 2 with a sound rest", withForm(2, sound)},
			{"form 2 with a random rest", append([]byte{2}, formNoise(40)...)},
			{"form 2, too long", withForm(2, make([]byte, metaLimit+18))},
		} {
			what := c.what + ", " + b.name
			for _, k := range invalidKinds {
				checkOpenRefused(t, fmt.Sprintf("%s, Kind(%d) (ADR 0073 §5, step 1)", what, uint8(k)), c.s, k, name, b.body, mNothing)
			}
			for _, k := range allKinds {
				checkOpenRefused(t, fmt.Sprintf("%s, %v and the zero name (ADR 0073 §5, step 1)", what, k), c.s, k, seal.Name{}, b.body, mNothing)
			}
		}
	}
}

// ADR 0073 §10 and invariant 4 of ADR 0062 §13: in both modes the plaintext that Open
// returns shares no memory with body, the spare capacity of either included.
func TestFormOpenReturnsNewMemory(t *testing.T) {
	eachForm(t, func(t *testing.T, c formCase, k seal.Kind) {
		for _, n := range []int{1, 100, c.limit(k)} {
			plaintext := formNoise(n)
			name := c.nameOf(k, plaintext)
			body := append(make([]byte, 0, n+100), c.bodyOf(k, plaintext)...)
			whole := body[:cap(body)]
			before := bytes.Clone(whole)

			opened, err := c.s.Open(k, name, body)
			if err != nil || !bytes.Equal(opened, plaintext) {
				t.Fatalf("Open of %d bytes gave %d bytes, %v, want the plaintext (ADR 0073 §5)", n, len(opened), err)
			}
			grown := append(opened, bytes.Repeat([]byte{0xee}, 50)...)
			if len(grown) != n+50 || !bytes.Equal(whole, before) {
				t.Errorf("%d bytes: an append to the opened plaintext changed body, want no shared memory (ADR 0073 §10)", n)
			}
			formInvert(opened[:cap(opened)])
			if !bytes.Equal(whole, before) {
				t.Errorf("%d bytes: a change of the opened plaintext changed body, want no shared memory (ADR 0073 §10)", n)
			}

			copy(whole, before)
			opened, err = c.s.Open(k, name, body)
			if err != nil {
				t.Fatalf("Open of %d bytes again: %v, want the plaintext (ADR 0073 §5)", n, err)
			}
			formInvert(whole)
			if !bytes.Equal(opened, plaintext) {
				t.Errorf("%d bytes: a change of body changed the opened plaintext, want no shared memory (ADR 0073 §10)", n)
			}
		}
	})
}

// formInvert changes every byte of b.
func formInvert(b []byte) {
	for i := range b {
		b[i] ^= 0xff
	}
}
