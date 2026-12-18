package handlers

import (
	"dados-mentirosos/internal/game"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// turnOf devuelve el jugador al que le toca.
func turnOf(room *game.Room, players []*player) *player {
	var id string
	snapshot(room, func() { id = room.State.CurrentPlayerID })
	return byID(players, id)
}

func TestStartNeedsTwoPlayers(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Solo")
	if code := players[0].action("/game/start", nil); code != http.StatusBadRequest {
		t.Errorf("empezar solo: %d", code)
	}
	if room.CurrentStatus() != "WAITING" {
		t.Error("la partida empezo con un jugador")
	}
}

func TestOnlyHostControlsTheGame(t *testing.T) {
	srv, gm := testServer(t)
	_, players := lobby(t, srv, gm, "Host", "Beto")
	guest := players[1]
	for _, path := range []string{"/game/start", "/game/next-round", "/game/restart"} {
		if code := guest.action(path, nil); code != http.StatusForbidden {
			t.Errorf("%s por un invitado: %d", path, code)
		}
	}
}

func TestBetErrorsAreShownInline(t *testing.T) {
	srv, gm := testServer(t)
	room, players := started(t, srv, gm, "Ana", "Beto")
	current := turnOf(room, players)

	resp, err := current.http.PostForm(srv.URL+"/game/bet?roomID="+room.ID, url.Values{"quantity": {"99"}, "face": {"3"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity ||
		resp.Header.Get("HX-Retarget") != "#bet-error" || resp.Header.Get("HX-Reswap") != "innerHTML" {
		t.Fatalf("respuesta: %d %v", resp.StatusCode, resp.Header)
	}
	if !strings.Contains(string(body), "solo hay 10 dados en la mesa") {
		t.Errorf("mensaje: %q", body)
	}

	// Llamar mentiroso sin apuesta tambien se muestra en linea
	resp, _ = current.http.PostForm(srv.URL+"/game/liar?roomID="+room.ID, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity || resp.Header.Get("HX-Retarget") != "#bet-error" {
		t.Errorf("liar sin apuesta: %d", resp.StatusCode)
	}
}

func TestControlsSuggestAValidBet(t *testing.T) {
	srv, gm := testServer(t)
	room, players := started(t, srv, gm, "Ana", "Beto")
	first := turnOf(room, players)
	if !strings.Contains(first.last(), `value="1"`) || !strings.Contains(first.last(), `max="10"`) {
		t.Error("la primera apuesta sugerida no es 1 (de 10 dados)")
	}
	if code := first.action("/game/bet", url.Values{"quantity": {"3"}, "face": {"4"}}); code != http.StatusOK {
		t.Fatalf("apuesta: %d", code)
	}
	second := turnOf(room, players)
	second.waitLast(`min="4"`)
	if !strings.Contains(second.last(), `id="face" name="face" readonly hidden`) {
		t.Error("faltan los controles de apuesta")
	}

	// Si la apuesta cubre todos los dados solo queda llamar mentiroso
	second.action("/game/bet", url.Values{"quantity": {"10"}, "face": {"4"}})
	first.waitLast("solo puedes llamar mentiroso")
}

func TestLateJoinerIsRejected(t *testing.T) {
	srv, gm := testServer(t)
	room, _ := started(t, srv, gm, "Ana", "Beto")
	// Reservo un nombre como si se hubiera unido antes de empezar, y conecto tarde
	late := newPlayer(t, srv)
	late.roomID = room.ID
	room.ReserveName("7f0c2c8e-1111-4222-8333-444455556666", "Tarde")
	late.connectWithCookie("player_id=7f0c2c8e-1111-4222-8333-444455556666")
	late.waitLast("No puedes unirte")
	if room.PlayerCount() != 2 {
		t.Error("el jugador tardio entro a la partida")
	}
}

func TestReloadDuringGameKeepsDiceAndTurn(t *testing.T) {
	withGrace(t, 300*time.Millisecond)
	srv, gm := testServer(t)
	room, players := started(t, srv, gm, "Ana", "Beto", "Caro")
	beto := players[1]

	var dice []game.Dice
	var turn string
	snapshot(room, func() {
		dice = append(dice, room.Players[beto.id()].Dice...)
		turn = room.State.CurrentPlayerID
	})

	for i := 0; i < 3; i++ { // recargas seguidas
		beto.disconnect()
		time.Sleep(20 * time.Millisecond)
		beto.connect()
		beto.waitLast("game-container")
	}
	time.Sleep(ReconnectGrace + 100*time.Millisecond)

	snapshot(room, func() {
		p, ok := room.Players[beto.id()]
		if !ok {
			t.Fatal("Beto fue expulsado por recargar")
		}
		for i := range dice {
			if p.Dice[i] != dice[i] {
				t.Fatal("cambiaron sus dados al recargar")
			}
		}
		if room.State.CurrentPlayerID != turn || len(room.PlayerOrder) != 3 || room.Status != "PLAYING" {
			t.Errorf("la partida cambio: turno=%v mesa=%d status=%s", room.State.CurrentPlayerID == turn, len(room.PlayerOrder), room.Status)
		}
	})
}

func TestPlayerWhoNeverReturnsIsRemoved(t *testing.T) {
	withGrace(t, 100*time.Millisecond)
	srv, gm := testServer(t)
	room, players := started(t, srv, gm, "Ana", "Beto", "Caro")
	ana, beto, caro := players[0], players[1], players[2]

	ana.disconnect() // tenia el turno y era host
	waitFor(t, "expulsion de Ana", func() bool { return room.PlayerCount() == 2 })
	if turnOf(room, players) != beto || !room.IsHost(beto.id()) {
		t.Fatal("el turno y el host debian pasar a Beto")
	}
	if code := beto.action("/game/bet", url.Values{"quantity": {"1"}, "face": {"3"}}); code != http.StatusOK {
		t.Errorf("la partida no sigue: %d", code)
	}

	ana.connect() // vuelve tarde: ya no es parte de la sala
	ana.waitLast("únete desde la página de inicio")
	if room.PlayerCount() != 2 {
		t.Error("Ana volvio a entrar despues de ser expulsada")
	}

	caro.disconnect() // queda uno solo: vuelta al lobby
	beto.waitLast("lobby-settings")
	if room.CurrentStatus() != "WAITING" {
		t.Errorf("status: %s", room.CurrentStatus())
	}
}

func TestOpponentsFollowSeatOrder(t *testing.T) {
	srv, gm := testServer(t)
	_, players := started(t, srv, gm, "Ana", "Beto", "Caro", "Dani")
	screen := players[2].last() // Caro: rivales Dani, Ana, Beto
	last := -1
	for _, name := range []string{"Dani", "Ana", "Beto"} {
		i := strings.Index(screen, ">"+name+"<")
		if i <= last {
			t.Fatalf("%s fuera de orden en la pantalla de Caro", name)
		}
		last = i
	}
}

// playRound: el de turno apuesta 1 x 3 y el siguiente llama mentiroso.
func playRound(t *testing.T, room *game.Room, players []*player) *game.GameResult {
	t.Helper()
	if code := turnOf(room, players).action("/game/bet", url.Values{"quantity": {"1"}, "face": {"3"}}); code != http.StatusOK {
		t.Fatalf("bet: %d", code)
	}
	if code := turnOf(room, players).action("/game/liar", nil); code != http.StatusOK {
		t.Fatalf("liar: %d", code)
	}
	var res *game.GameResult
	snapshot(room, func() { res = room.LastResult })
	return res
}

func TestLoseDiceGameUntilChampion(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Ana", "Beto", "Caro")
	host := players[0]
	host.action("/game/config", url.Values{"dices_amount": {"3"}, "turn_duration": {"0"}, "min_bet_increment": {"1"}, "lose_dice": {"on"}})
	host.action("/game/start", nil)

	totalLeft := func() (n int) {
		snapshot(room, func() {
			for _, p := range room.Players {
				n += p.DiceLeft
			}
		})
		return
	}
	if totalLeft() != 9 {
		t.Fatalf("dados iniciales: %d", totalLeft())
	}

	for round := 1; round <= 9; round++ {
		before := totalLeft()
		res := playRound(t, room, players)
		if !res.DiceLost || totalLeft() != before-1 {
			t.Fatalf("ronda %d: dados %d -> %d", round, before, totalLeft())
		}
		loser := byID(players, res.LoserID)
		if res.Eliminated {
			loser.waitLast("perdió su último dado")
		} else {
			loser.waitLast("pierde un dado")
		}

		if res.GameOver {
			champion := byID(players, res.ChampionID)
			champion.waitLast("¡Ganaste la partida!")
			host.waitLast("NUEVA PARTIDA")
			if code := host.action("/game/start", nil); code != http.StatusOK {
				t.Fatalf("nueva partida: %d", code)
			}
			if totalLeft() != 9 || room.CurrentStatus() != "PLAYING" {
				t.Fatalf("nueva partida: dados=%d", totalLeft())
			}
			return
		}

		host.action("/game/next-round", nil)
		snapshot(room, func() {
			for _, p := range room.Players {
				if len(p.Dice) != p.DiceLeft {
					t.Errorf("%s tiro %d dados con %d restantes", p.Name, len(p.Dice), p.DiceLeft)
				}
			}
		})
		if res.Eliminated {
			loser.waitLast("TE QUEDASTE SIN DADOS")
		}
	}
	t.Fatal("la partida no termino")
}
