package volume_test

// Test 19 of ADR 0067 §13: two runs of strata admin create in one bucket, in every order of their
// requests, and several at once. Also a mount between the write of fsinfo and its read.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/volume"
)

// TestRunFinishedByAnother covers test 19 of ADR 0067 §13 for one key: run 2 finishes with
// --resume what run 1 has begun. Run 1 gets text 18, and its key opens the filesystem.
func TestRunFinishedByAnother(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		b := newRunBucket(t, encrypted)
		c := b.judged("run 1, which run 2 overtakes", false, nil)
		var config seal.Config
		c.s.afterNumber(1, func() {
			config = b.judged("run 2 with --resume", true, nil).wantCreated(resumeRequests...)
		})
		c.wantStopped(b.ctx, stopped(18), createInDoubt...)
		b.wantOpens(c.what, config)
		if own := unlocked(t, c.lastWrite(configKey), c.key).Config(); config != own {
			t.Errorf("run 2 gives the Config %+v, want %+v, that of the strata-config of run 1 (ADR 0067 §6)", config, own)
		}
	})
}

// TestRunsWithTwoKeys covers test 19 of ADR 0067 §13 for two runs that each make a key: the
// one that stops gets text 12, and --resume with its key is refused.
func TestRunsWithTwoKeys(t *testing.T) {
	b := newRunBucket(t, true)
	one := b.prepare("run 1", false, nil)
	two := b.prepare("run 2 with another key", false, nil)
	two.key = randomKey(t)
	for _, c := range []*creation{one, two} {
		c.keyless = true
		c.mustJudge()
	}

	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	one.s.afterNumber(3, cancel)
	one.wantStopped(ctx, stopped(19, context.Canceled), createRequests[:3]...)
	two.wantStopped(b.ctx, stopped(12), createRequests[:2]...)

	again := b.prepare("--resume with the key of run 2", true, nil)
	again.key = two.key
	if err := again.judge(); !errors.Is(err, policy.ErrKeyMismatch) {
		t.Errorf("%s: JudgeCreation = %v, want an error that matches %q (ADR 0067 §6)", again.what, err, policy.ErrKeyMismatch)
	}
	b.wantWayOn("--resume with the key of run 1", 19, nil)
}

// TestRunWithAMountBetween covers test 19 of ADR 0067 §13: fsinfo is stored without a reply,
// and a mount stores a point before the read. Text 18 names no other run as a fact (§6).
func TestRunWithAMountBetween(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		b := newRunBucket(t, encrypted)
		c := b.judged("a mount stores a point before the read", false, nil)
		c.s.scriptWriteAt(4, writeLost)
		c.s.afterNumber(4, func() { b.filesystem().mount(nil).wantStored("the mount between") })
		c.wantStopped(b.ctx, stopped(18), createInDoubt...)
		b.wantOpens(c.what, unlocked(t, c.lastWrite(configKey), c.key).Config())
	})
}

// ending is how a run ended.
type ending struct {
	c      *creation
	config seal.Config
	err    error
}

// wantOneCreated checks the bucket after several runs: exactly one made the filesystem, each
// object was stored once, and the filesystem opens. refused checks each other run.
func (b *runBucket) wantOneCreated(what string, ends []ending, refused func(e ending)) {
	b.t.Helper()
	var made []ending
	for _, e := range ends {
		if e.err == nil {
			made = append(made, e)
			continue
		}
		refused(e)
	}
	if len(made) != 1 {
		b.t.Errorf("%s: %d of %d runs made the filesystem, want exactly one (ADR 0067 §6)", what, len(made), len(ends))
		return
	}
	for _, key := range []string{configKey, fsinfoKey} {
		if n := b.timesStored(key); n != 1 {
			b.t.Errorf("%s: %s was stored %d times, want once (ADR 0067 §6)", what, key, n)
		}
	}
	b.wantOpens(what, made[0].config)
}

// twoRuns are two runs that have not begun. start gives what each does in its goroutine.
type twoRuns struct {
	b     *runBucket
	c     [2]*creation
	start [2]func() (seal.Config, error)
}

// runnable is what a run does in a goroutine once its bucket was accepted. Its key is made
// here, in the goroutine of the test.
func (c *creation) runnable() func() (seal.Config, error) {
	c.b.t.Helper()
	key := c.newKey()
	return func() (seal.Config, error) { return c.runWith(c.b.ctx, key) }
}

// turn is one choice: the run that went on, and whether the other one waited too.
type turn struct {
	run  int
	both bool
}

// maxOrders bounds the orders of all pairs together, so that they cannot grow unnoticed.
const maxOrders = 300

// play lets the requests of two runs go on one at a time. Each run waits before a request
// for which choice is true. path says which run goes on at each turn, and after its end the
// first one that waits does. It returns the turns and how the runs ended.
func play(t *testing.T, two twoRuns, choice func(r request) bool, path []int) ([]turn, []ending) {
	t.Helper()
	type event struct {
		run   int
		ended bool
	}
	events := make(chan event)
	quit := make(chan struct{})
	defer close(quit)
	var open [2]chan struct{}
	for i := range open {
		open[i] = make(chan struct{})
		two.c[i].s.beforeEach(func(_ int, r request) {
			if !choice(r) {
				return
			}
			select {
			case events <- event{i, false}:
			case <-quit:
				return
			}
			select {
			case <-open[i]:
			case <-quit:
			}
		})
	}
	ends := make([]ending, 2)
	for i, start := range two.start {
		go func() {
			config, err := start()
			ends[i] = ending{two.c[i], config, err}
			select {
			case events <- event{i, true}:
			case <-quit:
			}
		}()
	}

	var waiting [2]bool
	var turns []turn
	for active := 2; ; active = 1 {
		for ; active > 0; active-- {
			select {
			case e := <-events:
				waiting[e.run] = !e.ended
			case <-time.After(waitBound):
				t.Fatalf("after the turns %v, a run neither sends a request nor ends in %v", turns, waitBound)
			}
		}
		if !waiting[0] && !waiting[1] {
			return turns, ends
		}
		next := turn{both: waiting[0] && waiting[1]}
		if !waiting[0] {
			next.run = 1
		}
		if n := len(turns); n < len(path) {
			if !waiting[path[n]] {
				t.Fatalf("after the turns %v, run %d does not wait as it did before, so this test cannot go through the orders", turns, path[n]+1)
			}
			next.run = path[n]
		}
		turns = append(turns, next)
		waiting[next.run] = false
		open[next.run] <- struct{}{}
	}
}

// eachOrder goes through every order of the requests of two runs, depth first, and returns
// how many there are. prepare makes a new bucket for each.
func eachOrder(t *testing.T, what string, choice func(r request) bool, prepare func() twoRuns, refused func(e ending)) int {
	t.Helper()
	var path []int
	for orders := 1; ; orders++ {
		if orders > maxOrders {
			t.Fatalf("%s: more than %d orders", what, maxOrders)
		}
		two := prepare()
		turns, ends := play(t, two, choice, path)
		order := make([]string, len(turns))
		for i, one := range turns {
			order[i] = fmt.Sprint(one.run + 1)
		}
		how := fmt.Sprintf("%s, in the order %s", what, strings.Join(order, " "))
		for _, c := range two.c {
			c.what += ", in the order " + strings.Join(order, " ")
		}
		two.b.wantOneCreated(how, ends, refused)

		// The next order differs at the last turn at which run 2 could have gone on instead.
		last := len(turns) - 1
		for last >= 0 && (!turns[last].both || turns[last].run == 1) {
			last--
		}
		if last < 0 {
			return orders
		}
		path = path[:0]
		for _, one := range turns[:last] {
			path = append(path, one.run)
		}
		path = append(path, 1)
	}
}

// TestRunsInEveryOrder covers test 19 of ADR 0067 §13: two creations, two runs with
// --resume, and one of each, at each interleaving of their requests.
func TestRunsInEveryOrder(t *testing.T) {
	total := 0
	every := func(request) bool { return true }

	eachProtection(t, func(t *testing.T, encrypted bool) {
		orders := eachOrder(t, "two creations", every, func() twoRuns {
			two := twoRuns{b: newRunBucket(t, encrypted)}
			for i := range two.c {
				two.c[i] = two.b.judged(fmt.Sprintf("creation %d of two", i+1), false, nil)
				two.start[i] = two.c[i].runnable()
			}
			return two
		}, func(e ending) {
			e.c.wantStop(e.config, e.err, stopped(12))
			e.c.wantRequests(createRequests[:2]...)
		})
		if orders != 20 {
			t.Errorf("two creations have %d orders, want 20: 4 requests and 2, and the first is of the run with 4", orders)
		}
		total += orders

		orders = eachOrder(t, "two runs with --resume", every, func() twoRuns {
			two := twoRuns{b: newResumable(t, encrypted)}
			for i := range two.c {
				two.c[i] = two.b.judged(fmt.Sprintf("run %d of two with --resume", i+1), true, nil)
				two.start[i] = two.c[i].runnable()
			}
			return two
		}, func(e ending) {
			e.c.wantStop(e.config, e.err, stopped(18))
			e.c.wantRequests(resumeInDoubt...)
		})
		if orders != 6 {
			t.Errorf("two runs with --resume have %d orders, want 6: 2 requests and 3, and the write of fsinfo that is refused is the later one", orders)
		}
		total += orders

		// The other requests of the two see nothing that the other run changes.
		shared := func(r request) bool {
			return r.key == fsinfoKey || strings.HasPrefix(r.key, "m/") || r.verb == verbList && r.key == ""
		}
		orders = eachOrder(t, "a creation and a run with --resume", shared, func() twoRuns {
			two := twoRuns{b: newRunBucket(t, encrypted)}
			two.c[0] = two.b.judged("the creation", false, nil)
			two.start[0] = two.c[0].runnable()
			stored := make(chan struct{})
			two.c[0].s.afterNumber(1, func() { close(stored) })

			c := two.b.prepare("the run with --resume", true, nil)
			toJudge, toRun := c.newKey(), c.newKey()
			two.c[1] = c
			two.start[1] = func() (seal.Config, error) {
				<-stored
				made, err := volume.JudgeCreation(c.b.ctx, c.o, toJudge)
				if err != nil {
					return seal.Config{}, err
				}
				c.made = made
				return c.runWith(c.b.ctx, toRun)
			}
			return two
		}, func(e ending) {
			if e.c.made == nil {
				if text := e.err.Error(); text != theName+finishedText && text != theName+changedText(fsinfoKey) {
					t.Errorf("%s: JudgeCreation = %q, want %q or %q (ADR 0067 §6)", e.c.what, text, theName+finishedText, theName+changedText(fsinfoKey))
				}
				return
			}
			e.c.wantStop(e.config, e.err, stopped(18))
		})
		if orders < 2 || orders > 84 {
			t.Errorf("a creation and a run with --resume have %d orders, want at most 84, and more than one", orders)
		}
		total += orders
	})
	if total > maxOrders {
		t.Errorf("this test ran %d orders, want at most %d", total, maxOrders)
	}
}

// TestRunsAtOnce covers test 19 of ADR 0067 §13 for the race detector: several creations at
// once, and several runs with --resume over one strata-config.
func TestRunsAtOnce(t *testing.T) {
	const (
		runs   = 4
		rounds = 5
	)
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, resume := range []bool{false, true} {
			want := stopped(12)
			if resume {
				want = stopped(18)
			}
			for round := range rounds {
				b := newRunBucket(t, encrypted)
				if resume {
					b = newResumable(t, encrypted)
				}
				what := fmt.Sprintf("%d runs at once, resume %v, round %d", runs, resume, round+1)
				ends := make([]ending, runs)
				begin := make(chan struct{})
				var running sync.WaitGroup
				for i := range ends {
					c := b.judged(fmt.Sprintf("%s, run %d", what, i+1), resume, nil)
					run := c.runnable()
					running.Add(1)
					go func() {
						defer running.Done()
						<-begin
						config, err := run()
						ends[i] = ending{c, config, err}
					}()
				}
				close(begin)
				within(t, what, running.Wait)
				b.wantOneCreated(what, ends, func(e ending) { e.c.wantStop(e.config, e.err, want) })
			}
		}
	})
}
