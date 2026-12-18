package game

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrNotYourTurn  = errors.New("no es tu turno")
	ErrInvalidBet   = errors.New("apuesta inválida")
	ErrNoBetMade    = errors.New("no hay apuesta previa para llamar mentiroso")
)

// rollDice genera nuevos numeros para un jugador.
func (r *Room) rollDice(p *Player) {

	count := r.Config.DicesAmount
	if r.Config.LoseDice {
		count = p.DiceLeft // con perdida de dados cada uno tira los que le quedan
	}
	if count < 0 {
		count = 0
	}
	p.Dice = make([]Dice, count)
	
	for i := 0; i < count; i++ {
		p.Dice[i] = Dice(r.rng.Intn(6) + 1) // Intn(6) da 0 a 5, por eso el +1
	}
}

// PlaceBet maneja la logica de realizar apuestas
func (r *Room) PlaceBet(playerID string, quantity int, face int) error {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	if r.Status != "PLAYING" {
		return errors.New("la partida no está en curso")
	}

	if r.State.CurrentPlayerID != playerID {
		return ErrNotYourTurn
	}

	if err := r.validateBet(quantity, face); err != nil {
		return err
	}

	// Actualizar estado de la apuesta
	r.State.CurrentBetQuantity = quantity
	r.State.CurrentBetFace = face
	r.State.LastBetPlayerID = playerID
	
	r.nextTurn()
	r.resetTurnTimer()
	
	return nil
}

// validateBet comprueba que la apuesta sea valida:
//   - la cara debe estar entre 1 y 6;
//   - la cantidad no puede superar los dados que hay en la mesa;
//   - si ya hay apuesta, la cantidad debe subir al menos MinBetIncrement
//     (la cara se puede cambiar libremente).
func (r *Room) validateBet(qty int, face int) error {
	if face < 1 || face > 6 {
		return fmt.Errorf("%w: la cara debe estar entre 1 y 6", ErrInvalidBet)
	}
	if qty < 1 {
		return fmt.Errorf("%w: la cantidad debe ser al menos 1", ErrInvalidBet)
	}
	total := r.TotalDiceLocked()
	if qty > total {
		return fmt.Errorf("%w: solo hay %d dados en la mesa", ErrInvalidBet, total)
	}
	if r.State.CurrentBetQuantity > 0 {
		min := r.State.CurrentBetQuantity + r.Config.MinBetIncrement
		if qty < min {
			return fmt.Errorf("%w: la cantidad debe ser al menos %d", ErrInvalidBet, min)
		}
	}
	return nil
}

// TotalDiceLocked devuelve la cantidad de dados en la mesa en esta ronda.
// El llamador debe tener tomado r.Mutex.
func (r *Room) TotalDiceLocked() int {
	total := 0
	for _, p := range r.Players {
		total += len(p.Dice)
	}
	return total
}

// SuggestedBetLocked devuelve la apuesta valida mas baja posible y si existe
// alguna (si la cantidad minima supera los dados en la mesa, solo queda
// llamar mentiroso). El llamador debe tener tomado r.Mutex.
func (r *Room) SuggestedBetLocked() (qty int, face int, ok bool) {
	if r.State.CurrentBetQuantity == 0 {
		return 1, 2, r.TotalDiceLocked() >= 1
	}
	qty = r.State.CurrentBetQuantity + r.Config.MinBetIncrement
	face = r.State.CurrentBetFace
	return qty, face, qty <= r.TotalDiceLocked()
}

// CallLiar termina el juego inmediatamente y retorna el resultado.
func (r *Room) CallLiar(accuserPlayerID string) (*GameResult, error) {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()
	return r.callLiarLocked(accuserPlayerID)
}

// callLiarLocked resuelve la acusacion. El llamador debe tener tomado r.Mutex.
func (r *Room) callLiarLocked(accuserPlayerID string) (*GameResult, error) {
	if r.Status != "PLAYING" {
		return nil, errors.New("la partida no está en curso")
	}
	if r.State.CurrentPlayerID != accuserPlayerID {
		return nil, ErrNotYourTurn
	}
	if r.State.CurrentBetQuantity == 0 {
		return nil, ErrNoBetMade
	}

	r.stopTurnTimer() // el jeugo termina asi que paramos el timer

	// Calcular la realidad
	targetFace := r.State.CurrentBetFace
	realCount := 0
	for _, p := range r.Players {
		for _, d := range p.Dice {
			if int(d) == targetFace {
				realCount++
			} else if r.Config.WildAces && int(d) == 1 && targetFace != 1 {
				realCount++
			}
		}
	}

	// Determinar ganador y perdedor
	betQty := r.State.CurrentBetQuantity
	blufferID := r.State.LastBetPlayerID
	
	isLiar := realCount < betQty 

	var winner, loser string

	if isLiar {
		// El acusado (Bluffer) pierde. El acusador gana.
		loser = blufferID
		winner = accuserPlayerID
	} else {
		// El acusado se salva. El acusador pierde.
		loser = accuserPlayerID
		winner = blufferID
	}

	// 3. Finalizar el juego
	r.Status = "FINISHED"

	result := &GameResult{
		AccuserID:   accuserPlayerID,
		BlufferID:   blufferID,
		BetQuantity: betQty,
		BetFace:     targetFace,
		RealCount:   realCount,
		IsLiar:      isLiar,
		WinnerID:    winner,
		LoserID:     loser,
	}

	// Por defecto abre la siguiente ronda el perdedor
	result.NextStarterID = loser

	if r.Config.LoseDice {
		r.applyDiceLoss(result)
	}

	r.LastResult = result

	return result, nil
}

// applyDiceLoss le quita un dado al perdedor, lo elimina si se quedo sin
// dados y detecta si la partida termino. El llamador debe tener tomado r.Mutex.
func (r *Room) applyDiceLoss(result *GameResult) {
	lp, ok := r.Players[result.LoserID]
	if !ok {
		// El perdedor ya no esta en la sala (se desconecto): nadie pierde dado
		result.NextStarterID = ""
		return
	}

	lp.DiceLeft--
	if lp.DiceLeft < 0 {
		lp.DiceLeft = 0
	}
	result.DiceLost = true
	result.LoserDiceLeft = lp.DiceLeft

	if lp.DiceLeft == 0 {
		lp.Eliminated = true
		result.Eliminated = true
		// Abre la siguiente ronda quien estaba sentado despues del eliminado
		result.NextStarterID = r.playerAfter(lp.ID)
		r.removeFromOrder(lp.ID)
	}

	if len(r.PlayerOrder) == 1 {
		result.GameOver = true
		result.ChampionID = r.PlayerOrder[0]
	}
}

// playerAfter devuelve el jugador sentado despues de playerID en la mesa.
func (r *Room) playerAfter(playerID string) string {
	if len(r.PlayerOrder) == 0 {
		return ""
	}
	for i, id := range r.PlayerOrder {
		if id == playerID {
			return r.PlayerOrder[(i+1)%len(r.PlayerOrder)]
		}
	}
	return r.PlayerOrder[0]
}

// removeFromOrder saca a un jugador de la mesa (deja de tener turnos).
func (r *Room) removeFromOrder(playerID string) {
	for i, id := range r.PlayerOrder {
		if id == playerID {
			r.PlayerOrder = append(r.PlayerOrder[:i], r.PlayerOrder[i+1:]...)
			return
		}
	}
}

// inOrder indica si el jugador sigue sentado en la mesa.
func (r *Room) inOrder(playerID string) bool {
	for _, id := range r.PlayerOrder {
		if id == playerID {
			return true
		}
	}
	return false
}

// nextTurn pasa al siguiente en la lista de forma circular
func (r *Room) nextTurn() {
	if len(r.PlayerOrder) == 0 {
		return // evitar el panic "dividir por cero", manejar error despues?
	}

	currentIdx := -1
	for i, id := range r.PlayerOrder {
		if id == r.State.CurrentPlayerID {
			currentIdx = i
			break
		}
	}

	// si no encuentra al actual que empiece del principio, para no usar el -1
	if currentIdx == -1 {
		r.State.CurrentPlayerID = r.PlayerOrder[0]
		return
	}

	nextIdx := (currentIdx + 1) % len(r.PlayerOrder)
	r.State.CurrentPlayerID = r.PlayerOrder[nextIdx]
}

// resetTurnTimer inicia el timer para el jugador actual
func (r *Room) resetTurnTimer() {
	r.stopTurnTimer() // detener el timer si existe

	if r.Config.TurnDuration <= 0 { // duracion 0 representa infinito
		return
	}

	duration := time.Duration(r.Config.TurnDuration) * time.Second
	r.TurnDeadline = time.Now().Add(duration)

	r.TurnTimer = time.AfterFunc(duration, func() {
		r.handleTimeout()
	})
}

// stopTurnTimer detiene el reloj
func (r *Room) stopTurnTimer() {
	if r.TurnTimer != nil {
		r.TurnTimer.Stop()
		r.TurnTimer = nil
	}
	r.TurnDeadline = time.Time{} // resetear fecha
}

// handleTimeout se ejecuta cuando se termina el tiempo
func (r *Room) handleTimeout() {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	if r.Status != "PLAYING" {
		return
	}

	currentPlayer := r.State.CurrentPlayerID

	// Se juega la apuesta valida mas baja. Si ya no hay ninguna posible
	// (la apuesta actual cubre todos los dados), se llama mentiroso.
	quantity, face, ok := r.SuggestedBetLocked()
	if !ok {
		if _, err := r.callLiarLocked(currentPlayer); err == nil && r.OnUpdate != nil {
			go r.OnUpdate(r.ID)
		}
		return
	}

	r.State.CurrentBetFace = face
	r.State.CurrentBetQuantity = quantity
	r.State.LastBetPlayerID = currentPlayer

	r.nextTurn()
	r.resetTurnTimer()

	if r.OnUpdate != nil {
		go r.OnUpdate(r.ID) // goroutine aparte para no bloquear el mutex
	}
}

// NextRound inicia una nueva ronda donde el perdedor anterior es quien inicia
func (r *Room) NextRound() {
	r.Mutex.Lock()
	defer r.Mutex.Unlock()

	// Solo se avanza desde la pantalla de resultados (la sala pudo volver
	// al lobby si se fueron jugadores)
	if r.Status != "FINISHED" {
		return
	}
	// Si la partida termino hay que empezar una nueva (StartGame)
	if r.LastResult != nil && r.LastResult.GameOver {
		return
	}

	startPlayerID := ""
	if r.LastResult != nil {
		startPlayerID = r.LastResult.NextStarterID
	}

	// Si quien debia empezar ya no esta en la mesa (se desconecto) empieza otro
	if !r.inOrder(startPlayerID) {
		startPlayerID = ""
	}

	if startPlayerID == "" && len(r.PlayerOrder) > 0 {
		startPlayerID = r.PlayerOrder[0]
	}

	r.LastResult = nil // limpiamos estado de la ronda
	r.Status = "PLAYING" // asegurar que no se pierda el estado jugando

	r.State = RoundState{
		CurrentBetQuantity: 0,
		CurrentBetFace: 0,
		CurrentPlayerID: startPlayerID, // asignamos al perdedor como quien arranca
	}

	r.rollAllDice() // volver a tirar los dados
	r.resetTurnTimer() // resetear reloj
}