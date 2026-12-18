package game

import (
	"strings"
	"testing"
	"time"
)

func TestCreateRoomUniqueCodes(t *testing.T) {
	gm := NewGameManager()
	seen := make(map[string]bool)
	for i := 0; i < 5000; i++ {
		id := gm.CreateRoom(testConfig()).ID
		if len(id) != roomCodeLength || strings.Trim(id, roomCodeCharset) != "" {
			t.Fatalf("codigo con formato invalido: %q", id)
		}
		if seen[id] {
			t.Fatalf("codigo repetido: %q", id)
		}
		seen[id] = true
	}
	if gm.RoomCount() != 5000 {
		t.Fatalf("salas = %d", gm.RoomCount())
	}
	if _, err := gm.GetRoom("noexiste"); err == nil {
		t.Error("GetRoom encontro una sala inexistente")
	}
}

func TestRemoveIdleRooms(t *testing.T) {
	gm := NewGameManager()
	cfg := testConfig()
	cfg.TurnDuration = 60

	never := gm.CreateRoom(cfg) // nadie llego a entrar
	busy := gm.CreateRoom(cfg)  // con jugadores
	busy.AddPlayer(&Player{ID: "a", Name: "a"})
	emptied := gm.CreateRoom(cfg) // se vacia con la partida en curso
	emptied.AddPlayer(&Player{ID: "x", Name: "x"})
	emptied.AddPlayer(&Player{ID: "y", Name: "y"})
	emptied.StartGame("x")
	emptied.MarkDisconnected("x", time.Hour, nil) // timer de expulsion pendiente

	if n := gm.RemoveIdleRooms(time.Hour); n != 0 {
		t.Fatalf("borro %d salas recien creadas", n)
	}

	emptied.RemovePlayer("y")
	emptied.RemovePlayer("x")
	time.Sleep(30 * time.Millisecond)
	if n := gm.RemoveIdleRooms(20 * time.Millisecond); n != 2 {
		t.Fatalf("borro %d salas, esperaba 2", n)
	}
	for _, room := range []*Room{never, emptied} {
		if _, err := gm.GetRoom(room.ID); err == nil {
			t.Errorf("la sala %s sigue registrada", room.ID)
		}
	}
	if _, err := gm.GetRoom(busy.ID); err != nil {
		t.Error("se borro una sala con jugadores")
	}
	if emptied.TurnTimer != nil {
		t.Error("la sala borrada dejo su temporizador de turno corriendo")
	}
}

func TestRoomBecomesIdleOnlyWhenEmpty(t *testing.T) {
	r := newTestRoom(t, testConfig(), "a")
	if r.idleFor() != 0 {
		t.Fatal("una sala con jugadores no esta inactiva")
	}
	r.RemovePlayer("a")
	time.Sleep(10 * time.Millisecond)
	if r.idleFor() <= 0 {
		t.Fatal("la sala vacia no cuenta tiempo de inactividad")
	}
	r.AddPlayer(&Player{ID: "b", Name: "b"})
	if r.idleFor() != 0 {
		t.Fatal("al volver a entrar alguien sigue contando como inactiva")
	}
}

func TestStartCleanup(t *testing.T) {
	gm := NewGameManager()
	room := gm.CreateRoom(testConfig())
	stop := gm.StartCleanup(10*time.Millisecond, 20*time.Millisecond)
	defer stop()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := gm.GetRoom(room.ID); err != nil {
			stop()
			stop() // detenerla dos veces no debe fallar
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("la limpieza automatica no borro la sala vacia")
}
