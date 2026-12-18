package main

import (
	"dados-mentirosos/internal/game"
	"dados-mentirosos/internal/handlers"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	// Se inicializan Dependencias
	gm := game.NewGameManager()
	// Cada 30s se borran las salas que llevan 2 minutos sin jugadores
	stopCleanup := gm.StartCleanup(30*time.Second, 2*time.Minute)
	defer stopCleanup()

	// Se configura el router con todas las rutas
	r := handlers.NewRouter(gm, middleware.Logger)

	port := os.Getenv("PORT")
	if port == ""{
		port = "3000"
	}

	// Iniciar Servidor
	fmt.Println("Servidor corriendo en http://localhost:3000")
	http.ListenAndServe(":"+port, r)
}