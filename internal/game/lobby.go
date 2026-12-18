package game

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
	"math/rand"
	"time"
)

var (
	ErrRoomFull = errors.New("la sala esta llena")
	ErrGameStarted = errors.New("el juego ya ha comenzado")
	ErrPlayerExist = errors.New("el jugador ya esta en la sala")
	ErrNotHost = errors.New("solo el host puede realizar esta accion")
)

// Limites de configuracion aceptados por el servidor
const (
	MinPlayers = 2
	MaxPlayersLimit = 7
	MinDices = 3
	MaxDices = 6
	MaxTurnDuration = 300
	MaxBetIncrement = 3
)


// NewRoom crea una instancia de una sala vacia
func NewRoom(id string, config GameConfig) *Room {
	source := rand.NewSource(time.Now().UnixNano())
	generator := rand.New(source)

	return &Room{
		ID: id,
		Config: config,
		Players: make(map[string]*Player),
		Status: "WAITING",
		rng: generator,
		emptySince: time.Now(), // nadie entro todavia
		pendingNames: make(map[string]string),
	}
}

// MaxNameLength es el largo maximo (en caracteres) del nombre de un jugador
const MaxNameLength = 20

// CleanName normaliza un nombre: quita espacios sobrantes, descarta
// caracteres de control y lo corta a MaxNameLength caracteres. Devuelve
// false si el nombre queda vacio o no es UTF-8 valido.
func CleanName(name string) (string, bool) {
	if !utf8.ValidString(name) {
		return "", false
	}
	name = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > MaxNameLength {
		name = strings.TrimSpace(string(runes[:MaxNameLength]))
	}
	return name, name != ""
}

// ReserveName guarda el nombre que eligio un jugador antes de entrar a la sala.
func (r *Room) ReserveName(playerID, name string) {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()
	r.pendingNames[playerID] = name
}

// PendingName devuelve el nombre reservado por un jugador que aun no entro.
func (r *Room) PendingName(playerID string) (string, bool) {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	name, ok := r.pendingNames[playerID]
	return name, ok
}

// Knows indica si el jugador ya esta en la sala o tiene un nombre reservado
// para entrar (es decir, puede abrir la sala sin pasar por el inicio).
func (r *Room) Knows(playerID string) bool {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	_, inRoom := r.Players[playerID]
	_, pending := r.pendingNames[playerID]
	return inRoom || pending
}

// Leave saca al jugador de la sala en el momento (sin periodo de gracia),
// por ejemplo cuando pulsa "Salir".
func (r *Room) Leave(playerID string) {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()
	delete(r.pendingNames, playerID)
	r.removePlayerLocked(playerID)
}

// idleFor devuelve cuanto tiempo lleva la sala sin jugadores (0 si tiene).
func (r *Room) idleFor() time.Duration {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	if len(r.Players) > 0 || r.emptySince.IsZero() {
		return 0
	}
	return time.Since(r.emptySince)
}

// close detiene los timers de la sala antes de descartarla.
func (r *Room) close() {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()
	r.stopTurnTimer()
	for _, p := range r.Players {
		if p.removeTimer != nil {
			p.removeTimer.Stop()
			p.removeTimer = nil
		}
	}
	r.OnUpdate = nil
}

// PlayersBySeatLocked devuelve los jugadores en orden de llegada (asiento).
// El llamador debe tener tomado r.Mutex.
func (r *Room) PlayersBySeatLocked() []*Player {
	players := make([]*Player, 0, len(r.Players))
	for _, p := range r.Players {
		players = append(players, p)
	}
	sort.Slice(players, func(i, j int) bool { return players[i].seat < players[j].seat })
	return players
}

// AddPlayer maneja que un jugador se una a la sala
func (r *Room) AddPlayer(p *Player) error {
	r.Mutex.Lock()
	defer r.Mutex.Unlock() // se ejecuta al salir de la funcion

	// Se chequea primero que el jugador no este en la sala: si ya esta
	// (por ejemplo, otra pestaña del mismo jugador) no es un error real.
	if _, exists := r.Players[p.ID]; exists {
		return ErrPlayerExist
	}

	// Se chequea que la partida no haya comenzado
	if r.Status != "WAITING" {
		return ErrGameStarted
	}

	// Se chequea que la sala no este llena
	if len(r.Players) >= r.Config.MaxPlayers {
		return ErrRoomFull
	}

	// El primero en unirse sera el admin y si la sala esta vacia es el primero
	if len(r.Players) == 0 {
		p.IsHost = true
	} else {
		p.IsHost = false
	}

	// Se inicializan los dados segun la configuracion de la sala
	p.Dice = make([]Dice, 0, r.Config.DicesAmount)
	p.Connected = true
	p.seat = r.nextSeat
	r.nextSeat++

	r.Players[p.ID] = p
	delete(r.pendingNames, p.ID) // ya entro: la reserva no hace falta
	r.emptySince = time.Time{}
	return nil
}

// IsHost indica si el jugador esta en la sala y es el host.
func (r *Room) IsHost(playerID string) bool {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()

	p, ok := r.Players[playerID]
	return ok && p.IsHost
}

// PlayerCount devuelve la cantidad de jugadores en la sala.
func (r *Room) PlayerCount() int {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	return len(r.Players)
}

// ConfigSnapshot devuelve una copia de la configuracion actual.
func (r *Room) ConfigSnapshot() GameConfig {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	return r.Config
}

// CanJoin indica si un jugador nuevo podria unirse ahora a la sala.
func (r *Room) CanJoin() error {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()

	if r.Status != "WAITING" {
		return ErrGameStarted
	}
	if len(r.Players) >= r.Config.MaxPlayers {
		return ErrRoomFull
	}
	return nil
}

// SetOnUpdateIfNil registra la funcion de actualizacion si aun no hay una.
func (r *Room) SetOnUpdateIfNil(fn UpdateCallback) {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()
	if r.OnUpdate == nil {
		r.OnUpdate = fn
	}
}

// UpdateConfig aplica una nueva configuracion pedida por el host.
// Los valores fuera de rango se ignoran y se mantiene el valor actual.
func (r *Room) UpdateConfig(playerID string, cfg GameConfig) error {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	p, ok := r.Players[playerID]
	if !ok || !p.IsHost {
		return ErrNotHost
	}
	if r.Status != "WAITING" {
		return ErrGameStarted
	}

	if cfg.DicesAmount >= MinDices && cfg.DicesAmount <= MaxDices {
		r.Config.DicesAmount = cfg.DicesAmount
	}
	if cfg.TurnDuration >= 0 && cfg.TurnDuration <= MaxTurnDuration {
		r.Config.TurnDuration = cfg.TurnDuration
	}
	if cfg.MinBetIncrement >= 1 && cfg.MinBetIncrement <= MaxBetIncrement {
		r.Config.MinBetIncrement = cfg.MinBetIncrement
	}
	// Nunca por debajo de los jugadores ya presentes en la sala
	if cfg.MaxPlayers >= MinPlayers && cfg.MaxPlayers <= MaxPlayersLimit && cfg.MaxPlayers >= len(r.Players) {
		r.Config.MaxPlayers = cfg.MaxPlayers
	}
	r.Config.WildAces = cfg.WildAces
	r.Config.LoseDice = cfg.LoseDice

	return nil
}

// CurrentStatus devuelve el estado de la sala ("WAITING", "PLAYING", "FINISHED").
func (r *Room) CurrentStatus() string {
	r.Mutex.RLock()
	defer r.Mutex.RUnlock()
	return r.Status
}

// Reconnect marca como conectado a un jugador que ya estaba en la sala
// (por ejemplo, tras recargar la pagina) y cancela su expulsion pendiente.
// Devuelve false si el jugador no esta en la sala.
func (r *Room) Reconnect(playerID string) bool {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	p, ok := r.Players[playerID]
	if !ok {
		return false
	}
	p.Connected = true
	p.disconnectGen++
	if p.removeTimer != nil {
		p.removeTimer.Stop()
		p.removeTimer = nil
	}
	return true
}

// MarkDisconnected deja al jugador en la sala durante grace. Si no se
// reconecta a tiempo se lo expulsa y se llama a onRemoved (fuera del lock).
func (r *Room) MarkDisconnected(playerID string, grace time.Duration, onRemoved func()) {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	p, ok := r.Players[playerID]
	if !ok {
		return
	}
	p.Connected = false
	p.disconnectGen++
	gen := p.disconnectGen
	if p.removeTimer != nil {
		p.removeTimer.Stop()
	}
	p.removeTimer = time.AfterFunc(grace, func() {
		if r.removeIfStillDisconnected(playerID, gen) && onRemoved != nil {
			onRemoved()
		}
	})
}

// removeIfStillDisconnected expulsa al jugador solo si no volvio desde
// la desconexion numero gen.
func (r *Room) removeIfStillDisconnected(playerID string, gen int) bool {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	p, ok := r.Players[playerID]
	if !ok || p.Connected || p.disconnectGen != gen {
		return false
	}
	r.removePlayerLocked(playerID)
	return true
}

// RemovePlayer maneja el eliminar a un jugador y reasigna el host si es necesario.
func (r *Room) RemovePlayer(playerID string) {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()
	r.removePlayerLocked(playerID)
}

// removePlayerLocked saca al jugador de la sala y, si hay una partida en
// curso, de la mesa. El llamador debe tener tomado r.Mutex.
func (r *Room) removePlayerLocked(playerID string) {
	player, exists := r.Players[playerID]
	if !exists {
		return
	}
	if player.removeTimer != nil {
		player.removeTimer.Stop()
		player.removeTimer = nil
	}

	// Si era su turno, el turno pasa al siguiente antes de sacarlo de la mesa
	if r.Status == "PLAYING" && r.State.CurrentPlayerID == playerID {
		r.nextTurn()
		r.resetTurnTimer()
	}

	wasHost := player.IsHost
	delete(r.Players, playerID)

	r.removeFromOrder(playerID)

	if len(r.Players) == 0 {
		r.emptySince = time.Now()
	}

	// Si se fue el host se elige otro: el conectado que llego primero
	if wasHost && len(r.Players) > 0 {
		var newHost *Player
		for _, p := range r.PlayersBySeatLocked() {
			if newHost == nil || (p.Connected && !newHost.Connected) {
				newHost = p
			}
		}
		newHost.IsHost = true
	}

	// Sin rivales suficientes la partida no puede seguir: se vuelve al lobby.
	// Con eliminados en la sala importa cuantos siguen en la mesa; si la
	// partida ya tiene campeon se deja ver el resultado.
	gameOver := r.Status == "FINISHED" && r.LastResult != nil && r.LastResult.GameOver
	if r.Status != "WAITING" && (len(r.Players) < MinPlayers || (!gameOver && len(r.PlayerOrder) < MinPlayers)) {
		r.Status = "WAITING"
		r.LastResult = nil
		r.State = RoundState{}
		r.PlayerOrder = nil
		r.stopTurnTimer()
	}
}

// StartGame cambia el Status de la partida y prepara la primera ronda
func (r *Room) StartGame(playerID string) error {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	p, exists := r.Players[playerID]
	if !exists || !p.IsHost {
		return errors.New("solo el host puede iniciar la partida")
	}

	if len(r.Players) < MinPlayers {
		return fmt.Errorf("se necesitan al menos %d jugadores para comenzar", MinPlayers)
	}

	// Se puede empezar desde el lobby o, al terminar una partida, desde resultados
	if r.Status == "PLAYING" {
		return ErrGameStarted
	}

	r.LastResult = nil
	r.PlayerOrder = make([]string, 0, len(r.Players))
	// La mesa sigue el orden de llegada
	for _, p := range r.PlayersBySeatLocked() {
		r.PlayerOrder = append(r.PlayerOrder, p.ID)
		p.DiceLeft = r.Config.DicesAmount
		p.Eliminated = false
	}
	r.Status = "PLAYING"
	r.State = RoundState{
		CurrentBetQuantity: 0,
		CurrentBetFace: 0,
		CurrentPlayerID: playerID, // por ahora el primero sera el host
	}
	r.rollAllDice()

	r.resetTurnTimer()

	return nil
}

// rollAllDice recorre los jugadores y les genera los dados
func (r *Room) rollAllDice() {
	for _, p := range r.Players {
		r.rollDice(p)
	}
}

// Reset devuelve la sala al estado de espera (Lobby)
func (r *Room) Reset() {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	r.Status = "WAITING"
	r.LastResult = nil
	
	// Limpiamos el estado de la ronda
	r.State = RoundState{} 
	
	// Limpiamos el orden (se calcula al iniciar de nuevo)
	r.PlayerOrder = nil

	r.stopTurnTimer() // que no quede el timer corriendo
}