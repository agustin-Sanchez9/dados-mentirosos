package game

import (
	"errors"
	"testing"
	"time"
)

func TestValidateBet(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b") // 4 dados en la mesa

	firstBet := []struct {
		name      string
		qty, face int
		ok        bool
	}{
		{"cara 0", 1, 0, false},
		{"cara 7", 1, 7, false},
		{"cantidad 0", 0, 3, false},
		{"mas dados que la mesa", 5, 3, false},
		{"todos los dados", 4, 6, true},
		{"apostar a los unos", 1, 1, true},
	}
	for _, c := range firstBet {
		err := r.validateBet(c.qty, c.face)
		if (err == nil) != c.ok {
			t.Errorf("primera apuesta, %s (%dx%d): err=%v", c.name, c.qty, c.face, err)
		}
		if err != nil && !errors.Is(err, ErrInvalidBet) {
			t.Errorf("%s: el error no envuelve ErrInvalidBet: %v", c.name, err)
		}
	}

	r.State.CurrentBetQuantity, r.State.CurrentBetFace = 2, 3
	raises := []struct {
		qty, face int
		ok        bool
	}{
		{2, 6, false}, // misma cantidad, aunque suba la cara
		{1, 3, false}, // baja
		{3, 1, true},  // sube y cambia de cara
		{4, 3, true},
		{5, 3, false}, // supera la mesa
		{3, 0, false}, // cara invalida en una subida
	}
	for _, c := range raises {
		if err := r.validateBet(c.qty, c.face); (err == nil) != c.ok {
			t.Errorf("sobre 2x3, apuesta %dx%d: err=%v", c.qty, c.face, err)
		}
	}

	r.Config.MinBetIncrement = 2
	if err := r.validateBet(3, 3); err == nil {
		t.Error("con incremento 2 acepto subir solo 1")
	}
	if err := r.validateBet(4, 3); err != nil {
		t.Errorf("con incremento 2 rechazo subir 2: %v", err)
	}
}

func TestPlaceBet(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b", "c")

	if err := r.PlaceBet("b", 1, 3); !errors.Is(err, ErrNotYourTurn) {
		t.Errorf("fuera de turno: err=%v", err)
	}
	if err := r.PlaceBet("a", 99, 3); !errors.Is(err, ErrInvalidBet) {
		t.Errorf("apuesta invalida: err=%v", err)
	}
	if r.State.CurrentPlayerID != "a" {
		t.Fatal("una apuesta rechazada cambio el turno")
	}
	if err := r.PlaceBet("a", 2, 4); err != nil {
		t.Fatal(err)
	}
	if r.State.CurrentPlayerID != "b" || r.State.LastBetPlayerID != "a" ||
		r.State.CurrentBetQuantity != 2 || r.State.CurrentBetFace != 4 {
		t.Errorf("estado tras apostar: %+v", r.State)
	}

	r.Status = "FINISHED"
	if err := r.PlaceBet("b", 3, 4); err == nil {
		t.Error("acepto una apuesta fuera de partida")
	}
}

func TestSuggestedBet(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b") // 4 dados

	if q, f, ok := r.SuggestedBetLocked(); q != 1 || f != 2 || !ok {
		t.Errorf("sin apuesta previa: %d,%d,%v", q, f, ok)
	}
	r.State.CurrentBetQuantity, r.State.CurrentBetFace = 3, 5
	if q, f, ok := r.SuggestedBetLocked(); q != 4 || f != 5 || !ok {
		t.Errorf("sobre 3x5: %d,%d,%v", q, f, ok)
	}
	r.State.CurrentBetQuantity = 4
	if _, _, ok := r.SuggestedBetLocked(); ok {
		t.Error("sugiere una apuesta cuando ya se apostaron todos los dados")
	}
}

func TestCallLiarCounting(t *testing.T) {
	cases := []struct {
		name       string
		wildAces   bool
		qty, face  int
		wantCount  int
		wantIsLiar bool
	}{
		{"mentira sin comodines", false, 3, 3, 2, true},
		{"verdad gracias a los comodines", true, 3, 3, 3, false},
		{"apostando a los unos no se cuentan doble", true, 2, 1, 1, true},
		{"verdad exacta", false, 2, 3, 2, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.WildAces = c.wildAces
			r := startedRoom(t, cfg, "a", "b")
			setDice(r, "a", 3, 3)
			setDice(r, "b", 1, 5)
			if err := r.PlaceBet("a", c.qty, c.face); err != nil {
				t.Fatal(err)
			}
			res, err := r.CallLiar("b")
			if err != nil {
				t.Fatal(err)
			}
			if res.RealCount != c.wantCount || res.IsLiar != c.wantIsLiar {
				t.Fatalf("real=%d liar=%v", res.RealCount, res.IsLiar)
			}
			wantLoser, wantWinner := "b", "a"
			if c.wantIsLiar {
				wantLoser, wantWinner = "a", "b"
			}
			if res.LoserID != wantLoser || res.WinnerID != wantWinner {
				t.Errorf("perdedor=%s ganador=%s", res.LoserID, res.WinnerID)
			}
			if r.Status != "FINISHED" || r.LastResult != res {
				t.Error("la ronda no quedo terminada")
			}
		})
	}
}

func TestCallLiarGuards(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b")
	if _, err := r.CallLiar("a"); !errors.Is(err, ErrNoBetMade) {
		t.Errorf("sin apuesta: err=%v", err)
	}
	r.PlaceBet("a", 1, 3)
	if _, err := r.CallLiar("a"); !errors.Is(err, ErrNotYourTurn) {
		t.Errorf("fuera de turno: err=%v", err)
	}
	if _, err := r.CallLiar("b"); err != nil {
		t.Fatal(err)
	}
	// Repetir la acusacion no debe volver a resolver la ronda (ni quitar otro dado)
	if _, err := r.CallLiar("b"); err == nil {
		t.Error("se pudo llamar mentiroso dos veces en la misma ronda")
	}
}

func TestHandleTimeout(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b") // 4 dados, sin temporizador real
	updates := make(chan struct{}, 10)
	r.OnUpdate = func(string) { updates <- struct{}{} }

	r.handleTimeout()
	if r.State.CurrentBetQuantity != 1 || r.State.CurrentBetFace != 2 || r.State.LastBetPlayerID != "a" {
		t.Fatalf("primera apuesta automatica: %+v", r.State)
	}
	for want := 2; want <= 4; want++ {
		r.handleTimeout()
		if r.State.CurrentBetQuantity != want || r.Status != "PLAYING" {
			t.Fatalf("timeout %d: %+v status=%s", want, r.State, r.Status)
		}
	}
	// Ya no hay apuesta posible: se llama mentiroso en lugar de seguir subiendo
	r.handleTimeout()
	if r.Status != "FINISHED" || r.LastResult == nil || r.State.CurrentBetQuantity != 4 {
		t.Fatalf("no llamo mentiroso: status=%s %+v", r.Status, r.State)
	}
	for i := 0; i < 5; i++ {
		select {
		case <-updates:
		case <-time.After(time.Second):
			t.Fatalf("faltan notificaciones (%d recibidas)", i)
		}
	}

	r.handleTimeout() // fuera de partida no hace nada
	if r.Status != "FINISHED" {
		t.Error("un timeout fuera de partida cambio el estado")
	}
}

func TestTurnTimerFires(t *testing.T) {
	cfg := testConfig()
	cfg.TurnDuration = 1
	r := startedRoom(t, cfg, "a", "b")
	done := make(chan struct{}, 1)
	r.Mutex.Lock()
	r.OnUpdate = func(string) { done <- struct{}{} }
	r.Mutex.Unlock()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("el temporizador de turno no se disparo")
	}
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	if r.State.CurrentPlayerID != "b" || r.State.CurrentBetQuantity != 1 {
		t.Errorf("tras el timeout: %+v", r.State)
	}
}

func TestNextRound(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b", "c")

	r.NextRound() // en plena ronda no hace nada
	if r.State.CurrentPlayerID != "a" {
		t.Fatal("NextRound actuo en plena ronda")
	}

	forceLie(r, "b", "c")
	r.CallLiar("c")
	r.NextRound()
	if r.Status != "PLAYING" || r.State.CurrentPlayerID != "b" || r.LastResult != nil || r.State.CurrentBetQuantity != 0 {
		t.Fatalf("debe abrir el perdedor (b): status=%s %+v", r.Status, r.State)
	}
	for _, p := range r.Players {
		if len(p.Dice) != 2 {
			t.Errorf("%s tiro %d dados sin perdida de dados", p.ID, len(p.Dice))
		}
	}

	// Si el perdedor ya no esta, abre el primero de la mesa
	forceLie(r, "b", "c")
	r.CallLiar("c")
	r.RemovePlayer("b")
	r.NextRound()
	if r.State.CurrentPlayerID != "a" {
		t.Errorf("con el perdedor fuera abre %q", r.State.CurrentPlayerID)
	}
}

func TestLoseDiceFullGame(t *testing.T) {
	cfg := testConfig()
	cfg.LoseDice = true
	r := startedRoom(t, cfg, "a", "b", "c")

	// Ronda 1: a miente y pierde un dado
	forceLie(r, "a", "b")
	res, _ := r.CallLiar("b")
	if !res.DiceLost || res.LoserDiceLeft != 1 || res.Eliminated || res.NextStarterID != "a" {
		t.Fatalf("ronda 1: %+v", res)
	}
	r.NextRound()
	if len(r.Players["a"].Dice) != 1 || len(r.Players["b"].Dice) != 2 {
		t.Fatal("los dados tirados no reflejan la perdida")
	}

	// Ronda 2: a pierde su ultimo dado, queda eliminado y abre b (su vecino)
	forceLie(r, "a", "b")
	res, _ = r.CallLiar("b")
	if !res.Eliminated || res.GameOver || res.NextStarterID != "b" || !r.Players["a"].Eliminated {
		t.Fatalf("ronda 2: %+v", res)
	}
	if !equalStrings(orderOf(r), []string{"b", "c"}) {
		t.Fatalf("mesa tras eliminar a: %v", r.PlayerOrder)
	}
	if _, ok := r.Players["a"]; !ok {
		t.Fatal("el eliminado debe seguir en la sala como espectador")
	}
	r.NextRound()
	if r.State.CurrentPlayerID != "b" || len(r.Players["a"].Dice) != 0 {
		t.Fatalf("ronda 3 mal preparada: turno=%s dadosA=%d", r.State.CurrentPlayerID, len(r.Players["a"].Dice))
	}

	// Rondas 3 y 4: b pierde dos veces y c gana la partida
	forceLie(r, "b", "c")
	r.CallLiar("c")
	r.NextRound()
	forceLie(r, "b", "c")
	res, _ = r.CallLiar("c")
	if !res.GameOver || res.ChampionID != "c" {
		t.Fatalf("fin de partida: %+v", res)
	}

	r.NextRound() // tras el final no se juegan mas rondas
	if r.Status != "FINISHED" {
		t.Fatal("NextRound avanzo despues del final")
	}

	// Nueva partida: todos vuelven con sus dados
	if err := r.StartGame("a"); err != nil {
		t.Fatal(err)
	}
	if !equalStrings(orderOf(r), []string{"a", "b", "c"}) || r.LastResult != nil {
		t.Fatalf("nueva partida: orden=%v", r.PlayerOrder)
	}
	for _, p := range r.Players {
		if p.DiceLeft != 2 || p.Eliminated || len(p.Dice) != 2 {
			t.Errorf("%s en la nueva partida: left=%d elim=%v dados=%d", p.ID, p.DiceLeft, p.Eliminated, len(p.Dice))
		}
	}
}

func TestWithoutLoseDiceNobodyLosesDice(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b")
	for i := 0; i < 4; i++ {
		forceLie(r, "a", "b")
		res, _ := r.CallLiar("b")
		if res.DiceLost || res.Eliminated || res.GameOver {
			t.Fatalf("ronda %d: %+v", i, res)
		}
		r.NextRound()
		if len(r.Players["a"].Dice) != 2 {
			t.Fatalf("a tiene %d dados", len(r.Players["a"].Dice))
		}
	}
}
