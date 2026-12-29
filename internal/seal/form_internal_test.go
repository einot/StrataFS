package seal

// A clean-room test of openForm, written from ADR 0073 §5 and ADR 0062 §13 and from the
// signature of the function, without sight of the implementation. It is in the package itself,
// because no caller from outside can make Go refuse a key or a cipher.

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

// If Go refuses to derive a key or to make a cipher, that error says nothing about the block. So
// it is returned as it is, also from the test of a form that strata does not know (ADR 0073 §5,
// step 5 of that test, and ADR 0062 §13, invariant 16).
func TestOpenFormReturnsAnErrorOfGoAsItIs(t *testing.T) {
	own := errors.New("Go refused to make a cipher")
	for _, c := range []struct {
		form byte
		word Compression
	}{
		{0, CompressionNone},
		{0, CompressionDeflate},
		{1, CompressionDeflate},
		{2, CompressionNone},
		{2, CompressionDeflate},
		{255, CompressionNone},
		{255, CompressionDeflate},
	} {
		for _, k := range []Kind{KindData, KindIndirect, KindInodeFile, KindDirent} {
			what := fmt.Sprintf("form %d, compression %v, %v", c.form, c.word, k)
			body := append([]byte{c.form}, bytes.Repeat([]byte("strata"), 10)...)
			calls := 0
			got, err := openForm(k, c.word, body, func(rest []byte) ([]byte, error) {
				calls++
				if !bytes.Equal(rest, body[1:]) {
					t.Errorf("%s: asIs got %d bytes that are not the %d after the form (ADR 0073 §5)", what, len(rest), len(body)-1)
				}
				return nil, own
			})
			if calls == 0 {
				t.Errorf("%s: asIs was not called, want the rest taken as form 0 (ADR 0073 §5)", what)
			}
			if err != own {
				t.Errorf("%s: openForm gives the error %v, want exactly %v (ADR 0073 §5)", what, err, own)
			}
			if errors.Is(err, ErrNewer) || errors.Is(err, ErrCorrupt) {
				t.Errorf("%s: the error %v matches ErrNewer or ErrCorrupt, want neither (ADR 0062 §13, invariant 16)", what, err)
			}
			if got != nil {
				t.Errorf("%s: openForm gave %d bytes beside an error, want nil (ADR 0062 §13, invariant 4)", what, len(got))
			}
		}
	}
}
