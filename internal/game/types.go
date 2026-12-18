package game

import (
	"math/rand"
	"sync"
	"time"
)

// Representara un dado (1-6)
type Dice int

// Representacion de un jugador
type Player struct {
	ID string
	Name string
	Dice []Dice
	IsHost bool
	Connected bool // false mientras corre el periodo de gracia tras desconectarse
	DiceLeft int // dados que le quedan en la partida (solo cuenta con LoseDice)
	Eliminated bool // se quedo sin dados: sigue en la sala como espectador

	seat int // orden de llegada: define el orden en pantalla y en la mesa
	removeTimer *time.Timer // expulsa al jugador si no vuelve a tiempo
	disconnectGen int // invalida timers viejos si se desconecta/reconecta varias veces
}

// Configuraciones de la sala
type GameConfig struct {
	DicesAmount int
	MaxPlayers int
	TurnDuration int
	MinBetIncrement int
	WildAces bool
	LoseDice bool // el perdedor de cada ronda pierde un dado; sin dados queda eliminado
}

// Estado actual de la ronda
type RoundState struct {
	CurrentPlayerID string // de quien es el turno
	LastBetPlayerID string // ultimo turno
	CurrentBetQuantity int // cantidad de la apuesta
	CurrentBetFace int // cada de la apuesta
}

type UpdateCallback func(roomID string)

// estructura de la sala
type Room struct {
	ID string
	Mutex sync.RWMutex
	Players map[string]*Player // lista de jugadores
	PlayerOrder []string // lista para saber el orden de la mesa
	Config GameConfig
	State RoundState
	Status string // "WAITING", "PLAYING", "FINISHED"
	rng *rand.Rand
	LastResult *GameResult
	TurnTimer *time.Timer // reloj interno
	TurnDeadline time.Time // hora exacta
	OnUpdate UpdateCallback // funcion para actualizar pantallas

	nextSeat int // asiento que recibira el proximo jugador
	emptySince time.Time // desde cuando la sala no tiene jugadores (cero si tiene)

	// nombres elegidos en el formulario de inicio, por ID de jugador, a la
	// espera de que el jugador abra el websocket y entre a la sala
	pendingNames map[string]string
}

// GameResult contiene los datos finales para mostrar en la pantalla de resultados
type GameResult struct {
	AccuserID    string // El que dijo "Mentiroso"
	BlufferID    string // El que hizo la apuesta (el acusado)
	BetQuantity  int
	BetFace      int
	RealCount    int
	IsLiar       bool   // True = Bluffer pierde, False = Accuser pierde
	WinnerID     string
	LoserID      string

	// Solo con LoseDice activado
	DiceLost      bool   // el perdedor perdio un dado
	LoserDiceLeft int    // dados que le quedan al perdedor
	Eliminated    bool   // el perdedor se quedo sin dados
	GameOver      bool   // queda un solo jugador con dados
	ChampionID    string // ganador de la partida si GameOver

	NextStarterID string // quien abre la siguiente ronda
}