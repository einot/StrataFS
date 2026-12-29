package seal

// Clean-room tests of openBody, written from ADR 0073 §5 and §18 and ADR 0062 §13 and from the
// signature of the function, without sight of the implementation. They are in the package itself,
// because no caller from outside can make Go refuse a key or a cipher, or see that a body was not
// read.

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

// eachBlockVersionOwn runs f for each kind and for each version that a filesystem can hold in part
// C2a. other is the other known version.
func eachBlockVersionOwn(f func(what string, k Kind, own, other byte)) {
	for _, own := range []byte{versionRegular, versionEncrypted} {
		for _, k := range []Kind{KindData, KindIndirect, KindInodeFile, KindDirent} {
			f(fmt.Sprintf("a filesystem of version %d, %v", own, k), k, own, own^1)
		}
	}
}

// callOpenBody calls openBody with a body of this version, and with an open that gives plaintext
// and fails. It returns how often open was called, and checks that open gets what follows the
// version byte.
func callOpenBody(t *testing.T, what string, k Kind, own, version byte, plaintext []byte, fails error) (got []byte, calls int, err error) {
	t.Helper()
	body := append([]byte{version}, bytes.Repeat([]byte("strata"), 10)...)
	got, err = openBody(k, own, body, func(rest []byte) ([]byte, error) {
		calls++
		if !bytes.Equal(rest, body[1:]) {
			t.Errorf("%s: open got %d bytes that are not the %d after the block version (ADR 0073 §5)", what, len(rest), len(body)-1)
		}
		return plaintext, fails
	})
	return got, calls, err
}

// The numbers are in the format, so they never change (ADR 0073 §3).
func TestBlockVersionNumbers(t *testing.T) {
	if versionRegular != 0 || versionEncrypted != 1 {
		t.Errorf("the block versions are %d for regular and %d for encrypted, want 0 and 1 (ADR 0073 §3)", versionRegular, versionEncrypted)
	}
}

// If Go refuses to derive a key or to make a cipher, that error says nothing about the block. So
// it is returned as it is, also from the test of a version that strata does not know (ADR 0073 §5,
// step 5 of that test, and ADR 0062 §13, invariant 16).
func TestOpenBodyReturnsAnErrorOfGoAsItIs(t *testing.T) {
	refused := errors.New("Go refused to make a cipher")
	eachBlockVersionOwn(func(what string, k Kind, own, _ byte) {
		for _, version := range []byte{own, 2, 255} {
			what := fmt.Sprintf("%s, a body of version %d", what, version)
			got, calls, err := callOpenBody(t, what, k, own, version, nil, refused)
			if calls != 1 {
				t.Errorf("%s: open was called %d times, want once (ADR 0073 §5)", what, calls)
			}
			if err != refused {
				t.Errorf("%s: openBody gives the error %v, want exactly %v (ADR 0073 §5)", what, err, refused)
			}
			if errors.Is(err, ErrNewer) || errors.Is(err, ErrCorrupt) {
				t.Errorf("%s: the error %v matches ErrNewer or ErrCorrupt, want neither (ADR 0062 §13, invariant 16)", what, err)
			}
			if got != nil {
				t.Errorf("%s: openBody gave %d bytes beside an error, want nil (ADR 0062 §13, invariant 4)", what, len(got))
			}
		}
	})
}

// The version that the filesystem can hold: what open gives is the plaintext, and damage stays
// damage (ADR 0073 §5).
func TestOpenBodyOfTheVersionOfTheFilesystem(t *testing.T) {
	plaintext := []byte("the plaintext")
	eachBlockVersionOwn(func(what string, k Kind, own, _ byte) {
		got, calls, err := callOpenBody(t, what, k, own, own, plaintext, nil)
		if calls != 1 || err != nil || !bytes.Equal(got, plaintext) {
			t.Errorf("%s: openBody of its own version = %q, %v after %d calls of open, want %q after one (ADR 0073 §5)", what, got, err, calls, plaintext)
		}

		got, calls, err = callOpenBody(t, what, k, own, own, nil, fmt.Errorf("the tag fails: %w", ErrCorrupt))
		var newer *BlockVersionError
		if calls != 1 || got != nil || !errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNewer) || errors.As(err, &newer) {
			t.Errorf("%s: openBody of its own version, damaged = %d bytes, %v after %d calls of open, want ErrCorrupt alone after one (ADR 0073 §5)", what, len(got), err, calls)
		}
	})
}

// The other known version is damage, and nothing after its first byte is read (ADR 0073 §5, and
// ADR 0062 §13, invariant 17). Here open would succeed.
func TestOpenBodyNeverReadsTheOtherKnownVersion(t *testing.T) {
	eachBlockVersionOwn(func(what string, k Kind, own, other byte) {
		what = fmt.Sprintf("%s, a body of version %d", what, other)
		got, calls, err := callOpenBody(t, what, k, own, other, []byte("the plaintext"), nil)
		if calls != 0 {
			t.Errorf("%s: open was called %d times, want never (ADR 0073 §5)", what, calls)
		}
		if !errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNewer) {
			t.Errorf("%s: openBody gives the error %v, want one that matches ErrCorrupt and not ErrNewer (ADR 0073 §5)", what, err)
		}
		if got != nil {
			t.Errorf("%s: openBody gave %d bytes, want nil (ADR 0062 §13, invariant 4)", what, len(got))
		}
	})
}

// The test of a version that strata does not know (ADR 0073 §5). If open succeeds, only the first
// byte is wrong, and the plaintext is never returned. If it finds damage, the block is newer.
func TestOpenBodyOfAnUnknownVersion(t *testing.T) {
	eachBlockVersionOwn(func(what string, k Kind, own, _ byte) {
		for _, version := range []byte{2, 255} {
			what := fmt.Sprintf("%s, a body of version %d", what, version)

			got, calls, err := callOpenBody(t, what, k, own, version, []byte("the plaintext"), nil)
			if calls != 1 {
				t.Errorf("%s with a sound rest: open was called %d times, want once (ADR 0073 §5)", what, calls)
			}
			if !errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNewer) {
				t.Errorf("%s with a sound rest: openBody gives the error %v, want one that matches ErrCorrupt and not ErrNewer (ADR 0073 §5)", what, err)
			}
			if got != nil {
				t.Errorf("%s with a sound rest: openBody gave %d bytes, want nil (ADR 0073 §5)", what, len(got))
			}

			got, calls, err = callOpenBody(t, what, k, own, version, nil, fmt.Errorf("the name is another: %w", ErrCorrupt))
			if calls != 1 {
				t.Errorf("%s with a bad rest: open was called %d times, want once (ADR 0073 §5)", what, calls)
			}
			var newer *BlockVersionError
			if !errors.As(err, &newer) {
				t.Errorf("%s with a bad rest: openBody gives the error %v, want a *BlockVersionError (ADR 0073 §5)", what, err)
			} else if want := (BlockVersionError{Kind: k, Version: version}); *newer != want {
				t.Errorf("%s with a bad rest: the *BlockVersionError is %+v, want %+v (ADR 0073 §5)", what, *newer, want)
			}
			if !errors.Is(err, ErrNewer) || errors.Is(err, ErrCorrupt) {
				t.Errorf("%s with a bad rest: the error %v must match ErrNewer and not ErrCorrupt (ADR 0073 §5)", what, err)
			}
			if got != nil {
				t.Errorf("%s with a bad rest: openBody gave %d bytes, want nil (ADR 0062 §13, invariant 4)", what, len(got))
			}
		}
	})
}
