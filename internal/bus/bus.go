// Package bus implementa el bus local de agentbus sobre el sistema de archivos.
//
// No hay daemon: cada agente tiene un buzón (un directorio) y los mensajes son
// archivos JSON escritos de forma atómica (archivo temporal + rename). Esto
// funciona igual en Linux, macOS y Windows, sin puertos ni sockets.
//
// Estructura de AGENTBUS_HOME (por defecto ~/.agentbus):
//
//	agents/<id>.json        registro del agente (latido cada 2 s)
//	state/<id>.json         estado reportado por hooks: idle | busy | waiting
//	hops/<id>               saltos acumulados en la cadena agente→agente
//	inbox/<id>/<msg>.json   mensajes pendientes
//	archive/<id>/<msg>.json mensajes ya leídos
package bus

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agentbus/internal/paths"
	"agentbus/internal/proc"
)

// StaleAfter: un agente sin latido durante este tiempo se considera desconectado.
const StaleAfter = 10 * time.Second

// DefaultMaxHops limita cadenas agente→agente para evitar bucles infinitos.
const DefaultMaxHops = 8

type Agent struct {
	ID        string    `json:"id"`
	Client    string    `json:"client"`
	Cwd       string    `json:"cwd"`
	PID       int       `json:"pid"`        // proceso de `agentbus run`, o del cliente si es pasivo
	ClientPID int       `json:"client_pid"` // proceso del cliente de IA
	Delivery  string    `json:"delivery"`   // hooks | heuristic | notify | passive
	Session   string    `json:"session,omitempty"`
	StartedAt time.Time `json:"started_at"`
	Heartbeat time.Time `json:"heartbeat"`
}

// Alive: los agentes envueltos mandan latidos; los pasivos (registrados por
// hooks, sin `agentbus run`) siguen vivos mientras viva el proceso del cliente.
func (a Agent) Alive() bool {
	if a.Delivery == "passive" {
		return proc.Alive(a.PID)
	}
	return time.Since(a.Heartbeat) < StaleAfter
}

type GitInfo struct {
	Repo   string `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
}

// Handoff es el paquete de contexto que se pasa entre agentes.
type Handoff struct {
	Goal        string   `json:"goal"`
	Done        []string `json:"done,omitempty"`
	Next        []string `json:"next,omitempty"`
	Decisions   []string `json:"decisions,omitempty"`
	Files       []string `json:"files,omitempty"`
	Constraints []string `json:"constraints,omitempty"`
	Notes       string   `json:"notes,omitempty"`
	Git         *GitInfo `json:"git,omitempty"`
}

type Message struct {
	ID        string    `json:"id"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Kind      string    `json:"kind"` // "message" | "handoff"
	Text      string    `json:"text,omitempty"`
	Handoff   *Handoff  `json:"handoff,omitempty"`
	Hops      int       `json:"hops"`
	Cwd       string    `json:"cwd,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Bus struct{ Home string }

// Open abre (y crea si hace falta) el bus en AGENTBUS_HOME o ~/.agentbus.
func Open() (*Bus, error) {
	home := paths.Home()
	for _, d := range []string{"agents", "state", "hops", "inbox", "archive"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			return nil, err
		}
	}
	return &Bus{Home: home}, nil
}

func (b *Bus) path(parts ...string) string {
	return filepath.Join(append([]string{b.Home}, parts...)...)
}

var idRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

func ValidID(id string) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("id de agente inválido %q (usa letras, números, '-', '_' o '.')", id)
	}
	return nil
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return time.Now().UTC().Format("20060102T150405.000") + "-" + hex.EncodeToString(b[:])
}

// writeJSONAtomic escribe en un temporal del mismo directorio y renombra.
func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, data)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// En Windows un rename sobre un archivo abierto por otro proceso puede
	// fallar momentáneamente: se reintenta unas cuantas veces.
	for i := 0; ; i++ {
		err = os.Rename(tmp, path)
		if err == nil || i >= 20 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// ---------- agentes ----------

// Register reserva un id para el agente. Si name está vacío se elige
// <client>-<n> con el menor n libre. Un id ocupado por un agente vivo no se
// puede reutilizar.
func (b *Bus) Register(name, client, cwd, delivery string) (*Agent, error) {
	return b.RegisterPID(name, client, cwd, delivery, os.Getpid())
}

// RegisterPID registra un agente asociado al proceso pid.
func (b *Bus) RegisterPID(name, client, cwd, delivery string, pid int) (*Agent, error) {
	now := time.Now()
	candidates := []string{name}
	if name == "" {
		candidates = nil
		for n := 1; n <= 99; n++ {
			candidates = append(candidates, fmt.Sprintf("%s-%d", client, n))
		}
	}
	for _, id := range candidates {
		if err := ValidID(id); err != nil {
			return nil, err
		}
		p := b.path("agents", id+".json")
		if existing, err := b.Agent(id); err == nil && existing.Alive() {
			if name != "" {
				return nil, fmt.Errorf("ya hay un agente vivo con id %q", id)
			}
			continue
		}
		// Reserva con O_EXCL para evitar que dos `agentbus run` simultáneos
		// tomen el mismo id. Si existe pero está caducado, se reemplaza.
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if !errors.Is(err, os.ErrExist) {
				return nil, err
			}
			if a, err2 := b.Agent(id); err2 == nil && a.Alive() {
				continue
			}
		} else {
			f.Close()
		}
		b.expireInbox(id) // lo que quedó para un agente anterior con este id
		os.Remove(b.path("logs", id+".log"))
		a := &Agent{ID: id, Client: client, Cwd: cwd, PID: pid, Delivery: delivery, StartedAt: now, Heartbeat: now}
		if err := writeJSONAtomic(p, a); err != nil {
			return nil, err
		}
		_ = b.SetState(id, "unknown")
		_ = b.SetHops(id, 0)
		return a, nil
	}
	return nil, errors.New("no hay ids libres")
}

// Save guarda los cambios del registro del agente.
func (b *Bus) Save(a *Agent) error {
	return writeJSONAtomic(b.path("agents", a.ID+".json"), a)
}

func (b *Bus) Heartbeat(a *Agent) error {
	a.Heartbeat = time.Now()
	return writeJSONAtomic(b.path("agents", a.ID+".json"), a)
}

func (b *Bus) Unregister(id string) {
	os.Remove(b.path("agents", id+".json"))
	os.Remove(b.path("state", id+".json"))
	os.Remove(b.path("state", id+".delivered"))
	os.Remove(b.path("hops", id))
}

func (b *Bus) Agent(id string) (*Agent, error) {
	var a Agent
	if err := readJSON(b.path("agents", id+".json"), &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Agents devuelve los agentes vivos, ordenados por id.
func (b *Bus) Agents() ([]Agent, error) {
	entries, err := os.ReadDir(b.path("agents"))
	if err != nil {
		return nil, err
	}
	var out []Agent
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		var a Agent
		if readJSON(b.path("agents", e.Name()), &a) == nil && a.ID != "" && a.Alive() {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---------- estado (lo escriben los hooks de cada cliente) ----------

type State struct {
	State string    `json:"state"`
	At    time.Time `json:"at"`
	By    string    `json:"by,omitempty"`
}

func (b *Bus) SetState(id, state string) error {
	return b.SetStateBy(id, state, "")
}

func (b *Bus) SetStateBy(id, state, by string) error {
	if by != "" {
		b.Trace(id, "estado: %s (%s)", state, by)
	} else {
		b.Trace(id, "estado: %s", state)
	}
	return writeJSONAtomic(b.path("state", id+".json"), State{State: state, At: time.Now(), By: by})
}

// Trace apunta un evento en el registro del agente (~/.agentbus/logs/<id>.log):
// cambios de estado, mensajes recibidos y por qué se retienen. Sirve para
// entender un retraso; `agentbus trace <id>` lo muestra.
func (b *Bus) Trace(id, format string, a ...any) {
	p := b.path("logs", id+".log")
	if st, err := os.Stat(p); err == nil && st.Size() > 256<<10 {
		_ = os.Remove(p)
	}
	_ = os.MkdirAll(b.path("logs"), 0o700)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), fmt.Sprintf(format, a...))
	f.Close()
}

// TraceLog devuelve el registro de un agente.
func (b *Bus) TraceLog(id string) ([]byte, error) { return os.ReadFile(b.path("logs", id+".log")) }

func (b *Bus) GetState(id string) State {
	var s State
	if readJSON(b.path("state", id+".json"), &s) != nil {
		return State{State: "unknown"}
	}
	return s
}

// ---------- saltos (protección anti-bucles) ----------

func (b *Bus) SetHops(id string, n int) error {
	return writeAtomic(b.path("hops", id), []byte(strconv.Itoa(n)))
}

func (b *Bus) Hops(id string) int {
	data, err := os.ReadFile(b.path("hops", id))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return n
}

func MaxHops() int {
	if v, err := strconv.Atoi(os.Getenv("AGENTBUS_MAX_HOPS")); err == nil && v > 0 {
		return v
	}
	return DefaultMaxHops
}

// ---------- mensajes ----------

// Send deja el mensaje en el buzón del destinatario. Los mensajes enviados por
// un agente heredan los saltos de lo último que leyó + 1; los de una persona
// (from == "human") empiezan en 0.
func (b *Bus) Send(m *Message) error {
	if err := ValidID(m.To); err != nil {
		return err
	}
	to, err := b.Agent(m.To)
	if err != nil || !to.Alive() {
		return fmt.Errorf("no existe el agente %q o ya se cerró (mira `agentbus agents`)", m.To)
	}
	if m.From != "" && m.From != "human" {
		m.Hops = b.Hops(m.From) + 1
		if m.Hops > MaxHops() {
			return fmt.Errorf("límite de %d saltos agente→agente alcanzado: pide confirmación a la persona antes de seguir reenviando", MaxHops())
		}
	}
	if m.Kind == "" {
		m.Kind = "message"
	}
	m.ID = newID()
	m.CreatedAt = time.Now().UTC()
	if err := writeJSONAtomic(b.path("inbox", m.To, m.ID+".json"), m); err != nil {
		return err
	}
	b.Trace(m.To, "mensaje de %s (%s, %s)", m.From, m.Kind, m.ID)
	// Un agente pasivo (IDE, o cliente abierto sin agentbus) solo recibe el
	// mensaje cuando trabaja: si está parado, se avisa a la persona.
	if to.Delivery == "passive" && b.GetState(m.To).State != "busy" {
		from := m.From
		if from == "" || from == "human" {
			from = "una persona"
		}
		desktopNotify("agentbus: mensaje para "+m.To,
			"De "+from+". Escribe en esa sesión «revisa el bus» para que lo lea.")
	}
	return nil
}

// DeliveryNote explica a quien envía cuándo verá el mensaje el destinatario.
func (b *Bus) DeliveryNote(to string) string {
	a, err := b.Agent(to)
	if err != nil || a.Delivery != "passive" {
		return "Lo recibirá cuando esté libre."
	}
	if b.GetState(to).State == "busy" {
		return "Lo verá al terminar su turno actual."
	}
	return "Está parado en un IDE (o abierto sin agentbus): lo verá cuando la persona le escriba. Se le mostró una notificación del sistema."
}

// Announced indica si exactamente esos pendientes ya se le anunciaron a un
// agente al terminar un turno (ver MarkDelivered). No modifica nada: lo usa el
// vigilante de agentes pasivos para no repetir un aviso que ya hizo un hook.
func (b *Bus) Announced(id string, pending []Message) bool {
	old, err := os.ReadFile(b.path("state", id+".delivered"))
	return err == nil && string(old) == deliveredKey(pending)
}

// MarkDelivered recuerda qué mensajes pendientes se le anunciaron ya a un
// agente al terminar un turno, para no hacerle seguir en bucle si no los lee.
// Devuelve true si exactamente esos ya se habían anunciado.
func (b *Bus) MarkDelivered(id string, pending []Message) bool {
	if b.Announced(id, pending) {
		return true
	}
	_ = os.WriteFile(b.path("state", id+".delivered"), []byte(deliveredKey(pending)), 0o600)
	return false
}

func deliveredKey(pending []Message) string {
	ids := make([]string, len(pending))
	for i, m := range pending {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}

// StatePath devuelve la ruta de un archivo auxiliar de estado de un agente
// (p. ej. el ".watch" que marca que tiene vigilante de terminal).
func (b *Bus) StatePath(id, suffix string) string { return b.path("state", id+suffix) }

// expireInbox aparta los mensajes que quedaron sin leer en el buzón de un
// agente que ya no existe, para que un agente nuevo con el mismo id no los
// reciba como suyos.
func (b *Bus) expireInbox(id string) {
	entries, _ := os.ReadDir(b.path("inbox", id))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			_ = os.MkdirAll(b.path("archive", "_expired"), 0o700)
			_ = os.Rename(b.path("inbox", id, e.Name()), b.path("archive", "_expired", id+"-"+e.Name()))
		}
	}
	os.Remove(b.path("state", id+".delivered"))
}

// DiscardPending aparta al archivo los mensajes sin leer de todos los agentes
// (luego Prune los borra por antigüedad). Devuelve cuántos.
func (b *Bus) DiscardPending() int {
	n := 0
	dirs, _ := os.ReadDir(b.path("inbox"))
	for _, d := range dirs {
		if p, _ := b.Pending(d.Name()); len(p) > 0 {
			n += len(p)
			b.expireInbox(d.Name())
		}
	}
	return n
}

// Prune borra los mensajes leídos (y los que quedaron sin leer de agentes ya
// cerrados) con más de maxAge, y los registros de los agentes que ya se
// cerraron. Devuelve cuántos mensajes y agentes borró.
func (b *Bus) Prune(maxAge time.Duration) (msgs, agents int) {
	// Agentes cerrados: lo que no leyeron se aparta al archivo.
	entries, _ := os.ReadDir(b.path("agents"))
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || strings.HasPrefix(id, ".") {
			continue
		}
		if a, err := b.Agent(id); err == nil && a.Alive() {
			continue
		}
		b.expireInbox(id)
		os.Remove(b.path("inbox", id))
		b.Unregister(id)
		agents++
	}
	// Restos sin agente: buzones, estados y saltos.
	for _, area := range []string{"inbox", "state", "hops"} {
		list, _ := os.ReadDir(b.path(area))
		for _, e := range list {
			id := strings.TrimSuffix(strings.TrimSuffix(e.Name(), ".json"), ".delivered")
			if _, err := os.Stat(b.path("agents", id+".json")); err == nil {
				continue
			}
			if area == "inbox" {
				b.expireInbox(id)
			}
			os.Remove(b.path(area, e.Name()))
		}
	}
	// Registros de agentes que ya no existen, pasado un día.
	logs, _ := os.ReadDir(b.path("logs"))
	for _, e := range logs {
		id := strings.TrimSuffix(e.Name(), ".log")
		if _, err := os.Stat(b.path("agents", id+".json")); err == nil {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			os.Remove(b.path("logs", e.Name()))
		}
	}
	// Archivo: por antigüedad.
	dirs, _ := os.ReadDir(b.path("archive"))
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		dir := b.path("archive", d.Name())
		files, _ := os.ReadDir(dir)
		left := len(files)
		for _, f := range files {
			if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > maxAge {
				if os.Remove(filepath.Join(dir, f.Name())) == nil {
					msgs++
					left--
				}
			}
		}
		if left == 0 {
			os.Remove(dir)
		}
	}
	return msgs, agents
}

// Pending lista los mensajes no leídos de un agente, del más antiguo al más nuevo.
func (b *Bus) Pending(id string) ([]Message, error) {
	dir := b.path("inbox", id)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		var m Message
		if readJSON(filepath.Join(dir, e.Name()), &m) == nil {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Ack mueve un mensaje al archivo y registra sus saltos en el destinatario.
func (b *Bus) Ack(id string, m Message) error {
	if m.Hops > b.Hops(id) {
		_ = b.SetHops(id, m.Hops)
	}
	if err := os.MkdirAll(b.path("archive", id), 0o700); err != nil {
		return err
	}
	return os.Rename(b.path("inbox", id, m.ID+".json"), b.path("archive", id, m.ID+".json"))
}

// Get busca un mensaje por id en el buzón o el archivo de cualquier agente.
func (b *Bus) Get(msgID string) (*Message, error) {
	for _, area := range []string{"inbox", "archive"} {
		matches, _ := filepath.Glob(b.path(area, "*", msgID+".json"))
		for _, p := range matches {
			var m Message
			if err := readJSON(p, &m); err == nil {
				return &m, nil
			}
		}
	}
	return nil, fmt.Errorf("no se encontró el mensaje %q", msgID)
}

// History devuelve los últimos n mensajes archivados de un agente.
func (b *Bus) History(id string, n int) ([]Message, error) {
	dir := b.path("archive", id)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, e := range entries {
		var m Message
		if strings.HasSuffix(e.Name(), ".json") && readJSON(filepath.Join(dir, e.Name()), &m) == nil {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if n > 0 && len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}

// ---------- identidad ----------

// ResolveSelf determina a qué agente pertenece el proceso actual (el servidor
// MCP o un hook), en este orden:
//  1. el parámetro explícito "as";
//  2. AGENTBUS_AGENT_ID, heredado de `agentbus run`;
//  3. el árbol de procesos: el ancestro más cercano registrado como agente
//     (funciona aunque varios agentes compartan directorio);
//  4. el único agente vivo en el directorio actual.
func (b *Bus) ResolveSelf(as string) (string, error) {
	if as == "" {
		as = os.Getenv("AGENTBUS_AGENT_ID")
	}
	if as != "" {
		if _, err := b.Agent(as); err != nil {
			return "", fmt.Errorf("el agente %q no está registrado en el bus", as)
		}
		return as, nil
	}
	agents, _ := b.Agents()
	if a, ok := b.ByAncestry(agents); ok {
		return a.ID, nil
	}
	cwd, _ := os.Getwd()
	var match []string
	for _, a := range agents {
		if SamePath(a.Cwd, cwd) {
			match = append(match, a.ID)
		}
	}
	if len(match) == 1 {
		return match[0], nil
	}
	var ids []string
	for _, a := range agents {
		ids = append(ids, a.ID)
	}
	return "", fmt.Errorf("no sé qué agente eres: pasa el parámetro \"as\". Agentes conectados: %s", strings.Join(ids, ", "))
}

// ByAncestry busca, entre los procesos padre del actual, uno que sea un agente.
func (b *Bus) ByAncestry(agents []Agent) (Agent, bool) {
	byPID := map[int]Agent{}
	for _, a := range agents {
		byPID[a.PID] = a
		if a.ClientPID > 0 {
			byPID[a.ClientPID] = a
		}
	}
	for _, p := range proc.SelfAncestors(12) {
		if a, ok := byPID[p.PID]; ok {
			return a, true
		}
	}
	return Agent{}, false
}

// SamePath compara rutas ignorando enlaces y mayúsculas (Windows/macOS).
func SamePath(a, b string) bool {
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	if e, err := filepath.EvalSymlinks(ca); err == nil {
		ca = e
	}
	if e, err := filepath.EvalSymlinks(cb); err == nil {
		cb = e
	}
	return strings.EqualFold(filepath.Clean(ca), filepath.Clean(cb))
}
