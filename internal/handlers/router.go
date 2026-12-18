package handlers

import (
	"dados-mentirosos/internal/game"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/olahol/melody"
)

// NewRouter arma todas las rutas HTTP y WebSocket del juego. Los middlewares
// extra (por ejemplo, el logger) se aplican antes que las rutas.
func NewRouter(gm *game.GameManager, middlewares ...func(http.Handler) http.Handler) http.Handler {
	gameHandler := NewGameHandler(gm)
	wsHandler := NewWSHandler(melody.New(), gm, gameHandler)

	r := chi.NewRouter()
	r.Use(middlewares...)
	r.Use(middleware.Recoverer)

	// Rutas HTTP
	r.Get("/", gameHandler.Home)
	r.Post("/create-room", gameHandler.CreateRoom)
	r.Post("/join-room", gameHandler.JoinRoom)
	r.Get("/room/{roomID}", gameHandler.Room)
	r.Post("/game/start", wsHandler.HandleStartGame)
	r.Post("/game/bet", wsHandler.HandleBet)
	r.Post("/game/liar", wsHandler.HandleLiar)
	r.Post("/game/restart", wsHandler.HandleRestart)
	r.Post("/game/config", wsHandler.HandleUpdateConfig)
	r.Post("/game/next-round", wsHandler.HandleNextRound)
	r.Post("/game/leave", wsHandler.HandleLeave)

	// Rutas WS
	r.Get("/ws/{roomID}", wsHandler.HandleRequest)

	return r
}
