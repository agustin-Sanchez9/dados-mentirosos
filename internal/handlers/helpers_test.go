package handlers

import (
	"dados-mentirosos/internal/game"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Las plantillas se leen con rutas relativas a la raiz del repositorio.
func TestMain(m *testing.M) {
	if err := os.Chdir("../.."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// testServer levanta el router real del juego.
func testServer(t *testing.T) (*httptest.Server, *game.GameManager) {
	t.Helper()
	gm := game.NewGameManager()
	srv := httptest.NewServer(NewRouter(gm))
	t.Cleanup(srv.Close)
	return srv, gm
}

// withGrace cambia el periodo de gracia de reconexion durante un test.
func withGrace(t *testing.T, d time.Duration) {
	t.Helper()
	old := ReconnectGrace
	ReconnectGrace = d
	t.Cleanup(func() { ReconnectGrace = old })
}

// player simula un navegador: cookies propias y un websocket a la sala.
type player struct {
	t      *testing.T
	srv    *httptest.Server
	http   *http.Client
	roomID string

	mu   sync.Mutex
	ws   *websocket.Conn
	msgs []string
}

func newPlayer(t *testing.T, srv *httptest.Server) *player {
	jar, _ := cookiejar.New(nil)
	return &player{
		t:   t,
		srv: srv,
		http: &http.Client{
			Jar:           jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// post envia un formulario y devuelve la respuesta (con el cuerpo leido).
func (p *player) post(path string, form url.Values) *http.Response {
	p.t.Helper()
	resp, err := p.http.PostForm(p.srv.URL+path, form)
	if err != nil {
		p.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// action hace un POST a /game/... de la sala del jugador y devuelve el codigo.
func (p *player) action(path string, form url.Values) int {
	p.t.Helper()
	return p.post(path+"?roomID="+p.roomID, form).StatusCode
}

func (p *player) createRoom(name string) string {
	p.t.Helper()
	loc := p.post("/create-room", url.Values{"player_name": {name}}).Header.Get("Location")
	if !strings.HasPrefix(loc, "/room/") {
		p.t.Fatalf("crear sala %q redirigio a %q", name, loc)
	}
	p.roomID = strings.TrimPrefix(loc, "/room/")
	return p.roomID
}

func (p *player) joinRoom(name, roomID string) string {
	p.t.Helper()
	loc := p.post("/join-room", url.Values{"player_name": {name}, "room_id": {roomID}}).Header.Get("Location")
	if loc == "/room/"+roomID {
		p.roomID = roomID
	}
	return loc
}

func (p *player) cookieValue() string {
	u, _ := url.Parse(p.srv.URL)
	for _, c := range p.http.Jar.Cookies(u) {
		if c.Name == "player_id" {
			return c.Value
		}
	}
	return ""
}

// connect abre el websocket con la cookie del jugador.
func (p *player) connect() {
	p.t.Helper()
	p.connectWithCookie("player_id=" + p.cookieValue())
}

func (p *player) connectWithCookie(cookie string) {
	p.t.Helper()
	hdr := http.Header{}
	hdr.Set("Cookie", cookie)
	wsURL := "ws" + strings.TrimPrefix(p.srv.URL, "http") + "/ws/" + p.roomID
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		p.t.Fatalf("websocket: %v", err)
	}
	p.mu.Lock()
	p.ws = ws
	p.msgs = nil
	p.mu.Unlock()
	go func() {
		for {
			_, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			p.mu.Lock()
			p.msgs = append(p.msgs, string(msg))
			p.mu.Unlock()
		}
	}()
	p.t.Cleanup(func() { ws.Close() })
}

// disconnect cierra el websocket (como cerrar la pestaña o recargar).
func (p *player) disconnect() {
	p.mu.Lock()
	ws := p.ws
	p.mu.Unlock()
	ws.Close()
}

func (p *player) last() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.msgs) == 0 {
		return ""
	}
	return p.msgs[len(p.msgs)-1]
}

func (p *player) all() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.msgs, "\n")
}

// waitLast espera a que el ultimo mensaje recibido contenga text.
func (p *player) waitLast(text string) {
	p.t.Helper()
	waitFor(p.t, "mensaje con "+text, func() bool { return strings.Contains(p.last(), text) })
}

// waitFor reintenta cond hasta que se cumpla o pasen 3 segundos.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("tiempo agotado esperando: %s", what)
}

// lobby crea una sala con un host y los invitados conectados, en ese orden.
func lobby(t *testing.T, srv *httptest.Server, gm *game.GameManager, names ...string) (*game.Room, []*player) {
	t.Helper()
	host := newPlayer(t, srv)
	roomID := host.createRoom(names[0])
	host.connect()
	players := []*player{host}
	room, err := gm.GetRoom(roomID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "host en la sala", func() bool { return room.PlayerCount() == 1 })
	for i, name := range names[1:] {
		p := newPlayer(t, srv)
		if loc := p.joinRoom(name, roomID); loc != "/room/"+roomID {
			t.Fatalf("%s no pudo unirse: %s", name, loc)
		}
		p.connect()
		want := i + 2
		waitFor(t, name+" en la sala", func() bool { return room.PlayerCount() == want })
		players = append(players, p)
	}
	return room, players
}

// started arma la sala y empieza la partida (abre el host).
func started(t *testing.T, srv *httptest.Server, gm *game.GameManager, names ...string) (*game.Room, []*player) {
	t.Helper()
	room, players := lobby(t, srv, gm, names...)
	if code := players[0].action("/game/start", nil); code != http.StatusOK {
		t.Fatalf("start: %d", code)
	}
	for _, p := range players {
		p.waitLast("game-container")
	}
	return room, players
}

func (p *player) id() string {
	id, _, _ := strings.Cut(p.cookieValue(), ":")
	return id
}

func byID(players []*player, id string) *player {
	for _, p := range players {
		if p.id() == id {
			return p
		}
	}
	return nil
}

// snapshot lee el estado de la sala con el lock tomado.
func snapshot(room *game.Room, fn func()) {
	room.Mutex.RLock()
	defer room.Mutex.RUnlock()
	fn()
}
