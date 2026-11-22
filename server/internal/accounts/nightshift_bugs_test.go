package accounts

import (
	"sync"
	"testing"
	"time"

	"rust-rush/server/internal/stats"
)

// Two players with the same best score finished in the same second (ended_at
// has one-second resolution). The board and each player's own standing must
// agree: the board lists them 1 and 2, so "me" can't call both rank 1.
func TestLeaderboardExactTieRanksAgree(t *testing.T) {
	s, st := openTestStore(t)
	ids := map[string]int64{}
	for _, n := range []string{"ann", "bob"} {
		u, _ := s.Register(n, "a very long password")
		ids[n] = u.ID
	}
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range []string{"bob", "ann"} {
		st.RecordGame(stats.GameRecord{EndedAt: at, Wave: 9, Score: 900, UserID: ids[n], MapID: "open", Difficulty: "normal"})
	}

	board, err := s.Leaderboard("open", "normal", 10)
	if err != nil || len(board) != 2 {
		t.Fatalf("board = %+v, err %v", board, err)
	}
	for _, e := range board {
		me, err := s.PlayerStanding(ids[e.Username], "open", "normal")
		if err != nil || me == nil {
			t.Fatalf("standing for %s: %+v, %v", e.Username, me, err)
		}
		if me.Rank != e.Rank {
			t.Errorf("%s is #%d on the board but their standing says #%d", e.Username, e.Rank, me.Rank)
		}
	}
}

// The failed-login cap (10 per 15 minutes per visitor) must hold for
// parallel guesses too. The limit was checked before the slow password
// hash and counted after it, so every request in a burst got through.
func TestLoginLimitHoldsForParallelGuesses(t *testing.T) {
	_, h := newTestAPI(t)
	post(t, h, "/api/account/register", `{"username":"mouse","password":"long enough pass"}`, nil, "198.51.100.2")

	const burst = 20
	var mu sync.Mutex
	unauthorized := 0
	var wg sync.WaitGroup
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := post(t, h, "/api/account/login", `{"username":"mouse","password":"wrong wrong wrong"}`, nil, "203.0.113.4")
			if rec.Code == 401 {
				mu.Lock()
				unauthorized++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if unauthorized > 10 {
		t.Errorf("%d of %d parallel wrong passwords were checked, want at most 10", unauthorized, burst)
	}
}

// Same for the new-account cap (5 per hour per visitor).
func TestRegistrationLimitHoldsForParallelSignups(t *testing.T) {
	_, h := newTestAPI(t)
	const burst = 12
	var mu sync.Mutex
	created := 0
	var wg sync.WaitGroup
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := `{"username":"bot` + string(rune('a'+i)) + `","password":"long enough pass"}`
			if rec := post(t, h, "/api/account/register", body, nil, "203.0.113.9"); rec.Code == 201 {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if created > 5 {
		t.Errorf("%d of %d parallel signups went through, want at most 5", created, burst)
	}
}

// Runs started in Endless have no win wave capping their score, so they stay
// off the leaderboard: off the list, and out of a player's own standing.
func TestLeaderboardLeavesOutEndlessRuns(t *testing.T) {
	s, st := openTestStore(t)
	ann, _ := s.Register("ann", "a very long password")
	bob, _ := s.Register("bob", "a very long password")
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	st.RecordGame(stats.GameRecord{EndedAt: at, Wave: 20, Score: 2000, UserID: ann.ID, MapID: "open", Difficulty: "normal"})
	st.RecordGame(stats.GameRecord{EndedAt: at, Wave: 90, Score: 99000, UserID: ann.ID, MapID: "open", Difficulty: "normal", Endless: true})
	st.RecordGame(stats.GameRecord{EndedAt: at, Wave: 80, Score: 80000, UserID: bob.ID, MapID: "open", Difficulty: "normal", Endless: true})

	board, err := s.Leaderboard("open", "normal", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(board) != 1 || board[0].Username != "ann" || board[0].Score != 2000 {
		t.Errorf("board = %+v, want only ann's 2000 survival run", board)
	}
	if me, _ := s.PlayerStanding(bob.ID, "open", "normal"); me != nil {
		t.Errorf("bob has only an Endless run but got standing %+v", me)
	}
}
