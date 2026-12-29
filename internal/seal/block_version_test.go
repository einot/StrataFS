// Clean-room tests of the block version, the first byte of every body, written from ADR 0073
// §3, §5, §14, §16 and §18 (part C2a) and ADR 0062 §3 and §13 without sight of the
// implementation.
//
// They cover these properties of ADR 0073 §16, in both modes and with both words:
//   - 6 and 7;
//   - 9 and 10 for the versions 0 and 1, by the table of part C2a in §18.
//
// They also cover the end of invariant 4 of ADR 0062 §13: Open returns new memory.
//
// Part C2b makes the versions 2 and 3 known. It changes blockVersionCase.unknown, and
// TestBlockVersionThatSealWrites for data that shrinks. Where a test here tries only a few unknown
// versions, they are 4 and 255, which stay unknown.
package seal_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"testing"

	"strata/internal/seal"
)

// blockVersionChunk is the max-chunk of the sealers here, the smallest one.
const blockVersionChunk = 4096

// blockVersionCase is one sealer, and what this test knows of its filesystem.
type blockVersionCase struct {
	what      string
	s         seal.Sealer
	encrypted bool
	word      seal.Compression
	d         derived
}

// blockVersionCases are a sealer for each mode with each word.
func blockVersionCases(t *testing.T) []blockVersionCase {
	t.Helper()
	var cases []blockVersionCase
	for _, encryption := range []string{wordNone, wordAES} {
		for _, w := range compressionWords {
			lines := wordLines(encryption, w.word, fmt.Sprint(blockVersionChunk), goldenID())
			object := withRightCheck(encryption, goldenID(), lines...)
			c := blockVersionCase{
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

// eachBlockVersionCase runs f for each of blockVersionCases and each kind.
func eachBlockVersionCase(t *testing.T, f func(t *testing.T, c blockVersionCase, k seal.Kind)) {
	t.Helper()
	for _, c := range blockVersionCases(t) {
		for _, k := range allKinds {
			t.Run(c.what+"/"+kindWords[k], func(t *testing.T) { f(t, c, k) })
		}
	}
}

// limit is the longest plaintext of kind k (ADR 0062 §12).
func (c blockVersionCase) limit(k seal.Kind) int {
	if k == seal.KindData {
		return blockVersionChunk
	}
	return metaLimit
}

// maxBody is the longest body of kind k (ADR 0073 §3).
func (c blockVersionCase) maxBody(k seal.Kind) int {
	if c.encrypted {
		return c.limit(k) + 17
	}
	return c.limit(k) + 1
}

func (c blockVersionCase) nameOf(k seal.Kind, plaintext []byte) seal.Name {
	if c.encrypted {
		return c.d.nameOf(k, plaintext)
	}
	return plainName(plaintext)
}

// bodyOf is the body that this test makes itself, of the version that the filesystem can hold.
func (c blockVersionCase) bodyOf(k seal.Kind, plaintext []byte) []byte {
	if c.encrypted {
		return c.d.bodyOf(k, plaintext)
	}
	return plainBody(plaintext)
}

// own is the version that the filesystem can hold: 0 is a regular block, and 1 is an encrypted
// one (ADR 0073 §3, §18).
func (c blockVersionCase) own() byte {
	if c.encrypted {
		return 1
	}
	return 0
}

// other is the version that strata knows and that the filesystem cannot hold (ADR 0073 §18).
func (c blockVersionCase) other() byte {
	if c.encrypted {
		return 0
	}
	return 1
}

// unknown are the versions that strata does not know in part C2a (ADR 0073 §18).
func (c blockVersionCase) unknown() []byte {
	var versions []byte
	for version := 2; version <= 255; version++ {
		versions = append(versions, byte(version))
	}
	return versions
}

// withBlockVersion returns body with another first byte, in a new array.
func withBlockVersion(version byte, body []byte) []byte {
	changed := bytes.Clone(body)
	changed[0] = version
	return changed
}

// blockVersionNoise is n bytes that no compressor makes shorter, the same ones at each call.
func blockVersionNoise(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(73)).Read(b)
	return b
}

// checkNewer opens a body with a block version that strata does not know. The error must match
// ErrNewer alone, have the text of ADR 0073 §5, and hold a *BlockVersionError with the kind that
// was asked for and the first byte of the body.
func (c blockVersionCase) checkNewer(t *testing.T, what string, k seal.Kind, name seal.Name, body []byte) {
	t.Helper()
	what = fmt.Sprintf("version %d, %s (ADR 0073 §5)", body[0], what)
	checkOpenRefused(t, what, c.s, k, name, body, mNewer)
	_, err := c.s.Open(k, name, body)
	want := fmt.Sprintf("a block of kind %s has block version %d: a version that this release of strata does not know", kindWords[k], body[0])
	if err != nil && err.Error() != want {
		t.Errorf("%s: Open says %q, want %q", what, err, want)
	}
	var newer *seal.BlockVersionError
	if !errors.As(err, &newer) {
		t.Errorf("%s: Open gives the error %v, want one that holds a *BlockVersionError", what, err)
	} else if want := (seal.BlockVersionError{Kind: k, Version: body[0]}); *newer != want {
		t.Errorf("%s: the *BlockVersionError is %+v, want %+v", what, *newer, want)
	}
}

// checkDamage opens a body that is damaged. The error must match ErrCorrupt alone, and hold no
// *BlockVersionError (ADR 0073 §16, property 10).
func (c blockVersionCase) checkDamage(t *testing.T, what string, k seal.Kind, name seal.Name, body []byte) {
	t.Helper()
	checkOpenRefused(t, what, c.s, k, name, body, mCorrupt)
	var newer *seal.BlockVersionError
	if _, err := c.s.Open(k, name, body); errors.As(err, &newer) {
		t.Errorf("%s: Open gives the error %v, which holds a *BlockVersionError, want none for damage (ADR 0073 §5)", what, err)
	}
}

// checkOther opens a body that begins with the other known version. It is damage, and the text is
// the one that ADR 0073 §14 pins for the mode.
func (c blockVersionCase) checkOther(t *testing.T, what string, k seal.Kind, name seal.Name, body []byte) {
	t.Helper()
	what = fmt.Sprintf("version %d, and then %s (ADR 0073 §5)", body[0], what)
	c.checkDamage(t, what, k, name, body)
	want := "a block of kind " + kindWords[k] + " is encrypted, and this filesystem is not: the stored bytes are damaged or altered"
	if c.encrypted {
		want = "a block of kind " + kindWords[k] + " is not encrypted, and this filesystem is: the stored bytes are damaged or altered"
	}
	if _, err := c.s.Open(k, name, body); err != nil && err.Error() != want {
		t.Errorf("%s: Open says %q, want %q (ADR 0073 §14)", what, err, want)
	}
}

// Property 6 of ADR 0073 §16, with data that shrinks and with data that does not.
//
// The exact body is compared only where no part of ADR 0073 may give a compressed version: with
// compression none, and for data that does not shrink.
func TestBlockVersionRoundTrip(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		for _, content := range []struct {
			name    string
			bytes   func(n int) []byte
			shrinks bool
		}{
			{"data that shrinks", pat, true},
			{"data that does not shrink", blockVersionNoise, false},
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
						t.Errorf("%s: the body of %d bytes is not the one of version %d that this test makes (ADR 0073 §3)", what, len(body), c.own())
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
func TestBlockVersionMaxBody(t *testing.T) {
	for _, c := range blockVersionCases(t) {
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

// Property 7 of ADR 0073 §16, and for part C2a more than that: Seal compresses nothing yet. So it
// writes version 0 in a plain filesystem and version 1 in an encrypted one with compression
// deflate too, also for data that shrinks.
//
// Part C2b changes that one case. With deflate, data that shrinks then gets version 2 or 3 as
// data, and version 2 as inode-file in a plain filesystem (ADR 0073 §8). Every other case here
// stays.
func TestBlockVersionThatSealWrites(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		for _, content := range []struct {
			name      string
			plaintext []byte
		}{
			{"nothing", nil},
			{"6 bytes", []byte("strata")},
			{"zero bytes, which shrink most", make([]byte, c.limit(k))},
			{"a pattern, which shrinks", pat(c.limit(k))},
			{"text, which shrinks", bytes.Repeat([]byte("strata "), 500)},
			{"noise, which does not shrink", blockVersionNoise(c.limit(k))},
		} {
			what := content.name + " (ADR 0073 §16, property 7, and §18)"
			body, err := c.s.Seal(k, content.plaintext, c.nameOf(k, content.plaintext))
			if err != nil || len(body) == 0 {
				t.Errorf("%s: Seal gave %d bytes, %v, want a body", what, len(body), err)
				continue
			}
			if body[0] != c.own() {
				t.Errorf("%s: the body has block version %d, want %d", what, body[0], c.own())
			}
			if !bytes.Equal(body, c.bodyOf(k, content.plaintext)) {
				t.Errorf("%s: the body of %d bytes is not the one of version %d that this test makes", what, len(body), c.own())
			}
		}
	})
}

// Property 9 of ADR 0073 §16 for version 0 in a plain filesystem, and for version 1 in an
// encrypted one. This test makes each body, so it does not depend on Seal.
func TestBlockVersionOfTheFilesystemOpens(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		for _, n := range []int{0, 1, 15, 16, 17, 1000, c.limit(k)} {
			for _, plaintext := range [][]byte{pat(n), blockVersionNoise(n)} {
				body := c.bodyOf(k, plaintext)
				if body[0] != c.own() {
					t.Fatalf("the body of this test begins with %d, want %d (ADR 0073 §3)", body[0], c.own())
				}
				what := fmt.Sprintf("version %d of %d bytes (ADR 0073 §16, property 9)", c.own(), n)
				checkOpens(t, what, c.s, k, c.nameOf(k, plaintext), body, plaintext)
			}
		}
	})
}

// Property 10 of ADR 0073 §16 for a version that strata does not know: only the first byte is
// wrong, so it is damage.
func TestBlockVersionUnknownWithASoundRestIsDamage(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		for _, plaintext := range [][]byte{nil, []byte("strata"), blockVersionNoise(100)} {
			name, body := c.nameOf(k, plaintext), c.bodyOf(k, plaintext)
			for _, version := range c.unknown() {
				what := fmt.Sprintf("version %d, and then the rest of a sound body of %d bytes (ADR 0073 §5)", version, len(plaintext))
				c.checkDamage(t, what, k, name, withBlockVersion(version, body))
			}
		}
		full := blockVersionNoise(c.limit(k))
		for _, version := range []byte{4, 255} {
			what := fmt.Sprintf("version %d, and then the rest of a sound body of the longest plaintext (ADR 0073 §5)", version)
			c.checkDamage(t, what, k, c.nameOf(k, full), withBlockVersion(version, c.bodyOf(k, full)))
		}
	})
}

// Property 10 of ADR 0073 §16 for a version that strata does not know, whose rest is not sound:
// it is newer, and no damage.
func TestBlockVersionUnknownIsNewer(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		plaintext := []byte("strata")
		name, body := c.nameOf(k, plaintext), c.bodyOf(k, plaintext)
		altered := bytes.Clone(body)
		altered[len(altered)-1] ^= 1
		for _, version := range c.unknown() {
			c.checkNewer(t, "another byte is changed too", k, name, withBlockVersion(version, altered))
			for _, n := range []int{1, 15, 16, 17, 100} {
				c.checkNewer(t, fmt.Sprintf("and then %d random bytes", n), k, name, append([]byte{version}, blockVersionNoise(n)...))
			}
			c.checkNewer(t, "and then nothing, under the name of a plaintext that is not empty", k, name, []byte{version})
			if c.encrypted {
				other := c.d.sealAs(k, name, []byte("another plaintext"))
				c.checkNewer(t, "and then a rest whose tag passes, but not its name", k, name, withBlockVersion(version, other))
			}
		}

		// The longest body that a version may have (ADR 0073 §3).
		full := blockVersionNoise(c.maxBody(k))
		for _, version := range []byte{4, 255} {
			c.checkNewer(t, "a body of MaxBody bytes", k, name, withBlockVersion(version, full))
		}
	})
}

// Property 10 of ADR 0073 §16, and §5: an encrypted filesystem never compares a rest with the name
// of a regular block. So an unknown version and then the true plaintext is newer, and not damage.
func TestBlockVersionUnknownBeforeThePlaintextIsNewer(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		if !c.encrypted {
			return // here that is a sound rest: TestBlockVersionUnknownWithASoundRestIsDamage
		}
		for _, n := range []int{0, 6, 100} {
			plaintext := blockVersionNoise(n)
			what := fmt.Sprintf("and then the true plaintext of %d bytes", n)
			for _, version := range c.unknown() {
				body := append([]byte{version}, plaintext...)
				c.checkNewer(t, what+", under its keyed name", k, c.d.nameOf(k, plaintext), body)
				c.checkNewer(t, what+", under its SHA-256", k, plainName(plaintext), body)
			}
		}
	})
}

// The text of ADR 0073 §5 for data and version 4, as the ADR prints it: of a BlockVersionError
// itself, and of the error of Open.
func TestBlockVersionErrorText(t *testing.T) {
	const want = "a block of kind data has block version 4: a version that this release of strata does not know"
	newer := &seal.BlockVersionError{Kind: seal.KindData, Version: 4}
	if got := newer.Error(); got != want {
		t.Errorf("a BlockVersionError for data and version 4 says %q, want %q (ADR 0073 §5)", got, want)
	}
	if got := newer.Unwrap(); got != seal.ErrNewer {
		t.Errorf("a BlockVersionError wraps %v, want ErrNewer itself (ADR 0073 §14)", got)
	}
	checkMatch(t, "a BlockVersionError (ADR 0073 §14)", newer, mNewer)
	for _, c := range blockVersionCases(t) {
		_, err := c.s.Open(seal.KindData, c.nameOf(seal.KindData, []byte("strata")), append([]byte{4}, blockVersionNoise(40)...))
		checkMatch(t, c.what+": Open of version 4 (ADR 0073 §5)", err, mNewer)
		if err != nil && err.Error() != want {
			t.Errorf("%s: Open says %q, want %q (ADR 0073 §5)", c.what, err, want)
		}
	}
}

// Property 10 of ADR 0073 §16 for the other known version: a regular block in an encrypted
// filesystem, and an encrypted one in a plain filesystem. The configuration object says what a
// filesystem can hold, and never the byte (§3). So it is damage, whatever follows it.
func TestBlockVersionOfTheOtherModeIsDamage(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		other := c.other()
		plaintext := []byte("strata")
		name, body := c.nameOf(k, plaintext), c.bodyOf(k, plaintext)
		altered := bytes.Clone(body)
		altered[len(altered)-1] ^= 1
		for _, rest := range []struct {
			name string
			body []byte
		}{
			{"the rest of a sound body", withBlockVersion(other, body)},
			{"the rest of a body with another byte changed", withBlockVersion(other, altered)},
			{"nothing", []byte{other}},
			{"1 random byte", append([]byte{other}, blockVersionNoise(1)...)},
			{"100 random bytes", append([]byte{other}, blockVersionNoise(100)...)},
			{"random bytes up to MaxBody", withBlockVersion(other, blockVersionNoise(c.maxBody(k)))},
		} {
			c.checkOther(t, rest.name, k, name, rest.body)
		}
		c.checkOther(t, "nothing, under the name of the empty plaintext", k, c.nameOf(k, nil), []byte{other})

		// A sound block of the other mode, under both names that it could have.
		for _, n := range []int{0, 6, 100} {
			plaintext := blockVersionNoise(n)
			for _, under := range []struct {
				what string
				name seal.Name
			}{
				{"its keyed name", c.d.nameOf(k, plaintext)},
				{"its SHA-256", plainName(plaintext)},
			} {
				if c.encrypted {
					what := fmt.Sprintf("the true plaintext of %d bytes, under %s", n, under.what)
					c.checkOther(t, what, k, under.name, plainBody(plaintext))
				} else {
					what := fmt.Sprintf("%d bytes sealed with a key, under %s", n, under.what)
					c.checkOther(t, what, k, under.name, c.d.sealAs(k, under.name, plaintext))
				}
			}
		}
	})
}

// Property 10 of ADR 0073 §16 for the lengths. The length comes before the version, so a body
// that is too long is damage with every first byte. But for its first byte and its length, each
// of these bodies is sound.
func TestBlockVersionLengths(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		long := blockVersionNoise(c.limit(k) + 1)
		name, body := c.nameOf(k, long), c.bodyOf(k, long)
		if len(body) != c.maxBody(k)+1 {
			t.Fatalf("the body of this test has %d bytes, want one more than MaxBody, %d (ADR 0073 §3)", len(body), c.maxBody(k)+1)
		}
		altered := bytes.Clone(body)
		altered[len(altered)-1] ^= 1
		for version := range 256 {
			what := fmt.Sprintf("version %d, one byte above MaxBody (ADR 0073 §5, step 2)", version)
			c.checkDamage(t, what, k, name, withBlockVersion(byte(version), body))
			c.checkDamage(t, what+", and another byte is changed", k, name, withBlockVersion(byte(version), altered))
		}

		for _, plaintext := range [][]byte{nil, []byte("strata")} {
			name := c.nameOf(k, plaintext)
			what := fmt.Sprintf("under the name of %d bytes (ADR 0073 §5, steps 2 and 3)", len(plaintext))
			c.checkDamage(t, "a nil body "+what, k, name, nil)
			c.checkDamage(t, "a body of 0 bytes "+what, k, name, []byte{})
			if !c.encrypted {
				continue
			}
			for n := 1; n <= 16; n++ {
				short := bytes.Clone(c.bodyOf(k, plaintext)[:n])
				c.checkDamage(t, fmt.Sprintf("version %d of %d bytes %s", short[0], n, what), k, name, short)
			}
		}
	})
}

// ADR 0073 §5, step 1: a fault of the caller comes before the length and the version.
func TestBlockVersionAWrongArgumentComesFirst(t *testing.T) {
	for _, c := range blockVersionCases(t) {
		name := c.nameOf(seal.KindData, []byte("strata"))
		sound := c.bodyOf(seal.KindData, []byte("strata"))
		for _, b := range []struct {
			name string
			body []byte
		}{
			{"no body", nil},
			{"version 0", withBlockVersion(0, sound)},
			{"version 1", withBlockVersion(1, sound)},
			{"version 4 with a sound rest", withBlockVersion(4, sound)},
			{"version 4 with a random rest", append([]byte{4}, blockVersionNoise(40)...)},
			{"version 4, too long", withBlockVersion(4, make([]byte, metaLimit+18))},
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

// ADR 0073 §14 and invariant 4 of ADR 0062 §13: in both modes the plaintext that Open returns
// shares no memory with body, the spare capacity of either included.
func TestBlockVersionOpenReturnsNewMemory(t *testing.T) {
	eachBlockVersionCase(t, func(t *testing.T, c blockVersionCase, k seal.Kind) {
		for _, n := range []int{1, 100, c.limit(k)} {
			plaintext := blockVersionNoise(n)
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
				t.Errorf("%d bytes: an append to the opened plaintext changed body, want no shared memory (ADR 0073 §14)", n)
			}
			blockVersionInvert(opened[:cap(opened)])
			if !bytes.Equal(whole, before) {
				t.Errorf("%d bytes: a change of the opened plaintext changed body, want no shared memory (ADR 0073 §14)", n)
			}

			copy(whole, before)
			opened, err = c.s.Open(k, name, body)
			if err != nil {
				t.Fatalf("Open of %d bytes again: %v, want the plaintext (ADR 0073 §5)", n, err)
			}
			blockVersionInvert(whole)
			if !bytes.Equal(opened, plaintext) {
				t.Errorf("%d bytes: a change of body changed the opened plaintext, want no shared memory (ADR 0073 §14)", n)
			}
		}
	})
}

// blockVersionInvert changes every byte of b.
func blockVersionInvert(b []byte) {
	for i := range b {
		b[i] ^= 0xff
	}
}
