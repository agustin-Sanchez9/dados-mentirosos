package game

import (
	"errors"
	"math/rand/v2"
	"sync"
	"time"
)

const (
	roomCodeLength  = 5
	roomCodeCharset = "abcdefghijklmnopqrstuvwxyz0123456789"
)

// GameManager gestionara todas las salas activas del servidor
type GameManager struct {
	mutex sync.RWMutex
	rooms map[string]*Room
}

// NewGameManager inicializa un GameManager
func NewGameManager() *GameManager {
	return &GameManager{
		rooms: make(map[string]*Room),
	}
}

// CreateRoom crea una sala con un codigo que no esta en uso y la agrega al manager
func (gm *GameManager) CreateRoom(config GameConfig) *Room {
	gm.mutex.Lock()
	defer gm.mutex.Unlock()

	id := randomRoomCode()
	for {
		if _, taken := gm.rooms[id]; !taken {
			break
		}
		id = randomRoomCode()
	}

	newRoom := NewRoom(id, config)
	gm.rooms[id] = newRoom
	return newRoom
}

// randomRoomCode genera un codigo alfanumerico en minusculas
func randomRoomCode() string {
	b := make([]byte, roomCodeLength)
	for i := range b {
		b[i] = roomCodeCharset[rand.IntN(len(roomCodeCharset))]
	}
	return string(b)
}

// GetRoom busca una sala por ID
func (gm *GameManager) GetRoom(id string) (*Room, error) {
	gm.mutex.RLock()
	defer gm.mutex.RUnlock()

	room, exists := gm.rooms[id]
	if !exists {
		return nil, errors.New("sala no encontrada")
	}
	return room, nil
}

// RoomCount devuelve la cantidad de salas activas
func (gm *GameManager) RoomCount() int {
	gm.mutex.RLock()
	defer gm.mutex.RUnlock()
	return len(gm.rooms)
}

// RemoveIdleRooms borra las salas que llevan al menos ttl sin jugadores
// (todos se fueron, o nadie llego a entrar despues de crearla).
// Devuelve cuantas salas se borraron.
func (gm *GameManager) RemoveIdleRooms(ttl time.Duration) int {
	gm.mutex.Lock()
	defer gm.mutex.Unlock()

	removed := 0
	for id, room := range gm.rooms {
		if room.idleFor() >= ttl {
			room.close()
			delete(gm.rooms, id)
			removed++
		}
	}
	return removed
}

// StartCleanup revisa cada interval las salas y borra las que llevan ttl
// vacias. Devuelve una funcion para detener la limpieza.
func (gm *GameManager) StartCleanup(interval, ttl time.Duration) (stop func()) {
	ticker := time.NewTicker(interval)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ticker.C:
				gm.RemoveIdleRooms(ttl)
			case <-done:
				ticker.Stop()
				return
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}
