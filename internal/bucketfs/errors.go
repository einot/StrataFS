package bucketfs

// What a call gets for an error of a view, a fetch or a judgement, and what of it goes to the
// log.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §5

import (
	"context"
	"errors"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// judge returns the bare vfs.Status that a call gets for err, or nil for nil, and logs what an
// operator must know. n is the object that the call asked about.
func (f *FS) judge(ctx context.Context, n inode.Number, err error) error {
	if err == nil {
		return nil
	}
	var status vfs.Status
	if errors.As(err, &status) {
		return status
	}
	// A time-out of the store matches the same error as an ended context, so ctx itself says
	// whether somebody still waits.
	if ctx.Err() != nil {
		return vfs.ErrJukebox
	}
	if fault := point.Fault(err); fault != "" {
		f.log.Error("a read broke a contract inside strata", "err", fault)
		return vfs.ErrIO
	}
	if reasonOf(err) != "" {
		f.logLost(n, err)
		return vfs.ErrIO
	}
	return point.StatusOf(err)
}

// reasonOf is the word of the log for what is lost, or "" for an error that is about
// something else.
func reasonOf(err error) string {
	var record *inode.RecordError
	switch {
	case errors.Is(err, block.ErrFault):
		return ""
	case errors.Is(err, block.ErrMissing):
		return "missing"
	case errors.Is(err, seal.ErrNewer):
		return "newer"
	case errors.Is(err, block.ErrDamaged):
		return "damaged"
	case errors.As(err, &record) || errors.Is(err, inode.ErrDamaged):
		// Before "malformed", since such an error can hold that of a tree.
		return "record"
	case errors.Is(err, tree.ErrLayout):
		return "layout"
	case errors.Is(err, tree.ErrMalformed) || errors.Is(err, dir.ErrMalformed):
		return "malformed"
	}
	return ""
}

// logLost logs that something of object n is lost. The text of err stays out of the line,
// since that of a store can be in it.
func (f *FS) logLost(n inode.Number, err error) {
	var (
		failed     *block.Error
		record     *inode.RecordError
		newer      *inode.VersionError
		newerBlock *seal.BlockVersionError
		badTree    *tree.MalformedError
		badDir     *dir.MalformedError
		ref        block.Ref
		rule       string
		version    uint8
		isVersion  bool
	)
	// The order is from the inside to the outside: a later one replaces what an earlier one
	// said.
	if errors.As(err, &badDir) {
		ref = badDir.Ref
		if isVersion = badDir.Rule == dir.RuleVersion; isVersion {
			version = badDir.Version
		} else {
			rule = badDir.Rule.String()
		}
	}
	if errors.As(err, &badTree) {
		ref = badTree.Ref
		if isVersion = badTree.Rule == tree.RuleVersion; isVersion {
			version = badTree.Version
		} else {
			rule = badTree.Rule.String()
		}
	}
	if errors.As(err, &failed) {
		ref = failed.Ref
	}
	if errors.As(err, &newer) {
		version, isVersion = newer.Version, true
		if newer.Number != 0 {
			n = newer.Number
		}
	}
	if errors.As(err, &record) {
		rule = record.Rule.String()
		if record.Number != 0 {
			n = record.Number
		}
	}

	attrs := []any{"inode", uint64(n), "reason", reasonOf(err)}
	if ref != (block.Ref{}) {
		attrs = append(attrs, "block", ref.Key(), "kind", ref.Kind.String())
	}
	if rule != "" {
		attrs = append(attrs, "rule", rule)
	}
	if isVersion {
		attrs = append(attrs, "version", version)
	}
	if errors.As(err, &newerBlock) {
		attrs = append(attrs, "block_version", newerBlock.Version)
	}
	f.log.Error("an object of the filesystem cannot be read", attrs...)
}

// logMismatch logs that an entry of directory d names n, and that the record of n says
// something else. reason is free, type or parent.
func (f *FS) logMismatch(d, n inode.Number, reason string) {
	f.log.Error("a name does not match its object", "directory", uint64(d), "inode", uint64(n), "reason", reason)
}
