package handlers

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func (p *player) get(path string) *http.Response {
	p.t.Helper()
	resp, err := p.http.Get(p.srv.URL + path)
	if err != nil {
		p.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// Abrir el enlace de una sala sin haberse unido lleva al inicio con el motivo
// y el codigo, en lugar de mostrar la sala y un error generico.
func TestDirectLinkRedirectsWithReason(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Host", "Beto")
	host := players[0]

	redirect := func(p *player, path string) string {
		t.Helper()
		resp := p.get(path)
		if resp.StatusCode != http.StatusSeeOther {
			return resp.Status
		}
		return resp.Header.Get("Location")
	}

	if loc := redirect(newPlayer(t, srv), "/room/zzzzz"); loc != "/?error=notfound" {
		t.Errorf("sala inexistente -> %s", loc)
	}
	if loc := redirect(newPlayer(t, srv), "/room/"+room.ID); loc != "/?error=join&room="+room.ID {
		t.Errorf("sin unirse -> %s", loc)
	}
	// Los que ya estan (o reservaron nombre) siguen entrando, por ejemplo al recargar
	if resp := host.get("/room/" + room.ID); resp.StatusCode != http.StatusOK {
		t.Errorf("el host no puede recargar la sala: %s", resp.Status)
	}
	reserved := newPlayer(t, srv)
	reserved.joinRoom("Caro", room.ID)
	if resp := reserved.get("/room/" + room.ID); resp.StatusCode != http.StatusOK {
		t.Errorf("quien se unio desde el inicio no entra: %s", resp.Status)
	}

	host.action("/game/config", url.Values{"max_players": {"3"}, "turn_duration": {"0"}})
	reserved.connect()
	waitFor(t, "Caro en la sala", func() bool { return room.PlayerCount() == 3 })
	if loc := redirect(newPlayer(t, srv), "/room/"+room.ID); loc != "/?error=full&room="+room.ID {
		t.Errorf("sala llena -> %s", loc)
	}

	host.action("/game/start", nil)
	if loc := redirect(newPlayer(t, srv), "/room/"+room.ID); loc != "/?error=started&room="+room.ID {
		t.Errorf("partida empezada -> %s", loc)
	}
	if resp := players[1].get("/room/" + room.ID); resp.StatusCode != http.StatusOK {
		t.Errorf("un jugador no puede recargar durante la partida: %s", resp.Status)
	}
}

func TestLeaveLobby(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Host", "Beto", "Caro")
	host, beto := players[0], players[1]

	resp := host.post("/game/leave?roomID="+room.ID, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Redirect") != "/" {
		t.Fatalf("leave: %s, HX-Redirect=%q", resp.Status, resp.Header.Get("HX-Redirect"))
	}
	// Sale al instante, sin esperar el periodo de gracia
	if room.PlayerCount() != 2 {
		t.Errorf("jugadores: %d", room.PlayerCount())
	}
	if !room.IsHost(beto.id()) {
		t.Error("el host debia pasar a Beto")
	}
	beto.waitLast("COMENZAR PARTIDA")
	if strings.Contains(host.all(), "Ya no formas parte") {
		t.Error("quien sale no deberia ver el aviso de expulsion")
	}

	// Ya no puede volver con la misma cookie sin pasar por el inicio
	if loc := host.get("/room/" + room.ID).Header.Get("Location"); !strings.HasPrefix(loc, "/?error=join") {
		t.Errorf("volver tras salir -> %q", loc)
	}
}

func TestLeaveDuringGame(t *testing.T) {
	srv, gm := testServer(t)
	room, players := started(t, srv, gm, "Ana", "Beto", "Caro")

	// Quien tiene el turno se va: el turno pasa y la partida sigue
	first := turnOf(room, players)
	first.post("/game/leave?roomID="+room.ID, nil)
	if room.CurrentStatus() != "PLAYING" || room.PlayerCount() != 2 {
		t.Fatalf("status %s con %d jugadores", room.CurrentStatus(), room.PlayerCount())
	}
	next := turnOf(room, players)
	if next == nil || next == first {
		t.Fatal("el turno no paso a otro jugador")
	}
	if code := next.action("/game/bet", url.Values{"quantity": {"1"}, "face": {"3"}}); code != http.StatusOK {
		t.Errorf("la partida no sigue: %d", code)
	}

	// Queda uno solo: vuelta al lobby
	next.post("/game/leave?roomID="+room.ID, nil)
	if room.CurrentStatus() != "WAITING" {
		t.Errorf("status: %s", room.CurrentStatus())
	}
}

func TestTurnTimerVisibleToEveryone(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Ana", "Beto", "Caro")
	players[0].action("/game/config", url.Values{"max_players": {"7"}, "turn_duration": {"30"}})
	players[0].action("/game/start", nil)

	for _, p := range players {
		p.waitLast("game-container")
		msg := p.last()
		if !strings.Contains(msg, `data-remaining-ms="`) || !strings.Contains(msg, `data-total-ms="30000"`) {
			t.Errorf("sin temporizador en la pantalla de %s", p.id())
		}
		if !strings.Contains(msg, "data-timer-bar") || !strings.Contains(msg, "data-timer-text") {
			t.Errorf("faltan la barra o el contador para %s", p.id())
		}
	}

	// Sin limite de tiempo no se muestra nada
	players[0].post("/game/restart?roomID="+room.ID, nil)
	players[0].action("/game/config", url.Values{"max_players": {"7"}, "turn_duration": {"0"}})
	players[0].action("/game/start", nil)
	for _, p := range players {
		waitFor(t, "nueva partida", func() bool {
			return strings.Contains(p.last(), "game-container") && !strings.Contains(p.last(), "data-remaining-ms")
		})
	}
}

func TestLeaveButtonOnEveryScreen(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Ana", "Beto")
	leave := `hx-post="/game/leave?roomID=` + room.ID + `"`

	players[1].waitLast("lobby-settings")
	if !strings.Contains(players[1].last(), leave) {
		t.Error("falta el boton en el lobby")
	}

	players[0].action("/game/start", nil)
	players[1].waitLast("game-container")
	if !strings.Contains(players[1].last(), leave) {
		t.Error("falta el boton en la partida")
	}

	players[0].action("/game/bet", url.Values{"quantity": {"1"}, "face": {"2"}})
	if code := players[1].action("/game/liar", nil); code != http.StatusOK {
		t.Fatalf("liar: %d", code)
	}
	players[1].waitLast("DADOS REVELADOS")
	if !strings.Contains(players[1].last(), leave) {
		t.Error("falta el boton en los resultados")
	}
}
