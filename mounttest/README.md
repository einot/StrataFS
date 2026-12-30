# The test suite through a mount point

This suite tests strata only through its mount point. ADR 0075 describes it. No release contains it.

> **Caution:** Never run it on a machine that you cannot lose. A mount that hangs can block the whole machine. The suite runs on Linux only.

1. Install `nfs-common` and `netbase`.
2. Build strata: `go build -o /tmp/strata ./cmd/strata`.
3. Run the suite:
   `MOUNTTEST_MACHINE=throwaway MOUNTTEST_STRATA=/tmp/strata MOUNTTEST_KIND=format3 go test -C mounttest -race -count=1 -v -p 1 -timeout 14m ./...`
4. Make sure that no test failed and that no test was skipped.

> **Caution:** The next run deletes the directory of a run that failed, with its history, its logs and its report.

5. If a test failed, go to [If a test fails](#if-a-test-fails) before you continue.
6. Run the second kind of mount, which answers a change of names before it is stored:
   `MOUNTTEST_MACHINE=throwaway MOUNTTEST_STRATA=/tmp/strata MOUNTTEST_KIND=format3-async go test -C mounttest -race -count=1 -v -timeout 14m -run '^(TestLocalDirectory|TestMount|TestCrash)$' .`
7. Make sure that no test failed and that no test was skipped.

Without `MOUNTTEST_MACHINE`, `go test ./...` runs only the tests that need no mount.

Do not give a shorter `-timeout`. The suite starts no step in the last 7 minutes, so that it can always clean up and report.

The suite also builds strata with a fault on purpose, from the patches in `faults/`. One patch, `late-answer`, makes no fault: its strata only answers late, so that a crash can come between the storing and the answer. The suite needs `git` and `go` for these builds. If you change the code under a patch, renew the patch in the same pull request.

## If a test fails

1. Read the class in the report:
   - `wrong`: a call gave a result that is not legal.
   - `hang`: a call did not end in time.
   - `ended`: strata ended without being asked.
   - `harness`: the suite itself failed. This says nothing about strata.

> **Caution:** The next run of the suite deletes the directory of every run that failed, with its report and its history. Copy what you need first.

2. Copy the lines of the history from the report into a file outside these directories.
3. Run the command at the end of the report. Give the absolute path of that file. The command runs only `TestReplay`, which deletes no run that was kept.
4. Make sure that the same failure comes. If it does not, note that in the issue.
