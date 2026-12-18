package game

import "testing"

// testConfig es una configuracion chica y sin temporizador para los tests.
func testConfig() GameConfig {
	return GameConfig{DicesAmount: 2, MaxPlayers: 7, MinBetIncrement: 1}
}

// newTestRoom crea una sala con los jugadores dados, en ese orden de llegada.
// El primero es el host.
func newTestRoom(t *testing.T, cfg GameConfig, ids ...string) *Room {
	t.Helper()
	r := NewRoom("test", cfg)
	for _, id := range ids {
		if err := r.AddPlayer(&Player{ID: id, Name: id}); err != nil {
			t.Fatalf("AddPlayer(%s): %v", id, err)
		}
	}
	t.Cleanup(r.close)
	return r
}

// startedRoom crea la sala y empieza la partida (el host abre la ronda).
func startedRoom(t *testing.T, cfg GameConfig, ids ...string) *Room {
	t.Helper()
	r := newTestRoom(t, cfg, ids...)
	if err := r.StartGame(ids[0]); err != nil {
		t.Fatalf("StartGame: %v", err)
	}
	return r
}

// setDice fija los dados de un jugador.
func setDice(r *Room, id string, dice ...int) {
	p := r.Players[id]
	p.Dice = make([]Dice, len(dice))
	for i, d := range dice {
		p.Dice[i] = Dice(d)
	}
}

// forceLie deja la mesa lista para que bluffer haya mentido (apuesta 1 x 6
// y ningun dado es 6) y le toque acusar a accuser.
func forceLie(r *Room, bluffer, accuser string) {
	for _, p := range r.Players {
		for i := range p.Dice {
			p.Dice[i] = 2
		}
	}
	r.State = RoundState{
		CurrentPlayerID:    accuser,
		LastBetPlayerID:    bluffer,
		CurrentBetQuantity: 1,
		CurrentBetFace:     6,
	}
}

func orderOf(r *Room) []string {
	return append([]string(nil), r.PlayerOrder...)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
