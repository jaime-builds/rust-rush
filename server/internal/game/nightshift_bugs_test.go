package game

import (
	"sync"
	"testing"
	"time"
)

// An enemy past the midpoint of its segment rounds to the cell it is walking
// toward. A tower placed on that cell must still route it back through the
// cell it is leaving, not park it in place as trapped (which soft-locks the
// wave: it never leaks and never reaches the goal).
func TestRepathPastMidpointRoutesFromCellBehind(t *testing.T) {
	gs := newTestGameOnMap(DefaultMapID)
	gs.Phase = PhaseActive
	gs.Enemies = append(gs.Enemies, Enemy{ID: 1, Position: Position{X: 3.6, Y: 7}, EnemyType: "basic",
		Health: 10, MaxHealth: 10, Speed: 1,
		Path:      []Position{{X: 3, Y: 7}, {X: 4, Y: 7}, {X: 5, Y: 7}},
		PathIndex: 1})

	if _, err := gs.AddTower(4, 7, "basic"); err != nil {
		t.Fatalf("AddTower: %v", err)
	}
	e := gs.GetSnapshot().Enemies[0]
	if len(e.Path) < 2 || e.Path[0] != (Position{X: 3, Y: 7}) {
		t.Fatalf("path after a tower on its next cell = %+v, want a route starting at (3,7)", e.Path)
	}
	if last := e.Path[len(e.Path)-1]; last != *gs.GoalPoint {
		t.Errorf("path ends at %+v, want the goal", last)
	}
}

// Waiting for queued saves (LoadSave, FlushSaves) while other rooms keep
// queueing must not crash the saver. A sync.WaitGroup panics with "Add
// called concurrently with Wait" when a new save is queued the moment the
// count drops to zero under a waiter.
func TestFlushSavesWhileOthersQueue(t *testing.T) {
	m := NewManager()
	m.SetSaveStore(newMemSaves())
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(user int64) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				m.queueSave(user, SavedRun{Version: SaveVersion})
			}
		}(int64(w + 1))
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		m.FlushSaves()
	}
	close(stop)
	wg.Wait()
}

// Just after a turn the enemy is slightly off-axis: here it turned at (5,3)
// toward (5,4) and sits at (4.97, 3.6). A tower on (5,4) must send it back
// through (5,3), the cell it is leaving, not cut the corner from (4,3).
func TestRepathAfterTurnRoutesFromCellBehind(t *testing.T) {
	gs := newTestGameOnMap(DefaultMapID)
	gs.Phase = PhaseActive
	gs.Enemies = append(gs.Enemies, Enemy{ID: 1, Position: Position{X: 4.97, Y: 3.6}, EnemyType: "basic",
		Health: 10, MaxHealth: 10, Speed: 1,
		Path:      []Position{{X: 4, Y: 3}, {X: 5, Y: 3}, {X: 5, Y: 4}, {X: 5, Y: 5}},
		PathIndex: 2})

	if _, err := gs.AddTower(5, 4, "basic"); err != nil {
		t.Fatalf("AddTower: %v", err)
	}
	e := gs.GetSnapshot().Enemies[0]
	if len(e.Path) < 2 || e.Path[0] != (Position{X: 5, Y: 3}) {
		t.Fatalf("path = %+v, want a route starting at (5,3)", e.Path)
	}
}

// Shutdown saves every run, then waits for the writes. Room loops keep
// ticking until the process exits, so a run that ended right after that
// wait queued its save deletion with nobody waiting for it: the deploy
// could lose a run, or keep one that ended. SaveAll freezes every room
// first, so nothing changes after the save.
func TestSaveAllFreezesRoomsForShutdown(t *testing.T) {
	m := NewManager()
	store := newMemSaves()
	m.SetSaveStore(store)
	room := ownedRoom(t, m, "r", 7)
	room.mu.Lock()
	room.Phase = PhaseActive
	room.Health = 10
	room.GameTime = 30
	goal := *room.GoalPoint
	room.Enemies = append(room.Enemies, Enemy{ID: 1, Position: goal, EnemyType: "basic",
		Health: 100, MaxHealth: 100, Speed: 1, Path: []Position{goal}, SpawnWave: 1})
	room.mu.Unlock()

	m.SaveAll()
	m.FlushSaves()
	room.Update(simStep) // the room's loop is still running during shutdown
	m.FlushSaves()

	if _, ok := store.get(7); !ok {
		t.Fatal("the shutdown save was deleted by a tick after it")
	}
	if p := room.GetPhase(); p != PhaseActive {
		t.Errorf("room kept simulating after the shutdown save: phase %s", p)
	}
}
