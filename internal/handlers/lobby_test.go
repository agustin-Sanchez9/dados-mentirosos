package handlers

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPlayerCookieHoldsOnlyTheID(t *testing.T) {
	srv, _ := testServer(t)
	p := newPlayer(t, srv)
	resp := p.post("/create-room", url.Values{"player_name": {"Agustín: el 1º"}})
	setCookie := resp.Header.Get("Set-Cookie")
	if strings.Contains(p.cookieValue(), ":") || strings.Contains(setCookie, "Agust") {
		t.Errorf("la cookie lleva el nombre: %s", setCookie)
	}
	if !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Lax") {
		t.Errorf("faltan atributos de seguridad: %s", setCookie)
	}
}

func TestNamesKeepAccentsAndAreEscaped(t *testing.T) {
	srv, gm := testServer(t)
	names := []string{"Agustín", "Ñandú Peña", "José: el 1º"}
	_, players := lobby(t, srv, gm, append(names, "<img src=x onerror=alert(1)>")...)
	host := players[0]

	// Espera la lista que ya incluye al ultimo jugador en entrar
	host.waitLast("&lt;img")
	list := host.last()
	for _, n := range names {
		if !strings.Contains(list, html.EscapeString(n)) {
			t.Errorf("la lista no muestra %q", n)
		}
	}
	if strings.Contains(list, "<img") {
		t.Error("el nombre con HTML no se escapo (XSS)")
	}
}

func TestNameIsNormalized(t *testing.T) {
	srv, gm := testServer(t)
	room, _ := lobby(t, srv, gm, "   Ana    María  ", "Maximiliano Fernández de la Torre")
	var names []string
	snapshot(room, func() {
		for _, p := range room.PlayersBySeatLocked() {
			names = append(names, p.Name)
		}
	})
	if strings.Join(names, "|") != "Ana María|Maximiliano Fernánde" {
		t.Errorf("nombres guardados: %q", names)
	}
}

func TestInvalidNamesAreRejected(t *testing.T) {
	srv, gm := testServer(t)
	room, _ := lobby(t, srv, gm, "Host")
	for _, bad := range []string{"", "    ", "\t\n"} {
		p := newPlayer(t, srv)
		if loc := p.post("/create-room", url.Values{"player_name": {bad}}).Header.Get("Location"); loc != "/?error=name" {
			t.Errorf("crear con %q -> %s", bad, loc)
		}
		if loc := p.joinRoom(bad, room.ID); loc != "/?error=name" {
			t.Errorf("unirse con %q -> %s", bad, loc)
		}
	}
}

func TestJoinErrors(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Host", "Beto")

	p := newPlayer(t, srv)
	if loc := p.joinRoom("X", "zzzzz"); loc != "/?error=notfound" {
		t.Errorf("sala inexistente -> %s", loc)
	}
	// El codigo se acepta con mayusculas y espacios
	if loc := p.joinRoom("X", "  "+strings.ToUpper(room.ID)+" "); loc != "/room/"+room.ID {
		t.Errorf("codigo en mayusculas -> %s", loc)
	}

	players[0].action("/game/config", url.Values{"max_players": {"2"}, "turn_duration": {"0"}})
	if loc := newPlayer(t, srv).joinRoom("Y", room.ID); loc != "/?error=full" {
		t.Errorf("sala llena -> %s", loc)
	}

	players[0].action("/game/config", url.Values{"max_players": {"7"}, "turn_duration": {"0"}})
	players[0].action("/game/start", nil)
	if loc := newPlayer(t, srv).joinRoom("Z", room.ID); loc != "/?error=started" {
		t.Errorf("partida empezada -> %s", loc)
	}
}

func TestGameEndpointsRequireCookie(t *testing.T) {
	srv, gm := testServer(t)
	room, _ := lobby(t, srv, gm, "Host")
	anon := newPlayer(t, srv)
	anon.roomID = room.ID
	for _, path := range []string{"/game/start", "/game/bet", "/game/liar", "/game/config", "/game/next-round", "/game/restart"} {
		if code := anon.action(path, nil); code != http.StatusUnauthorized {
			t.Errorf("%s sin cookie: %d", path, code)
		}
	}
	resp, err := http.Get(srv.URL + "/ws/" + room.ID)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("websocket sin cookie: %d", resp.StatusCode)
	}
}

func TestDirectLinkWithoutJoiningIsRejected(t *testing.T) {
	srv, gm := testServer(t)
	room, _ := lobby(t, srv, gm, "Host")
	intruder := newPlayer(t, srv)
	intruder.roomID = room.ID
	intruder.connectWithCookie("player_id=7f0c2c8e-1111-4222-8333-444455556666")
	intruder.waitLast("únete desde la página de inicio")
	if room.PlayerCount() != 1 {
		t.Error("el intruso quedo en la sala")
	}
}

func TestConfigUpdate(t *testing.T) {
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Host", "Beto", "Caro")
	host, guest := players[0], players[1]

	// El formulario no manda max_players: no debe bajar a 2
	host.action("/game/config", url.Values{"dices_amount": {"4"}, "turn_duration": {"30"}, "min_bet_increment": {"2"}, "wild_aces": {"on"}, "lose_dice": {"on"}})
	cfg := room.ConfigSnapshot()
	if cfg.MaxPlayers != 7 || cfg.DicesAmount != 4 || cfg.TurnDuration != 30 || cfg.MinBetIncrement != 2 || !cfg.WildAces || !cfg.LoseDice {
		t.Fatalf("config: %+v", cfg)
	}
	guest.waitLast("Activado (gana el último con dados)")

	// Valores fuera de rango se ignoran
	host.action("/game/config", url.Values{"dices_amount": {"99"}, "max_players": {"1"}, "turn_duration": {"-5"}, "min_bet_increment": {"30"}, "lose_dice": {"on"}, "wild_aces": {"on"}})
	if got := room.ConfigSnapshot(); got != cfg {
		t.Errorf("valores invalidos aplicados: %+v", got)
	}

	if code := guest.action("/game/config", url.Values{"dices_amount": {"3"}}); code != http.StatusForbidden {
		t.Errorf("config de un invitado: %d", code)
	}
}

func TestReloadInLobbyKeepsPlayerAndHost(t *testing.T) {
	withGrace(t, 300*time.Millisecond)
	srv, gm := testServer(t)
	room, players := lobby(t, srv, gm, "Ana", "Beto")
	host, guest := players[0], players[1]

	host.disconnect()
	guest.waitLast("reconectando")
	host.connect()
	host.waitLast("lobby-settings")
	time.Sleep(ReconnectGrace + 100*time.Millisecond)
	if room.PlayerCount() != 2 || !room.IsHost(host.id()) {
		t.Fatalf("tras recargar: jugadores=%d, Ana host=%v", room.PlayerCount(), room.IsHost(host.id()))
	}

	// La conexion nueva llega antes de que se cierre la vieja
	oldWS := guest.ws
	guest.connect()
	guest.waitLast("lobby-settings")
	oldWS.Close()
	time.Sleep(ReconnectGrace + 100*time.Millisecond)
	if room.PlayerCount() != 2 {
		t.Error("cerrar la pestaña vieja expulso al jugador")
	}
}
