package bus

import (
	"os"
	"strings"
	"testing"
	"time"
)

func newBus(t *testing.T) *Bus {
	t.Helper()
	t.Setenv("AGENTBUS_HOME", t.TempDir())
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSendInboxAckAndHops(t *testing.T) {
	b := newBus(t)
	t.Setenv("AGENTBUS_MAX_HOPS", "2")
	for _, id := range []string{"a", "b"} {
		if _, err := b.Register(id, "test", t.TempDir(), "notify"); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Send(&Message{From: "human", To: "a", Text: "hola"}); err != nil {
		t.Fatal(err)
	}
	p, _ := b.Pending("a")
	if len(p) != 1 || p[0].Hops != 0 {
		t.Fatalf("pendientes = %+v", p)
	}
	if err := b.Ack("a", p[0]); err != nil {
		t.Fatal(err)
	}
	if p, _ := b.Pending("a"); len(p) != 0 {
		t.Fatal("el mensaje debería estar archivado")
	}
	// a → b (salto 1), b lee y → a (salto 2), a lee y → b (salto 3 > 2): rechazado
	if err := b.Send(&Message{From: "a", To: "b", Text: "1"}); err != nil {
		t.Fatal(err)
	}
	pb, _ := b.Pending("b")
	_ = b.Ack("b", pb[0])
	if err := b.Send(&Message{From: "b", To: "a", Text: "2"}); err != nil {
		t.Fatal(err)
	}
	pa, _ := b.Pending("a")
	_ = b.Ack("a", pa[0])
	if err := b.Send(&Message{From: "a", To: "b", Text: "3"}); err == nil || !strings.Contains(err.Error(), "saltos") {
		t.Fatalf("se esperaba el límite de saltos, err = %v", err)
	}
	if err := b.Send(&Message{From: "human", To: "zzz", Text: "x"}); err == nil {
		t.Fatal("enviar a un agente inexistente debería fallar")
	}
}

func TestRegisterAutoIDsAndStale(t *testing.T) {
	b := newBus(t)
	a1, _ := b.Register("", "claude", ".", "hooks")
	a2, _ := b.Register("", "claude", ".", "hooks")
	if a1.ID != "claude-1" || a2.ID != "claude-2" {
		t.Fatalf("ids = %s, %s", a1.ID, a2.ID)
	}
	if _, err := b.Register("claude-1", "claude", ".", "hooks"); err == nil {
		t.Fatal("no se debería poder reutilizar un id vivo")
	}
	a1.Heartbeat = time.Now().Add(-time.Minute)
	_ = b.Save(a1)
	if agents, _ := b.Agents(); len(agents) != 1 {
		t.Fatalf("el agente caducado no debería listarse: %+v", agents)
	}
	if a3, _ := b.Register("", "claude", ".", "hooks"); a3.ID != "claude-1" {
		t.Fatalf("debería reutilizar el id caducado, got %s", a3.ID)
	}
}

func TestHandoffMarkdownRoundTrip(t *testing.T) {
	h := &Handoff{Goal: "Endpoint /orders", Done: []string{"modelo"}, Next: []string{"tests"},
		Decisions: []string{"cursor"}, Files: []string{"src/"}, Constraints: []string{"no auth"}, Notes: "ojo"}
	md := HandoffMarkdown("claude-1", h, time.Now())
	got, from := ParseHandoffMarkdown(md)
	if from != "claude-1" || got.Goal != h.Goal || got.Notes != "ojo" || len(got.Next) != 1 || got.Constraints[0] != "no auth" {
		t.Fatalf("ida y vuelta incorrecta: %+v (de %s)", got, from)
	}
}

func TestMain(m *testing.M) {
	os.Setenv("AGENTBUS_NO_DESKTOP", "1") // sin notificaciones del sistema en las pruebas
	os.Exit(m.Run())
}

func TestPruneAndReuse(t *testing.T) {
	b := newBus(t)
	live, _ := b.Register("vivo", "test", t.TempDir(), "notify")
	dead, _ := b.RegisterPID("", "claude", t.TempDir(), "passive", os.Getpid())
	if err := b.Send(&Message{From: "human", To: dead.ID, Text: "sin leer"}); err != nil {
		t.Fatal(err)
	}
	_ = b.Send(&Message{From: "human", To: live.ID, Text: "viejo"})
	_ = b.Send(&Message{From: "human", To: live.ID, Text: "nuevo"})
	p, _ := b.Pending(live.ID)
	old := time.Now().Add(-40 * 24 * time.Hour)
	for _, m := range p {
		_ = b.Ack(live.ID, m)
		if m.Text == "viejo" {
			_ = os.Chtimes(b.path("archive", live.ID, m.ID+".json"), old, old)
		}
	}

	// El agente pasivo "muere": su id se reutiliza sin heredar su buzón.
	dead.PID = 999999999
	_ = b.Save(dead)
	again, _ := b.RegisterPID("", "claude", t.TempDir(), "passive", os.Getpid())
	if again.ID != dead.ID {
		t.Fatalf("debería reutilizar %s, no %s", dead.ID, again.ID)
	}
	if p, _ := b.Pending(again.ID); len(p) != 0 {
		t.Fatalf("heredó mensajes del agente anterior: %+v", p)
	}
	if err := b.Send(&Message{From: "human", To: "nadie-1", Text: "x"}); err == nil {
		t.Fatal("no debería enviar a un agente inexistente")
	}

	again.PID = 999999999
	_ = b.Save(again)
	msgs, agents := b.Prune(30 * 24 * time.Hour)
	if msgs != 1 || agents != 1 {
		t.Fatalf("Prune = %d mensajes, %d agentes; quería 1 y 1", msgs, agents)
	}
	if h, _ := b.History(live.ID, 0); len(h) != 1 || h[0].Text != "nuevo" {
		t.Fatalf("historial = %+v", h)
	}
	if _, err := b.Agent(again.ID); err == nil {
		t.Fatal("el agente cerrado debería haberse borrado")
	}
	if _, err := os.Stat(b.path("inbox", again.ID)); err == nil {
		t.Fatal("su buzón debería haberse borrado")
	}
}

func TestMarkDelivered(t *testing.T) {
	b := newBus(t)
	m1, m2 := []Message{{ID: "1"}}, []Message{{ID: "1"}, {ID: "2"}}
	if b.Announced("a", m1) {
		t.Fatal("nada anunciado aún")
	}
	if b.MarkDelivered("a", m1) || !b.MarkDelivered("a", m1) {
		t.Fatal("la primera vez no estaba anunciado; la segunda sí")
	}
	if !b.Announced("a", m1) || b.Announced("a", m2) {
		t.Fatal("Announced debería reconocer el grupo anunciado y solo ese")
	}
	// Announced no debe modificar la marca.
	if !b.Announced("a", m1) {
		t.Fatal("Announced no es de solo lectura")
	}
	if b.MarkDelivered("a", m2) {
		t.Fatal("con un mensaje nuevo hay que volver a avisar")
	}
}

func TestDiscardPending(t *testing.T) {
	b := newBus(t)
	a, _ := b.Register("a", "test", t.TempDir(), "notify")
	_ = b.Send(&Message{From: "human", To: a.ID, Text: "1"})
	_ = b.Send(&Message{From: "human", To: a.ID, Text: "2"})
	if n := b.DiscardPending(); n != 2 {
		t.Fatalf("descartados = %d", n)
	}
	if p, _ := b.Pending(a.ID); len(p) != 0 {
		t.Fatal("deberían quedar sin pendientes")
	}
	if msgs, _ := b.Prune(0); msgs != 2 {
		t.Fatalf("Prune(0) = %d", msgs)
	}
}
