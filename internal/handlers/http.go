package handlers

import (
	"dados-mentirosos/internal/game"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type GameHandler struct {
	Manager   *game.GameManager
}

func NewGameHandler(manager *game.GameManager) *GameHandler {
	return &GameHandler{
		Manager:   manager,
	}
}

// Home sirve la pantalla principal
func (h *GameHandler) Home(w http.ResponseWriter, r *http.Request) {
	h.render(w, "home.html", nil)
}

// playerIDFromRequest lee el ID del jugador desde la cookie. La cookie solo
// guarda el ID; el nombre vive en el servidor. Las cookies viejas con formato
// "ID:Nombre" se siguen aceptando (se usa solo el ID).
func playerIDFromRequest(r *http.Request) (string, bool) {
	cookie, err := r.Cookie("player_id")
	if err != nil {
		return "", false
	}
	playerID, _, _ := strings.Cut(cookie.Value, ":")
	if _, err := uuid.Parse(playerID); err != nil {
		return "", false
	}
	return playerID, true
}

// setPlayerCookie identifica al navegador con un ID de jugador nuevo
func setPlayerCookie(w http.ResponseWriter, playerID string) {
	http.SetCookie(w, &http.Cookie{
		Name:     "player_id",
		Value:    playerID,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// render carga el layout, la pagina solicitada Y los partials necesarios explicitamente
func (h *GameHandler) render(w http.ResponseWriter, page string, data any) {
	files := []string{
		"ui/html/base.html",       // El esqueleto
		"ui/html/pages/" + page,   // La pagina (home.html o lobby.html)
	}

	if page == "lobby.html" {
		files = append(files, "ui/html/partials/lobby/settings.html")
		files = append(files, "ui/html/partials/lobby/controls.html")
		files = append(files, "ui/html/partials/lobby/players.html")
		files = append(files, "ui/html/partials/common/leave.html")
	}

	tmpl := template.New("base")
	
	// Funciones auxiliares
	tmpl.Funcs(template.FuncMap{
		"toInt": func(i any) int { return 0 }, 
	})

	// Parsear la lista exacta de archivos
	var err error
	tmpl, err = tmpl.ParseFiles(files...)
	if err != nil {
		// Logueamos el error en la terminal para que sepas que archivo falta
		fmt.Println("❌ Error ParseFiles:", err) 
		http.Error(w, "Error cargando archivos: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Ejecutar
	err = tmpl.ExecuteTemplate(w, "base", data)
	if err != nil {
		fmt.Println("❌ Error ExecuteTemplate:", err)
		http.Error(w, "Error renderizando: "+err.Error(), http.StatusInternalServerError)
	}
}

// CreateRoom procesa el formulario y redirige
func (h *GameHandler) CreateRoom(w http.ResponseWriter, r *http.Request) {
	// Se leen datos del formulario
	r.ParseForm()
	playerName, ok := game.CleanName(r.FormValue("player_name"))
	if !ok {
		http.Redirect(w, r, "/?error=name", http.StatusSeeOther)
		return
	}

	// Por ahora usamos la default para probar el flujo
	config := game.GameConfig{
		MaxPlayers: 7,
		DicesAmount: 5,
		MinBetIncrement: 1,
		WildAces: false,
	}

	// Se crea la sala en memoria con un codigo que no este en uso
	room := h.Manager.CreateRoom(config)
	roomID := room.ID

	// El nombre se guarda en el servidor; la cookie solo lleva el ID
	playerID := uuid.New().String()
	room.ReserveName(playerID, playerName)
	setPlayerCookie(w, playerID)

	// Se redirige a la sala
	http.Redirect(w, r, "/room/"+roomID, http.StatusSeeOther)
}

// Room sirve la pantalla de espera
func (h *GameHandler) Room(w http.ResponseWriter, r *http.Request) {
	roomID := chi.URLParam(r, "roomID")

	room, err := h.Manager.GetRoom(roomID)
	if err != nil {
		http.Redirect(w, r, "/?error=notfound", http.StatusSeeOther)
		return
	}

	// Quien abre el enlace sin estar en la sala (ni haberse unido desde el
	// inicio) vuelve al inicio con el motivo y el codigo ya escrito.
	playerID, ok := playerIDFromRequest(r)
	if !ok || !room.Knows(playerID) {
		reason := "join"
		switch room.CanJoin() {
		case game.ErrRoomFull:
			reason = "full"
		case game.ErrGameStarted:
			reason = "started"
		}
		http.Redirect(w, r, "/?error="+reason+"&room="+url.QueryEscape(room.ID), http.StatusSeeOther)
		return
	}

	// Caso especial: Si la sala esta vacia, el primero que entra sera el host
	isHost := room.IsHost(playerID) || room.PlayerCount() == 0
	data := map[string]interface{}{
		"RoomID": room.ID,
		"Config": room.ConfigSnapshot(),
		"IsHost": isHost,
	}
	h.render(w, "lobby.html", data)
}

// JoinRoom procesa la solicitud de unirse a una sala existente
func (h *GameHandler) JoinRoom(w http.ResponseWriter, r *http.Request) {
	// Parsear datos
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "Error en formulario", http.StatusBadRequest)
		return
	}

	playerName, ok := game.CleanName(r.FormValue("player_name"))
	if !ok {
		http.Redirect(w, r, "/?error=name", http.StatusSeeOther)
		return
	}
	roomID := strings.ToLower(strings.TrimSpace(r.FormValue("room_id")))

	// Validar que la sala exista Y que se pueda entrar
	room, err := h.Manager.GetRoom(roomID)
	if err != nil {
		// Si no existe volvemos al home con error
		http.Redirect(w, r, "/?error=notfound", http.StatusSeeOther)
		return
	}

	// Validar que la sala no este llena y que la partida no haya empezado
	switch room.CanJoin() {
	case game.ErrRoomFull:
		http.Redirect(w, r, "/?error=full", http.StatusSeeOther)
		return
	case game.ErrGameStarted:
		http.Redirect(w, r, "/?error=started", http.StatusSeeOther)
		return
	}

	// El nombre se guarda en el servidor; la cookie solo lleva el ID
	playerID := uuid.New().String()
	room.ReserveName(playerID, playerName)
	setPlayerCookie(w, playerID)

	// Redirigir al Lobby
	http.Redirect(w, r, "/room/"+roomID, http.StatusSeeOther)
}