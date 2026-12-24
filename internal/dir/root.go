package dir

import "strata/internal/seal"

// CheckRoot returns a *MalformedError if r breaks a rule of ADR 0066 §9. It
// fetches nothing, so it cannot say whether Size and Count are those of the top
// block, and it does not judge RuleHash, which needs the key.
func CheckRoot(r Root) error {
	return checkRoot(r, realLimits())
}

// checkRoot is CheckRoot with other limits. Only the edge between the Leaf form
// and the Tree form follows them.
func checkRoot(r Root, l limits) error {
	if r.Depth > MaxDepth {
		return malformed(RuleRootDepth)
	}
	if !sizeFits(r.Size, r.Count) {
		return malformed(RuleRootSize)
	}

	// Each case is one form of ADR 0066 §2.
	named := r.Name != seal.Name{}
	var sound bool
	content := 0
	switch {
	case r.Size == 0: // Empty
		sound = r.Depth == 0 && !named
	case r.Size <= InlineSize: // Inline
		sound = r.Depth == 0 && !named
		content = int(r.Size)
	case r.Size <= uint64(l.leaf): // Leaf
		sound = r.Depth == 0 && named
	default: // Tree
		sound = r.Depth > 0 && named
	}
	if !sound {
		return malformed(RuleRootShape)
	}
	for _, b := range r.Inline[content:] {
		if b != 0 {
			return malformed(RuleRootInline)
		}
	}
	if content == 0 {
		return nil
	}

	// The rules end with RuleEnd here, and RuleChild is not judged (ADR 0066 §9).
	// Nothing is lost by that: the entries are read with the record's own size
	// and count, so entries that do not have both break RuleEntry or RuleEnd.
	// RuleRootSize has bounded the count to what the content can hold.
	_, err := readEntries(r.Inline[:content], int(r.Count), Whole())
	return err
}
