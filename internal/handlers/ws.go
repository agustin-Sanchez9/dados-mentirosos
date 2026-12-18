package handlers

import (
	"bytes"
	"dados-mentirosos/internal/game"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/olahol/melody"
)

// Claves guardadas en cada sesion de Melody
const (
	keyRoomID     = "roomID"
	keyPlayerID   = "playerID"
	keyRejected   = "rejected" // la sesion fue rechazada al conectar (sala llena, partida empezada...)
)

// ReconnectGrace es el tiempo que un jugador desconectado conserva su lugar
// en la sala (y en la partida) antes de ser expulsado.
var ReconnectGrace = 30 * time.Second

type WSHandler struct {
	Manager *game.GameManager
	Melody  *melody.Melody
	GameH   *GameHandler
}

func NewWSHandler(m *melody.Melody, gm *game.GameManager, gh *GameHandler) *WSHandler {
	handler := &WSHandler{
		Manager: gm,
		Melody:  m,
		GameH:   gh,
	}

	handler.Melody.HandleConnect(handler.onConnect)
	handler.Melody.HandleDisconnect(handler.onDisconnect)

	return handler
}

// onConnect se ejecuta cuando alguien abre el websocket de una sala
func (h *WSHandler) onConnect(s *melody.Session) {
	roomID := s.MustGet(keyRoomID).(string)
	playerID := s.MustGet(keyPlayerID).(string)

	room, err := h.Manager.GetRoom(roomID)
	if err != nil {
		h.reject(s, "La sala no existe.")
		return
	}

	room.SetOnUpdateIfNil(h.broadcastGameState)

	// Si el jugador ya estaba en la sala (recargo la pagina, perdio la
	// conexion un momento u otra pestaña) recupera su lugar, aunque la
	// partida ya haya empezado.
	if room.Reconnect(playerID) {
		fmt.Printf("Jugador %s reconectado a sala %s\n", playerID, roomID)
	} else {
		// El nombre se eligio en el formulario de inicio y se guardo en la sala
		playerName, ok := room.PendingName(playerID)
		if !ok {
			h.reject(s, "Para entrar a esta sala, únete desde la página de inicio con su código.")
			return
		}
		err = room.AddPlayer(&game.Player{ID: playerID, Name: playerName})
		if err != nil && !errors.Is(err, game.ErrPlayerExist) {
			h.reject(s, "No puedes unirte: "+err.Error()+".")
			return
		}
		fmt.Printf("Jugador %s conectado a sala %s\n", playerName, roomID)
	}

	if room.CurrentStatus() == "WAITING" {
		h.BroadcastPlayerList(roomID)
	}

	room.Mutex.RLock()
	htmlState := h.renderStateFor(room, playerID)
	room.Mutex.RUnlock()
	s.Write([]byte(htmlState))
}

// onDisconnect se ejecuta cuando se cierra el websocket
func (h *WSHandler) onDisconnect(s *melody.Session) {
	if rejected, _ := s.Get(keyRejected); rejected == true {
		return // nunca formo parte de la sala
	}
	roomID := s.MustGet(keyRoomID).(string)
	playerID := s.MustGet(keyPlayerID).(string)

	// Si el jugador sigue conectado desde otra pestaña no se lo saca de la sala
	for _, other := range h.roomSessions(roomID) {
		if other != s && !other.IsClosed() && other.MustGet(keyPlayerID).(string) == playerID {
			return
		}
	}

	room, err := h.Manager.GetRoom(roomID)
	if err != nil {
		return
	}

	// No se expulsa de inmediato: recargar la pagina cierra el websocket
	// y abre otro. Solo se lo saca si no vuelve durante ReconnectGrace.
	room.MarkDisconnected(playerID, ReconnectGrace, func() {
		fmt.Printf("Jugador %s expulsado de sala %s por no reconectarse\n", playerID, roomID)
		h.broadcastGameState(roomID)
	})

	// En el lobby se muestra al jugador como desconectado. Durante la partida
	// no se re-renderiza para no borrar la apuesta que alguien esta armando.
	if room.CurrentStatus() == "WAITING" {
		h.BroadcastPlayerList(roomID)
	}
}

// reject muestra un error al cliente y cierra la sesion sin agregarlo a la sala
func (h *WSHandler) reject(s *melody.Session, msg string) {
	s.Set(keyRejected, true)
	s.Write([]byte(fmt.Sprintf(
		`<div id="content" hx-swap-oob="innerHTML"><div class="bg-slate-800 p-8 rounded-lg shadow-xl w-96 text-center">
            <p class="text-red-400 font-bold mb-4">%s</p>
            <a href="/" class="text-blue-400 underline">Volver al inicio</a>
        </div></div>`,
		template.HTMLEscapeString(msg))))
	s.Close()
}

// roomSessions devuelve las sesiones activas (no rechazadas) de una sala
func (h *WSHandler) roomSessions(roomID string) []*melody.Session {
	all, _ := h.Melody.Sessions()
	sessions := make([]*melody.Session, 0, len(all))
	for _, s := range all {
		if sID, ok := s.Get(keyRoomID); !ok || sID.(string) != roomID {
			continue
		}
		if rejected, _ := s.Get(keyRejected); rejected == true {
			continue
		}
		if _, ok := s.Get(keyPlayerID); !ok {
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions
}

// HandleRequest es el endpoint HTTP que transforma la conexion en WebSocket
func (h *WSHandler) HandleRequest(w http.ResponseWriter, r *http.Request) {
	roomID := chi.URLParam(r, "roomID")

	// La cookie solo identifica al jugador; el nombre esta en la sala
	playerID, ok := playerIDFromRequest(r)
	if !ok {
		http.Error(w, "No autorizado", http.StatusUnauthorized)
		return
	}

	// Pasamos datos a la sesión de Melody para usarlos en onConnect
	keys := map[string]interface{}{
		keyRoomID:   roomID,
		keyPlayerID: playerID,
	}

	h.Melody.HandleRequestWithKeys(w, r, keys)
}

// BroadcastPlayerList genera el HTML de la lista y lo envía a todos en la sala
func (h *WSHandler) BroadcastPlayerList(roomID string) {
	room, err := h.Manager.GetRoom(roomID)
	if err != nil {
		return
	}

	tmpl, err := template.ParseFiles(
		"ui/html/partials/lobby/players.html",
		"ui/html/partials/lobby/controls.html",
	)
	if err != nil {
		fmt.Printf("Error parseando lista/controles: %v\n", err)
		return
	}

	sessions := h.roomSessions(roomID)
	messages := make([][]byte, len(sessions))

	room.Mutex.RLock()
	var listBuffer bytes.Buffer
	err = tmpl.ExecuteTemplate(&listBuffer, "lobby_players", map[string]interface{}{
		"Players": room.PlayersBySeatLocked(),
		"OOB":     true,
	})
	if err != nil {
		room.Mutex.RUnlock()
		fmt.Printf("Error exec lista de jugadores: %v\n", err)
		return
	}

	for i, s := range sessions {
		playerID := s.MustGet(keyPlayerID).(string)
		isHost := false
		if p, ok := room.Players[playerID]; ok {
			isHost = p.IsHost
		}

		var controlsBuffer bytes.Buffer
		err := tmpl.ExecuteTemplate(&controlsBuffer, "lobby_controls", map[string]interface{}{
			"RoomID": roomID,
			"IsHost": isHost,
		})
		if err != nil {
			fmt.Printf("Error exec template: %v\n", err)
			continue
		}
		messages[i] = []byte(listBuffer.String() + "\n" + controlsBuffer.String())
	}
	room.Mutex.RUnlock()

	for i, s := range sessions {
		if messages[i] != nil {
			s.Write(messages[i])
		}
	}
}

// broadcastGameState envia a cada jugador la pantalla que le corresponde.
// Tambien se usa como callback del timer, por eso nunca debe entrar en panic.
func (h *WSHandler) broadcastGameState(roomID string) {
	defer func() {
		if rec := recover(); rec != nil {
			fmt.Printf("panic en broadcastGameState(%s): %v\n", roomID, rec)
		}
	}()

	room, err := h.Manager.GetRoom(roomID)
	if err != nil {
		return
	}

	sessions := h.roomSessions(roomID)
	messages := make([]string, len(sessions))

	// Se genera todo el HTML con la sala bloqueada para lectura, y se envia despues
	room.Mutex.RLock()
	for i, s := range sessions {
		messages[i] = h.renderStateFor(room, s.MustGet(keyPlayerID).(string))
	}
	room.Mutex.RUnlock()

	for i, s := range sessions {
		s.Write([]byte(messages[i]))
	}
}

// renderStateFor elige la pantalla segun el estado de la sala.
// El llamador debe tener tomado room.Mutex (al menos RLock).
func (h *WSHandler) renderStateFor(room *game.Room, playerID string) string {
	if _, ok := room.Players[playerID]; !ok {
		return `<div id="content" hx-swap-oob="innerHTML"><div class="bg-slate-800 p-8 rounded-lg text-center">
            <p class="text-red-400 font-bold mb-4">Ya no formas parte de esta sala.</p>
            <a href="/" class="text-blue-400 underline">Volver al inicio</a>
        </div></div>`
	}

	switch room.Status {
	case "FINISHED":
		return h.generateResultsHTML(room, playerID)
	case "PLAYING":
		return h.generateGameScreenHTML(room, playerID)
	default:
		return h.generateLobbyHTML(room, playerID)
	}
}

// generateGameScreenHTML rellena la plantilla del juego.
// El llamador debe tener tomado room.Mutex (al menos RLock).
func (h *WSHandler) generateGameScreenHTML(room *game.Room, myPlayerID string) string {
	if room.Status == "FINISHED" && room.LastResult != nil {
		return h.generateResultsHTML(room, myPlayerID)
	}

	me, ok := room.Players[myPlayerID]
	if !ok {
		return `<div id="content" hx-swap-oob="innerHTML"><div class="text-red-500">No formas parte de esta partida</div></div>`
	}

	currentPlayerName := "???"
	if p, ok := room.Players[room.State.CurrentPlayerID]; ok {
		currentPlayerName = p.Name
	}

	type OpponentView struct {
		Name       string
		DiceCount  int
		IsTurn     bool
		Eliminated bool
	}
	// Rivales en orden de mesa, empezando por quien se sienta despues de mi
	seated := room.PlayersBySeatLocked()
	myIdx := 0
	for i, p := range seated {
		if p.ID == myPlayerID {
			myIdx = i
			break
		}
	}
	var opponents []OpponentView
	totalDice := 0
	for k := 1; k <= len(seated); k++ {
		p := seated[(myIdx+k)%len(seated)]
		totalDice += len(p.Dice)
		if p.ID != myPlayerID {
			opponents = append(opponents, OpponentView{
				Name:       p.Name,
				DiceCount:  len(p.Dice),
				IsTurn:     (p.ID == room.State.CurrentPlayerID),
				Eliminated: p.Eliminated,
			})
		}
	}

	lastBetPlayerName := "Nadie"
	if p, ok := room.Players[room.State.LastBetPlayerID]; ok {
		lastBetPlayerName = p.Name
	}

	suggestQty, suggestFace, canBet := room.SuggestedBetLocked()

	// Tiempo restante del turno, visible para todos. Se envia lo que falta
	// (no la hora de fin) para no depender del reloj de cada navegador.
	remainingMs := int64(0)
	if !room.TurnDeadline.IsZero() {
		if remaining := time.Until(room.TurnDeadline); remaining > 0 {
			remainingMs = remaining.Milliseconds()
		}
	}

	data := map[string]interface{}{
		"RoomID":            room.ID,
		"IsMyTurn":          (room.State.CurrentPlayerID == myPlayerID),
		"CurrentPlayerName": currentPlayerName,
		"CurrentBetQty":     room.State.CurrentBetQuantity,
		"CurrentBetFace":    room.State.CurrentBetFace,
		"LastBetPlayer":     lastBetPlayerName,
		"MyDice":            me.Dice,
		"Opponents":         opponents,
		"RemainingMs":       remainingMs,
		"TurnDurationMs":    int64(room.Config.TurnDuration) * 1000,
		"TotalDice":         totalDice,
		"SuggestQty":        suggestQty,
		"SuggestFace":       suggestFace,
		"CanBet":            canBet,
		"IAmEliminated":     me.Eliminated,
		"LoseDice":          room.Config.LoseDice,
	}

	files := []string{
		"ui/html/partials/game/screen.html",   // El tablero
		"ui/html/partials/game/controls.html", // Los botones
		"ui/html/partials/common/leave.html",  // Boton de salir
	}

	tmpl, err := template.ParseFiles(files...)
	if err != nil {
		fmt.Println("Error cargando templates WS:", err)
		return `<div class="text-red-500">Error interno cargando el juego</div>`
	}

	var out strings.Builder
	err = tmpl.ExecuteTemplate(&out, "game_screen", data)
	if err != nil {
		fmt.Println("Error renderizando game_screen:", err)
		return `<div class="text-red-500">Error renderizando el juego</div>`
	}

	return fmt.Sprintf(`<div id="content" hx-swap-oob="innerHTML">%s</div>`, out.String())
}

// generateResultsHTML rellena la plantilla de resultados.
// El llamador debe tener tomado room.Mutex (al menos RLock).
func (h *WSHandler) generateResultsHTML(room *game.Room, myPlayerID string) string {
	if room.LastResult == nil {
		return `<div id="content" hx-swap-oob="innerHTML"><div class="text-red-500">No hay resultados para mostrar</div></div>`
	}

	playersList := room.PlayersBySeatLocked()

	isHost := false
	if p, ok := room.Players[myPlayerID]; ok {
		isHost = p.IsHost
	}

	funcMap := template.FuncMap{
		"toInt": func(i interface{}) int {
			switch v := i.(type) {
			case game.Dice:
				return int(v)
			case int:
				return v
			default:
				return 0
			}
		},
	}
	nameOf := func(id string) string {
		if p, ok := room.Players[id]; ok {
			return p.Name
		}
		return "Un jugador que se fue"
	}

	data := map[string]interface{}{
		"LoserName":    nameOf(room.LastResult.LoserID),
		"ChampionName": nameOf(room.LastResult.ChampionID),
		"RoomID":       room.ID,
		"MyID":         myPlayerID,
		"Result":       room.LastResult,
		"Players":      playersList,
		"IsHost":       isHost,
		"Config":       room.Config,
	}

	tmpl, err := template.New("results_screen").Funcs(funcMap).ParseFiles(
		"ui/html/partials/game/results.html",
		"ui/html/partials/common/leave.html",
	)
	if err != nil {
		fmt.Printf("ERROR ParseFiles Results: %v\n", err)
		return `<div id="content" hx-swap-oob="innerHTML"><div class="bg-red-900 p-4 text-white">Error interno cargando resultados</div></div>`
	}

	var out strings.Builder
	err = tmpl.ExecuteTemplate(&out, "results_screen", data)
	if err != nil {
		fmt.Printf("ERROR ExecuteTemplate Results: %v\n", err)
		return `<div id="content" hx-swap-oob="innerHTML"><div class="bg-red-900 p-4 text-white">Error renderizando resultados</div></div>`
	}

	return fmt.Sprintf(`<div id="content" hx-swap-oob="innerHTML">%s</div>`, out.String())
}

// generateLobbyHTML rellena la plantilla del lobby.
// El llamador debe tener tomado room.Mutex (al menos RLock).
func (h *WSHandler) generateLobbyHTML(room *game.Room, playerID string) string {
	files := []string{
		"ui/html/pages/lobby.html",
		"ui/html/partials/lobby/settings.html",
		"ui/html/partials/lobby/controls.html",
		"ui/html/partials/lobby/players.html",
		"ui/html/partials/common/leave.html",
	}

	tmpl, err := template.ParseFiles(files...)
	if err != nil {
		fmt.Printf("Error template lobby: %v\n", err)
		return `<div id="content" hx-swap-oob="innerHTML"><div class="text-red-500">Error interno cargando la sala</div></div>`
	}

	isHost := false
	if p, ok := room.Players[playerID]; ok {
		isHost = p.IsHost
	}

	data := map[string]interface{}{
		"RoomID":  room.ID,
		"Config":  room.Config,
		"IsHost":  isHost,
		"Players": room.PlayersBySeatLocked(),
	}

	var out strings.Builder
	err = tmpl.ExecuteTemplate(&out, "content", data)
	if err != nil {
		fmt.Printf("Error exec lobby: %v\n", err)
		return `<div id="content" hx-swap-oob="innerHTML"><div class="text-red-500">Error renderizando la sala</div></div>`
	}
	return fmt.Sprintf(`<div id="content" hx-swap-oob="innerHTML">%s</div>`, out.String())
}

// requestContext obtiene el jugador (cookie) y la sala (?roomID=) de una peticion.
// Si algo falla responde el error HTTP y devuelve ok=false.
func (h *WSHandler) requestContext(w http.ResponseWriter, r *http.Request) (room *game.Room, playerID string, ok bool) {
	playerID, ok = playerIDFromRequest(r)
	if !ok {
		http.Error(w, "No autorizado", http.StatusUnauthorized)
		return nil, "", false
	}

	room, err := h.Manager.GetRoom(r.URL.Query().Get("roomID"))
	if err != nil {
		http.Error(w, "Sala no encontrada", http.StatusNotFound)
		return nil, "", false
	}
	return room, playerID, true
}

func (h *WSHandler) HandleStartGame(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}

	if !room.IsHost(playerID) {
		http.Error(w, "Solo el host puede iniciar", http.StatusForbidden)
		return
	}

	// StartGame vuelve a validar el host con la sala bloqueada
	if err := room.StartGame(playerID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	h.broadcastGameState(room.ID)
	w.WriteHeader(http.StatusOK)
}

func (h *WSHandler) HandleBet(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "datos invalidos", http.StatusBadRequest)
		return
	}

	quantity := atoi(r.FormValue("quantity"))
	face := atoi(r.FormValue("face"))

	if err := room.PlaceBet(playerID, quantity, face); err != nil {
		writeInlineError(w, "#bet-error", err.Error())
		return
	}
	h.broadcastGameState(room.ID)
	w.WriteHeader(http.StatusOK)
}

func (h *WSHandler) HandleRestart(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}

	if !room.IsHost(playerID) {
		http.Error(w, "Solo el host puede reiniciar", http.StatusForbidden)
		return
	}
	room.Reset()
	h.broadcastGameState(room.ID)
	h.BroadcastPlayerList(room.ID)
	w.WriteHeader(http.StatusOK)
}

// writeInlineError responde 422 con el mensaje escapado e indica a HTMX que
// lo muestre dentro de target (ver el manejador htmx:beforeSwap en base.html).
func writeInlineError(w http.ResponseWriter, target, msg string) {
	w.Header().Set("HX-Retarget", target)
	w.Header().Set("HX-Reswap", "innerHTML")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	w.Write([]byte(template.HTMLEscapeString(msg)))
}

// simplificar pasar de string a int
func atoi(s string) int {
	i, _ := strconv.Atoi(s)
	return i
}

func (h *WSHandler) HandleLiar(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}

	if _, err := room.CallLiar(playerID); err != nil {
		writeInlineError(w, "#bet-error", err.Error())
		return
	}

	h.broadcastGameState(room.ID)
	w.WriteHeader(http.StatusOK)
}

func (h *WSHandler) HandleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Datos inválidos", http.StatusBadRequest)
		return
	}

	// Campos ausentes o invalidos llegan como 0 y UpdateConfig los ignora
	cfg := game.GameConfig{
		DicesAmount:     atoi(r.FormValue("dices_amount")),
		TurnDuration:    atoi(r.FormValue("turn_duration")),
		MaxPlayers:      atoi(r.FormValue("max_players")),
		MinBetIncrement: atoi(r.FormValue("min_bet_increment")),
		WildAces:        r.FormValue("wild_aces") == "on",
		LoseDice:        r.FormValue("lose_dice") == "on",
	}
	// "turn_duration" vacio no debe convertirse en "sin limite"
	if r.FormValue("turn_duration") == "" {
		cfg.TurnDuration = -1
	}

	if err := room.UpdateConfig(playerID, cfg); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, game.ErrNotHost) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}

	h.broadcastGameState(room.ID)
	w.WriteHeader(http.StatusOK)
}

func (h *WSHandler) HandleNextRound(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}

	if !room.IsHost(playerID) {
		http.Error(w, "Solo el host puede avanzar ronda", http.StatusForbidden)
		return
	}

	room.NextRound()
	h.broadcastGameState(room.ID)
	w.WriteHeader(http.StatusOK)
}

// HandleLeave saca al jugador de la sala en el momento y lo manda al inicio.
// Sus pestañas abiertas dejan de recibir la sala para que no muestren
// "ya no formas parte" mientras navegan al inicio.
func (h *WSHandler) HandleLeave(w http.ResponseWriter, r *http.Request) {
	room, playerID, ok := h.requestContext(w, r)
	if !ok {
		return
	}

	for _, s := range h.roomSessions(room.ID) {
		if s.MustGet(keyPlayerID).(string) == playerID {
			s.Set(keyRejected, true)
		}
	}
	room.Leave(playerID)
	fmt.Printf("Jugador %s salió de la sala %s\n", playerID, room.ID)
	h.broadcastGameState(room.ID)

	w.Header().Set("HX-Redirect", "/")
	w.WriteHeader(http.StatusOK)
}
