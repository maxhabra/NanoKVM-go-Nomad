package jiggler

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"
)

// Use the real router and replace only the final USB writes. Each test
// reads the recorded times after the fake clock and callbacks have stopped.
type testOutput struct {
	moves []time.Time
}

func (o *testOutput) WriteKeyboardReport([]byte) error    { return nil }
func (o *testOutput) WriteTouchScreenReport([]byte) error { return nil }
func (o *testOutput) WriteRelativeMouseReport([]byte) error {
	o.moves = append(o.moves, time.Now())
	return nil
}
func (o *testOutput) WriteAbsoluteMouseReport(report []byte) error {
	return o.WriteRelativeMouseReport(report)
}

func testRouter() *inputrouter.Router {
	return inputrouter.New(&testOutput{}, inputrouter.NewTraceHub(0))
}

func TestIdleAndRandomDelay(t *testing.T) {
	const run = 8 * time.Hour
	for _, delay := range []time.Duration{0, 12 * time.Second, 30 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				output := &testOutput{}
				router := inputrouter.New(output, nil)
				var draws []time.Time
				j := load(filepath.Join(t.TempDir(), "jiggler"), router, func() time.Duration {
					draws = append(draws, time.Now())
					return delay
				})
				start := time.Now()
				if _, err := j.Start(run.Milliseconds()); err != nil {
					t.Fatal(err)
				}
				time.Sleep(run)
				synctest.Wait()
				if j.Status().Enabled {
					t.Fatal("timer did not expire")
				}
				// Only complete nudges fit. At exactly eight hours expiry wins.
				end := start.Add(run)
				for idle := start.Add(time.Minute); idle.Before(end); idle = idle.Add(delay + time.Minute) {
					if len(draws) == 0 || !draws[0].Equal(idle) {
						t.Fatalf("expected random delay at %v", idle)
					}
					draws = draws[1:]
					at := idle.Add(delay)
					if !at.Before(end) {
						break
					}
					if len(output.moves) < 2 || !output.moves[0].Equal(at) || !output.moves[1].Equal(at.Add(100*time.Millisecond)) {
						t.Fatalf("expected one 100 ms nudge at %v", at)
					}
					output.moves = output.moves[2:]
				}
				if len(draws) != 0 || len(output.moves) != 0 {
					t.Fatalf("unexpected extra draws %v or writes %v", draws, output.moves)
				}
			})
		})
	}
}

func TestNudgeMustFinishBeforeExpiry(t *testing.T) {
	for _, tc := range []struct {
		ms   int64
		want int
	}{{60050, 0}, {60100, 0}, {60107, 0}, {60124, 0}, {60125, 2}, {60150, 2}} {
		t.Run(fmt.Sprintf("%dms", tc.ms), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				output := &testOutput{}
				router := inputrouter.New(output, nil)
				j := load(filepath.Join(t.TempDir(), "jiggler"), router, func() time.Duration { return 0 })
				start := time.Now()
				if _, err := j.Start(tc.ms); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Duration(tc.ms)*time.Millisecond + time.Second)
				synctest.Wait()
				if j.config.StartedAt != 0 || len(output.moves) != tc.want {
					t.Fatalf("expected expiry with %d reports, got %v", tc.want, output.moves)
				}
				for i, at := range output.moves {
					if at.Sub(start) != time.Minute+time.Duration(i)*100*time.Millisecond {
						t.Fatalf("unexpected nudge timing: %v", output.moves)
					}
				}
			})
		})
	}
}

func TestInputCancelsPendingMovement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		inputAt time.Duration
		want    []time.Duration
	}{
		{"during random wait", 65 * time.Second, []time.Duration{137 * time.Second, 137*time.Second + 100*time.Millisecond}},
		{"during nudge", 72*time.Second + 50*time.Millisecond, []time.Duration{72 * time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				output := &testOutput{}
				router := inputrouter.New(output, nil)
				j := load(filepath.Join(t.TempDir(), "jiggler"), router, func() time.Duration { return 12 * time.Second })
				start := time.Now()
				if _, err := j.Start((140 * time.Second).Milliseconds()); err != nil {
					t.Fatal(err)
				}
				time.Sleep(tc.inputAt)
				if err := router.RouteVirtualKeyboardSession(hid.InternalInputSessionAI, []byte{0, 0, 4, 0, 0, 0, 0, 0}); err != nil {
					t.Fatal(err)
				}
				time.Sleep(140*time.Second - tc.inputAt)
				synctest.Wait()
				if j.Status().Enabled || len(output.moves) != len(tc.want) {
					t.Fatalf("unexpected writes or extended deadline: %v", output.moves)
				}
				for i, at := range tc.want {
					if got := output.moves[i].Sub(start); got != at {
						t.Fatalf("write %d at %v, want %v", i, got, at)
					}
				}
			})
		})
	}
}

func TestRestoreExpiryAndUnlimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "jiggler")
		if err := os.WriteFile(path, []byte("absolute\n"), 0600); err != nil {
			t.Fatal(err)
		}
		delay := func() time.Duration { return 12 * time.Second }
		j := load(path, testRouter(), delay)
		if state := j.Status(); !state.Enabled || state.Mode != "absolute" || state.MaxHours != 8 {
			t.Fatal(state)
		}
		time.Sleep(7 * time.Hour)
		j.mu.Lock()
		j.timer.Stop() // Simulate shutting down the service.
		j.timer = nil
		j.mu.Unlock()
		router := testRouter()
		j = load(path, router, delay)
		if left := j.Status().RemainingMs; left != time.Hour.Milliseconds() {
			t.Fatal("restored remaining ms", left)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if j.Status().Enabled {
			t.Fatal("deadline did not stop restored run")
		}
		before := router.Status().Dispatched
		time.Sleep(time.Minute)
		synctest.Wait()
		if router.Status().Dispatched != before {
			t.Fatal("moved after expiry")
		}
		zero, on := int64(0), true
		if _, err := j.Configure(&on, "", &zero); err != nil {
			t.Fatal(err)
		}
		time.Sleep(9 * time.Hour)
		if !j.Status().Enabled {
			t.Fatal("unlimited run expired")
		}
		one := int64(3600)
		if state, err := j.Configure(nil, "", &one); err != nil || !state.Enabled || state.RemainingMs != time.Hour.Milliseconds() {
			t.Fatal("expected a fresh one-hour countdown", state, err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		j = load(path, testRouter(), delay)
		if state := j.Status(); state.Enabled || state.MaxHours != 1 {
			t.Fatal(state)
		}
	})
}

func TestChangingLimitRestartsCountdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := load(filepath.Join(t.TempDir(), "jiggler"), testRouter(), func() time.Duration { return 0 })
		on := true
		if _, err := j.Configure(&on, "", nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Hour)
		for _, hours := range []int64{6, 0, 6} {
			seconds := hours * 3600
			state, err := j.Configure(nil, "", &seconds)
			if err != nil || !state.Enabled || state.ElapsedMs != 0 {
				t.Fatal("changing the limit should start a fresh countdown", state, err)
			}
			if hours == 6 && state.RemainingMs != (6*time.Hour).Milliseconds() {
				t.Fatal("expected six hours remaining", state)
			}
		}
		time.Sleep(time.Hour)
		same := int64(6 * 3600)
		if state, err := j.Configure(nil, "", &same); err != nil || state.RemainingMs != (5*time.Hour).Milliseconds() {
			t.Fatal("repeating the saved value should preserve the countdown", state, err)
		}
		on = false
		if _, err := j.Configure(&on, "", nil); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSecondsSurviveRestartAndExpireBeforeMovement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "jiggler")
		loadTimer := func() *Jiggler {
			return load(path, testRouter(), func() time.Duration { return 30 * time.Second })
		}
		j := loadTimer()
		on, seconds := true, int64(1800)
		if state, err := j.Configure(&on, "", &seconds); err != nil || state.RemainingMs != 1800000 {
			t.Fatal(state, err)
		}
		time.Sleep(3 * time.Second)
		seconds = 55
		if state, err := j.Configure(nil, "", &seconds); err != nil || state.RemainingMs != 55000 {
			t.Fatal(state, err)
		}
		time.Sleep(20 * time.Second)
		j.timer.Stop()
		j = loadTimer()
		if state := j.Status(); !state.Enabled || state.MaxSeconds != 55 || state.RemainingMs != 35000 {
			t.Fatal(state)
		}
		time.Sleep(34999 * time.Millisecond)
		if state := j.Status(); !state.Enabled || state.RemainingMs != 1 {
			t.Fatal(state)
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		// Read the persisted state before Status can itself trigger expiry.
		if state := loadTimer().Status(); state.Enabled || state.MaxSeconds != 55 {
			t.Fatal(state)
		}
		if j.config.StartedAt != 0 {
			t.Fatal("timer did not stop the run")
		}
	})
}

func TestLegacyHoursAndInvalidLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "jiggler")
		data := fmt.Sprintf(`{"mode":"relative","maxHours":2,"startedAt":%d}`, time.Now().Add(-time.Hour).UnixMilli())
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		j := load(path, testRouter(), func() time.Duration { return 0 })
		defer j.timer.Stop()
		for _, invalid := range []int64{-1, maxRuntimeSeconds + 1} {
			if _, err := j.Configure(nil, "", &invalid); err == nil {
				t.Fatal("accepted invalid seconds", invalid)
			}
		}
		if state := j.Status(); state.MaxSeconds != 7200 || state.RemainingMs != 3600000 {
			t.Fatal(state)
		}
	})
}

func TestPauseResumeAndSecondViewer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := load(filepath.Join(t.TempDir(), "jiggler"), testRouter(), func() time.Duration { return 0 })
		const halfHour = 1800000
		if state, err := j.Start(halfHour); err != nil || state.RemainingMs != halfHour {
			t.Fatal(state, err)
		}
		time.Sleep(5*time.Minute + 250*time.Millisecond)
		const left = 1499750
		// A different tab with Activate on Connect must join without resetting.
		if state, err := j.Start(28800000); err != nil || state.RemainingMs != left {
			t.Fatal(state, err)
		}
		off := false
		paused, err := j.Configure(&off, "", nil)
		if err != nil || paused.Enabled || paused.PausedMs == nil || *paused.PausedMs != left {
			t.Fatal(paused, err)
		}
		time.Sleep(time.Hour)
		if state := j.Status(); state.Enabled || state.PausedMs != nil {
			t.Fatal("pause leaked to another viewer", state)
		}
		if state, err := j.Start(*paused.PausedMs); err != nil || state.RemainingMs != left {
			t.Fatal(state, err)
		}
		time.Sleep((left - 1) * time.Millisecond)
		last, err := j.Configure(&off, "", nil)
		if err != nil || last.PausedMs == nil || *last.PausedMs != 1 {
			t.Fatal(last, err)
		}
		if state, err := j.Start(*last.PausedMs); err != nil || state.RemainingMs != 1 {
			t.Fatal(state, err)
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if state, err := j.Configure(&off, "", nil); err != nil || state.PausedMs != nil || state.Enabled {
			t.Fatal("expired timer became an unlimited pause", state, err)
		}
		if state, err := j.Start(0); err != nil || !state.Enabled || state.MaxSeconds != 0 {
			t.Fatal(state, err)
		}
		if state, err := j.Configure(&off, "", nil); err != nil || state.PausedMs == nil || *state.PausedMs != 0 {
			t.Fatal("unlimited timer did not pause", state, err)
		}
	})
}
