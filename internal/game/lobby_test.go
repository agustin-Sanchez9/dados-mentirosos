package game

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestAddPlayer(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 2
	r := newTestRoom(t, cfg, "a")

	if !r.Players["a"].IsHost || !r.Players["a"].Connected {
		t.Fatal("el primero en entrar debe ser host y estar conectado")
	}
	if err := r.AddPlayer(&Player{ID: "a", Name: "otra pestaña"}); !errors.Is(err, ErrPlayerExist) {
		t.Errorf("jugador repetido: err=%v", err)
	}
	if err := r.AddPlayer(&Player{ID: "b", Name: "b"}); err != nil || r.Players["b"].IsHost {
		t.Fatalf("segundo jugador: err=%v", err)
	}
	if err := r.AddPlayer(&Player{ID: "c", Name: "c"}); !errors.Is(err, ErrRoomFull) {
		t.Errorf("sala llena: err=%v", err)
	}
	if err := r.CanJoin(); !errors.Is(err, ErrRoomFull) {
		t.Errorf("CanJoin con sala llena: %v", err)
	}

	r.Config.MaxPlayers = 7
	r.StartGame("a")
	if err := r.AddPlayer(&Player{ID: "c", Name: "c"}); !errors.Is(err, ErrGameStarted) {
		t.Errorf("partida empezada: err=%v", err)
	}
	if err := r.CanJoin(); !errors.Is(err, ErrGameStarted) {
		t.Errorf("CanJoin con partida empezada: %v", err)
	}
	// Un jugador que ya esta puede volver a conectarse aunque la partida empezo
	if err := r.AddPlayer(&Player{ID: "b", Name: "b"}); !errors.Is(err, ErrPlayerExist) {
		t.Errorf("jugador existente en partida: err=%v", err)
	}
}

func TestStartGame(t *testing.T) {
	r := newTestRoom(t, testConfig(), "a")
	if err := r.StartGame("a"); err == nil {
		t.Fatal("empezo con un solo jugador")
	}
	r.AddPlayer(&Player{ID: "b", Name: "b"})
	r.AddPlayer(&Player{ID: "c", Name: "c"})
	if err := r.StartGame("b"); err == nil {
		t.Fatal("un jugador que no es host empezo la partida")
	}
	if err := r.StartGame("a"); err != nil {
		t.Fatal(err)
	}
	if r.Status != "PLAYING" || r.State.CurrentPlayerID != "a" {
		t.Fatalf("status=%s turno=%s", r.Status, r.State.CurrentPlayerID)
	}
	if !equalStrings(orderOf(r), []string{"a", "b", "c"}) {
		t.Errorf("la mesa no sigue el orden de llegada: %v", r.PlayerOrder)
	}
	for _, p := range r.Players {
		if len(p.Dice) != 2 || p.DiceLeft != 2 {
			t.Errorf("%s: dados=%d left=%d", p.ID, len(p.Dice), p.DiceLeft)
		}
		for _, d := range p.Dice {
			if d < 1 || d > 6 {
				t.Errorf("dado fuera de rango: %d", d)
			}
		}
	}
	if err := r.StartGame("a"); !errors.Is(err, ErrGameStarted) {
		t.Errorf("reempezar en plena partida: err=%v", err)
	}
}

func TestPlayersBySeat(t *testing.T) {
	r := newTestRoom(t, testConfig(), "zeta", "alfa", "medio", "beta")
	r.RemovePlayer("medio")
	r.AddPlayer(&Player{ID: "ultimo", Name: "ultimo"})
	var got []string
	for _, p := range r.PlayersBySeatLocked() {
		got = append(got, p.ID)
	}
	if !equalStrings(got, []string{"zeta", "alfa", "beta", "ultimo"}) {
		t.Errorf("orden de llegada: %v", got)
	}
}

func TestUpdateConfig(t *testing.T) {
	r := newTestRoom(t, testConfig(), "a", "b", "c")
	before := r.Config

	if err := r.UpdateConfig("b", GameConfig{DicesAmount: 4}); !errors.Is(err, ErrNotHost) {
		t.Errorf("no host: err=%v", err)
	}

	// Campos ausentes (cero) o fuera de rango no cambian nada.
	// TurnDuration -1 es lo que manda el handler cuando el campo no viene.
	r.UpdateConfig("a", GameConfig{TurnDuration: -1})
	r.UpdateConfig("a", GameConfig{DicesAmount: 99, MaxPlayers: 99, TurnDuration: 9999, MinBetIncrement: 9})
	r.UpdateConfig("a", GameConfig{DicesAmount: 1, MaxPlayers: 1, TurnDuration: -1, MinBetIncrement: -1})
	if r.Config != before {
		t.Fatalf("valores invalidos cambiaron la config: %+v -> %+v", before, r.Config)
	}

	// El maximo de jugadores no puede quedar por debajo de los presentes
	r.UpdateConfig("a", GameConfig{MaxPlayers: 2, TurnDuration: -1})
	if r.Config.MaxPlayers != 7 {
		t.Errorf("MaxPlayers bajo de los jugadores presentes: %d", r.Config.MaxPlayers)
	}

	want := GameConfig{DicesAmount: 6, MaxPlayers: 3, TurnDuration: 60, MinBetIncrement: 3, WildAces: true, LoseDice: true}
	if err := r.UpdateConfig("a", want); err != nil {
		t.Fatal(err)
	}
	if r.Config != want {
		t.Errorf("config valida: %+v", r.Config)
	}
	r.UpdateConfig("a", GameConfig{TurnDuration: 0}) // 0 = sin limite
	if r.Config.TurnDuration != 0 || r.Config.WildAces || r.Config.LoseDice {
		t.Errorf("las casillas desmarcadas y 'sin limite' deben aplicarse: %+v", r.Config)
	}

	r.StartGame("a")
	if err := r.UpdateConfig("a", GameConfig{DicesAmount: 3}); !errors.Is(err, ErrGameStarted) {
		t.Errorf("config en plena partida: err=%v", err)
	}
}

func TestRemovePlayerReassignsHost(t *testing.T) {
	r := newTestRoom(t, testConfig(), "a", "b", "c", "d")
	r.Players["b"].Connected = false // b esta reconectando

	r.RemovePlayer("a")
	if !r.Players["c"].IsHost || r.Players["b"].IsHost || r.Players["d"].IsHost {
		t.Fatal("el host nuevo debe ser el conectado que llego primero (c)")
	}

	r.RemovePlayer("c")
	r.RemovePlayer("d")
	if !r.Players["b"].IsHost {
		t.Fatal("sin conectados el host pasa al que queda")
	}
}

func TestRemovePlayerDuringGame(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b", "c")

	r.RemovePlayer("a") // era su turno
	if r.State.CurrentPlayerID != "b" || !equalStrings(orderOf(r), []string{"b", "c"}) {
		t.Fatalf("turno=%s mesa=%v", r.State.CurrentPlayerID, r.PlayerOrder)
	}
	if r.Status != "PLAYING" {
		t.Fatal("con dos jugadores la partida sigue")
	}

	r.RemovePlayer("c")
	if r.Status != "WAITING" || r.PlayerOrder != nil || r.State != (RoundState{}) {
		t.Fatalf("con un jugador se vuelve al lobby: status=%s", r.Status)
	}
}

func TestRemovePlayerKeepsGameOverScreen(t *testing.T) {
	cfg := testConfig()
	cfg.DicesAmount = 1
	cfg.LoseDice = true
	r := startedRoom(t, cfg, "a", "b", "c")
	forceLie(r, "a", "b")
	r.CallLiar("b") // a eliminado
	r.NextRound()
	forceLie(r, "b", "c")
	res, _ := r.CallLiar("c")
	if !res.GameOver {
		t.Fatal("la partida debia terminar")
	}
	r.RemovePlayer("a") // se va un espectador
	if r.Status != "FINISHED" || r.LastResult == nil {
		t.Error("se perdio la pantalla del campeon al irse un espectador")
	}
}

func TestReconnectWithinGrace(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b")
	dice := append([]Dice(nil), r.Players["b"].Dice...)
	var removed atomic.Int32

	r.MarkDisconnected("b", 50*time.Millisecond, func() { removed.Add(1) })
	if r.Players["b"].Connected {
		t.Fatal("debe quedar marcado como desconectado")
	}
	if !r.Reconnect("b") {
		t.Fatal("Reconnect no encontro al jugador")
	}
	time.Sleep(120 * time.Millisecond)

	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	p, ok := r.Players["b"]
	if !ok || !p.Connected || removed.Load() != 0 {
		t.Fatal("el jugador reconectado fue expulsado")
	}
	for i := range dice {
		if p.Dice[i] != dice[i] {
			t.Fatal("al reconectarse cambiaron sus dados")
		}
	}
	if r.Status != "PLAYING" || len(r.PlayerOrder) != 2 {
		t.Error("la partida cambio por una reconexion")
	}
}

func TestDisconnectGraceExpires(t *testing.T) {
	r := startedRoom(t, testConfig(), "a", "b", "c")
	removed := make(chan struct{}, 1)

	r.MarkDisconnected("a", 30*time.Millisecond, func() { removed <- struct{}{} })
	select {
	case <-removed:
	case <-time.After(time.Second):
		t.Fatal("no se expulso al jugador tras el periodo de gracia")
	}
	r.Mutex.RLock()
	_, stillThere := r.Players["a"]
	turn, bIsHost := r.State.CurrentPlayerID, r.Players["b"].IsHost
	r.Mutex.RUnlock()
	if stillThere {
		t.Fatal("el jugador sigue en la sala")
	}
	if turn != "b" || !bIsHost {
		t.Errorf("turno=%s, host b=%v", turn, bIsHost)
	}
	if r.Reconnect("a") {
		t.Error("un jugador expulsado pudo reconectarse")
	}
}

func TestStaleDisconnectTimerIsIgnored(t *testing.T) {
	r := newTestRoom(t, testConfig(), "a", "b")
	r.MarkDisconnected("b", time.Hour, nil) // gen 1
	r.Reconnect("b")                        // gen 2
	r.MarkDisconnected("b", time.Hour, nil) // gen 3

	if r.removeIfStillDisconnected("b", 1) {
		t.Fatal("un timer viejo expulso al jugador")
	}
	if !r.removeIfStillDisconnected("b", 3) {
		t.Fatal("el timer vigente no expulso al jugador")
	}
}

func TestCleanName(t *testing.T) {
	ok := map[string]string{
		"Agustín":                            "Agustín",
		"Ñandú Peña":                         "Ñandú Peña",
		"José: el 1º":                        "José: el 1º",
		"   Ana    María  ":                  "Ana María",
		"tab\tsalto\nnulo\x00fin":            "tab salto nulo fin",
		"Maximiliano Fernández de la Torre": "Maximiliano Fernánde",
		"<b>x</b>":                           "<b>x</b>", // se escapa al mostrarlo
	}
	for in, want := range ok {
		got, valid := CleanName(in)
		if !valid || got != want {
			t.Errorf("CleanName(%q) = %q, %v; quiero %q", in, got, valid, want)
		}
	}
	for _, in := range []string{"", "    ", "\t\n", "\xff\xfe"} {
		if got, valid := CleanName(in); valid {
			t.Errorf("CleanName(%q) acepto %q", in, got)
		}
	}
}

func TestReserveName(t *testing.T) {
	r := newTestRoom(t, testConfig(), "a")
	if _, ok := r.PendingName("b"); ok {
		t.Fatal("hay un nombre sin reservar")
	}
	r.ReserveName("b", "Beto")
	if name, ok := r.PendingName("b"); !ok || name != "Beto" {
		t.Fatalf("PendingName = %q, %v", name, ok)
	}
	r.AddPlayer(&Player{ID: "b", Name: "Beto"})
	if _, ok := r.PendingName("b"); ok {
		t.Error("la reserva sigue despues de entrar")
	}
}
