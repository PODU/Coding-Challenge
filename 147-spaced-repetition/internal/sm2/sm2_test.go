package sm2

import (
	"math"
	"testing"
)

func TestNewCard(t *testing.T) {
	want := map[Rating]State{
		Again: {Interval: 0, Ease: 2.18, Reps: 0, Lapses: 1},
		Hard:  {Interval: 1, Ease: 2.36, Reps: 1},
		Good:  {Interval: 1, Ease: 2.5, Reps: 1},
		Easy:  {Interval: 4, Ease: 2.6, Reps: 1},
	}
	for r, w := range want {
		if got := Next(New(), r); got != w {
			t.Errorf("%v on a new card = %+v, want %+v", r, got, w)
		}
	}
}

func TestGoodFollowsSM2(t *testing.T) {
	s := New()
	var got []int
	for range 5 {
		s = Next(s, Good)
		got = append(got, s.Interval)
	}
	want := []int{1, 6, 15, 38, 95} // 1, 6, then x2.5 rounded
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Good intervals = %v, want %v", got, want)
		}
	}
}

func TestButtonsAreOrdered(t *testing.T) {
	states := []State{New(), {Interval: 1, Ease: 2.5, Reps: 1}, {Interval: 6, Ease: 1.3, Reps: 2}, {Interval: 40, Ease: 2.9, Reps: 5}}
	for _, s := range states {
		again, hard, good, easy := Next(s, Again), Next(s, Hard), Next(s, Good), Next(s, Easy)
		if again.Interval != 0 || hard.Interval > good.Interval || good.Interval >= easy.Interval {
			t.Errorf("from %+v: again %d hard %d good %d easy %d", s, again.Interval, hard.Interval, good.Interval, easy.Interval)
		}
		if s.Reps > 0 && hard.Interval <= s.Interval {
			t.Errorf("from %+v: Hard interval %d did not grow", s, hard.Interval)
		}
	}
}

func TestEaseFloor(t *testing.T) {
	s := New()
	for i := 1; i <= 9; i++ {
		s = Next(s, Hard)
		if i == 8 && math.Abs(s.Ease-1.38) > 1e-9 {
			t.Fatalf("ease after 8 Hards = %v, want 1.38", s.Ease)
		}
	}
	if s.Ease != MinEase {
		t.Fatalf("ease after 9 Hards = %v, want floor %v", s.Ease, MinEase)
	}
	if s = Next(s, Again); s.Ease != MinEase || s.Reps != 0 || s.Interval != 0 {
		t.Fatalf("Again at the floor = %+v", s)
	}
}

func TestLapseResetsStreak(t *testing.T) {
	s := Next(Next(Next(New(), Good), Good), Good)
	s = Next(s, Again)
	if s.Reps != 0 || s.Lapses != 1 {
		t.Fatalf("after lapse %+v", s)
	}
	if s = Next(s, Good); s.Interval != 1 {
		t.Fatalf("relearned card interval = %d, want 1", s.Interval)
	}
}

func TestIntervalCap(t *testing.T) {
	if s := Next(State{Interval: 30000, Ease: 2.5, Reps: 9}, Easy); s.Interval != MaxInterval {
		t.Fatalf("interval = %d, want cap %d", s.Interval, MaxInterval)
	}
}

func TestParseRating(t *testing.T) {
	for in, want := range map[string]Rating{"1": Again, "4": Easy, "again": Again, "H": Hard, " good ": Good, "e": Easy} {
		if got, err := ParseRating(in); err != nil || got != want {
			t.Errorf("ParseRating(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "5", "x", "goodbye"} {
		if _, err := ParseRating(in); err == nil {
			t.Errorf("ParseRating(%q) succeeded", in)
		}
	}
}
