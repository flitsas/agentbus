// Package runner lanza un cliente de IA dentro de un pseudo-terminal (PTY en
// Linux/macOS, ConPTY en Windows), lo registra en el bus y le entrega los
// mensajes pendientes escribiendo un aviso en su entrada cuando está libre.
package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agentbus/internal/bus"
	"agentbus/internal/clients"
	"agentbus/internal/paths"
	"agentbus/internal/setup"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/term"
)

type Options struct {
	Client   string // id de una definición o comando cualquiera
	Name     string
	Delivery string        // hooks | heuristic | notify (por defecto, el de la definición)
	Idle     time.Duration // silencio necesario antes de inyectar
	Args     []string
}

// resolveClient busca la definición del cliente; si no existe, trata el nombre
// como un comando cualquiera (solo avisos, sin escribir en su entrada).
func resolveClient(name string) clients.Client {
	if c, ok := clients.Get(name); ok {
		return c
	}
	return clients.Client{ID: strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), Name: name, Commands: []string{name}, Delivery: "notify"}
}

type session struct {
	b      *bus.Bus
	agent  *bus.Agent
	pty    pty.Pty
	opts   Options
	client clients.Client
	cwd    string
	start  time.Time

	outMu        sync.Mutex
	lastOutput   atomic.Int64 // unix nanos
	lastInput    atomic.Int64
	draft        draftTracker // caracteres que la persona escribió y aún no envió
	bracketPaste atomic.Bool  // el cliente activó bracketed paste (ESC[?2004h)
	beforeInput  atomic.Value // estado antes del último Enter o Esc de la persona
}

func now() int64 { return time.Now().UnixNano() }

func Run(opts Options) (int, error) {
	client := resolveClient(opts.Client)
	path, ok := client.BinaryFor(opts.Client)
	if !ok {
		return 127, fmt.Errorf("no encuentro %s en el PATH", strings.Join(client.Commands, " ni "))
	}
	// Uso por scripts, sesiones no interactivas o bus desactivado: lanzar el
	// cliente tal cual, sin PTY ni registro.
	interactive := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	if os.Getenv("AGENTBUS_DISABLE") != "" || !interactive || !client.Interactive(opts.Args) {
		return execDirect(path, opts.Args)
	}
	if opts.Name == "" {
		opts.Name = os.Getenv("AGENTBUS_NAME")
	}
	// Conectar los clientes instalados después de agentbus y mantener la
	// biblioteca al día en todos (barato si no hay cambios).
	for _, name := range setup.AutoSync(0, 5*time.Second) {
		fmt.Fprintf(os.Stderr, "agentbus: %s detectado por primera vez: conectado al bus y a la biblioteca.\n", name)
	}
	// Enlazar la carpeta .flitai del proyecto antes de que el cliente la busque.
	if wd, err := os.Getwd(); err == nil {
		setup.SyncProject(wd)
	}
	if opts.Delivery == "" {
		opts.Delivery = client.Delivery
	}
	switch opts.Delivery {
	case "hooks", "heuristic", "notify":
	default:
		return 1, fmt.Errorf("modo de entrega desconocido %q (hooks | heuristic | notify)", opts.Delivery)
	}
	if opts.Idle <= 0 {
		opts.Idle = 1500 * time.Millisecond
		if opts.Delivery == "heuristic" {
			opts.Idle = 4 * time.Second
		}
	}

	b, err := bus.Open()
	if err != nil {
		return 1, err
	}
	cwd, _ := os.Getwd()
	agent, err := b.Register(opts.Name, client.ID, cwd, opts.Delivery)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agentbus: %v; se abre %s sin conectar al bus\n", err, client.Name)
		return execDirect(path, opts.Args)
	}
	defer b.Unregister(agent.ID)

	p, err := pty.New()
	if err != nil {
		b.Unregister(agent.ID)
		fmt.Fprintf(os.Stderr, "agentbus: no se pudo crear el pseudo-terminal (%v); se abre %s sin conectar al bus\n", err, client.Name)
		return execDirect(path, opts.Args)
	}
	defer p.Close()

	name, args := path, opts.Args
	if runtime.GOOS == "windows" {
		// Los shims de npm (.cmd/.bat) no se pueden lanzar directamente con CreateProcess.
		if ext := strings.ToLower(filepath.Ext(path)); ext == ".cmd" || ext == ".bat" {
			name, args = os.Getenv("ComSpec"), append([]string{"/c", path}, opts.Args...)
			if name == "" {
				name = "cmd.exe"
			}
		}
	}
	cmd := p.Command(name, args...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(),
		"AGENTBUS_AGENT_ID="+agent.ID,
		"AGENTBUS_HOME="+b.Home,
	)

	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		_ = p.Resize(w, h)
	}
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("no se pudo lanzar %s: %w", path, err)
	}
	agent.ClientPID = cmd.Process.Pid
	_ = b.Save(agent)

	restoreOut := enableVT()
	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		_ = cmd.Process.Kill()
		return 1, err
	}
	restore := func() {
		_ = term.Restore(int(os.Stdin.Fd()), oldState)
		restoreOut()
	}
	defer restore()

	s := &session{b: b, agent: agent, pty: p, opts: opts, client: client, cwd: cwd, start: time.Now()}
	s.lastOutput.Store(now())
	s.lastInput.Store(now())

	stop := make(chan struct{})
	go s.copyOutput()
	go s.copyInput()
	go watchResize(p, stop)
	go s.loop(stop)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		if _, ok := <-sig; ok {
			_ = cmd.Process.Kill()
		}
	}()

	waitErr := cmd.Wait()
	close(stop)
	signal.Stop(sig)
	close(sig)
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	} else if waitErr != nil {
		code = 1
	}
	return code, nil
}

var (
	bpOn  = []byte("\x1b[?2004h")
	bpOff = []byte("\x1b[?2004l")
)

func (s *session) copyOutput() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if i, j := bytes.LastIndex(chunk, bpOn), bytes.LastIndex(chunk, bpOff); i >= 0 || j >= 0 {
				s.bracketPaste.Store(i > j)
			}
			s.outMu.Lock()
			_, _ = os.Stdout.Write(chunk)
			s.outMu.Unlock()
			s.lastOutput.Store(now())
		}
		if err != nil {
			return
		}
	}
}

func (s *session) copyInput() {
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			// Mover el ratón o cambiar de ventana no es escribir: algunos
			// clientes (Claude Code) piden esos eventos a la terminal.
			s.trackDraft(chunk)
			if _, werr := s.pty.Write(chunk); werr != nil {
				return
			}
		}
		if err != nil {
			if err == io.EOF {
				return
			}
			return
		}
	}
}

// trackDraft sigue si hay un borrador a medio escribir, para no inyectar
// mensajes encima de lo que la persona está tecleando.
func (s *session) trackDraft(chunk []byte) {
	human, enter := s.draft.feed(chunk)
	if !human {
		return // solo reportes de la terminal
	}
	s.lastInput.Store(now())
	if len(chunk) == 1 && chunk[0] == 0x1b {
		// Esc: interrumpe el turno o cierra un menú. Claude Code no lanza
		// el hook Stop al interrumpir, así que hay que deducirlo (ver inputDone).
		if st := s.b.GetState(s.agent.ID).State; st == "busy" || st == "waiting" {
			s.markInput("idle")
		}
		return
	}
	if enter {
		// La persona envió algo: el agente pasa a estar ocupado (hasta que
		// un hook lo confirme o se vea que no empezó ningún turno) y la
		// cadena de saltos agente→agente vuelve a empezar.
		if st := s.b.GetState(s.agent.ID).State; st == "idle" || st == "unknown" {
			s.markInput(st)
		}
		_ = s.b.SetHops(s.agent.ID, 0)
	}
}

// markInput marca al agente ocupado por algo que tecleó la persona,
// recordando cómo estaba antes por si no empieza ningún turno.
func (s *session) markInput(before string) {
	s.beforeInput.Store(before)
	_ = s.b.SetStateBy(s.agent.ID, "busy", "input")
}

// inputSettle: tras un Enter o Esc sin respuesta de ningún hook y sin salida
// en pantalla durante este tiempo, no empezó ningún turno (un comando local
// como /ide o /model, una línea vacía, una interrupción).
const inputSettle = 4 * time.Second

func (s *session) quietFor(d time.Duration) bool {
	t := time.Now().UnixNano()
	return t-s.lastOutput.Load() >= int64(d) && t-s.lastInput.Load() >= int64(d)
}

// canInject decide si es seguro escribir en la entrada del cliente; si no, dice por qué.
func (s *session) canInject() (bool, string) {
	switch {
	case s.opts.Delivery == "notify":
		return false, "modo solo aviso"
	case s.draft.Len() > 0:
		return false, "hay texto a medio escribir en la entrada"
	case !s.quietFor(s.opts.Idle):
		return false, "la terminal no está en silencio"
	case s.opts.Delivery != "hooks":
		return true, "" // heuristic: basta con el silencio
	}
	// Con hooks, solo cuando se sabe que el turno terminó: así nunca se
	// escribe sobre un diálogo de permisos o de confianza.
	st := s.b.GetState(s.agent.ID)
	state := st.State
	if state == "busy" && st.By == "input" && time.Since(st.At) >= inputSettle && s.quietFor(inputSettle) {
		state, _ = s.beforeInput.Load().(string)
	}
	switch state {
	case "idle":
		return true, ""
	case "unknown":
		if ok, why := s.readyAtStart(); !ok {
			return false, why
		}
		return true, ""
	}
	return false, "estado " + st.State + " (" + st.By + ")"
}

// readyAtStart: clientes que no lanzan ningún hook al abrirse (Antigravity CLI
// espera a la primera conversación) se dan por libres tras unos segundos en
// silencio, si la carpeta es de confianza para el cliente; si no, lo primero
// que muestra es la pregunta de confianza y no se debe escribir encima.
func (s *session) readyAtStart() (bool, string) {
	r := s.client.StartIdle
	if r == nil {
		return false, "el cliente aún no ha informado de su estado"
	}
	if time.Since(s.start) < startQuiet || !s.quietFor(startQuiet) {
		return false, "arrancando"
	}
	if r.TrustedPath != "" && !trusted(paths.Expand(r.TrustedPath), r.TrustedKey, s.cwd) {
		return false, "carpeta sin confianza en " + s.client.Name + ": esperando a su primer turno"
	}
	return true, ""
}

const startQuiet = 3 * time.Second

// trusted indica si dir está en la lista key del JSON path.
func trusted(path, key, dir string) bool {
	var m map[string]any
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &m) != nil {
		return false
	}
	list, _ := m[key].([]any)
	clean := func(p string) string {
		p = filepath.Clean(p)
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			p = strings.ToLower(p)
		}
		return p
	}
	want := clean(dir)
	for _, x := range list {
		if p, ok := x.(string); ok && clean(paths.Expand(p)) == want {
			return true
		}
	}
	return false
}

func (s *session) setTitle(title string, bell bool) {
	if !s.quietFor(500 * time.Millisecond) {
		return // no partir una secuencia de escape del cliente
	}
	seq := "\x1b]0;" + title + "\x07"
	if bell {
		seq += "\a"
	}
	s.outMu.Lock()
	_, _ = os.Stdout.WriteString(seq)
	s.outMu.Unlock()
}

func (s *session) inject(pending []bus.Message) {
	line := bus.Notice(s.agent.ID, pending)
	payload := line
	if s.bracketPaste.Load() {
		payload = "\x1b[200~" + line + "\x1b[201~"
	}
	_ = s.b.SetStateBy(s.agent.ID, "busy", "agentbus")
	s.b.Trace(s.agent.ID, "aviso escrito en la entrada (%d mensaje(s))", len(pending))
	_, _ = s.pty.Write([]byte(payload))
	// Pausa para que el cliente no interprete el Enter como parte de un pegado.
	time.Sleep(400 * time.Millisecond)
	_, _ = s.pty.Write([]byte("\r"))
	s.lastInput.Store(now())
}

// heldRepeat: cada cuánto se repite en el registro el motivo de la retención;
// heldEscalate: tras cuánto se avisa a la persona con una notificación.
const (
	heldRepeat   = 30 * time.Second
	heldEscalate = 45 * time.Second
)

func (s *session) loop(stop <-chan struct{}) {
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
	lastBeat := time.Now()
	notified := map[string]bool{}
	titledCount := -1
	held, heldAt := "", time.Time{}            // por qué se retiene un mensaje (para el registro)
	heldSince, escalated := time.Time{}, false // desde cuándo se retiene y si ya se avisó a la persona
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		if time.Since(lastBeat) >= 2*time.Second {
			_ = s.b.Heartbeat(s.agent)
			lastBeat = time.Now()
		}
		pending, err := s.b.Pending(s.agent.ID)
		if err != nil {
			continue
		}
		var fresh []bus.Message
		for _, m := range pending {
			if !notified[m.ID] {
				fresh = append(fresh, m)
			}
		}
		if len(fresh) > 0 {
			ok, why := s.canInject()
			if ok {
				held, heldSince, escalated = "", time.Time{}, false
				s.inject(pending)
				for _, m := range pending {
					notified[m.ID] = true
				}
				continue
			}
			if heldSince.IsZero() {
				heldSince = time.Now()
			}
			// Registrar el motivo al cambiar (sin parpadeos) y repetirlo
			// mientras siga retenido, para que el registro no se quede mudo.
			if (why != held && time.Since(heldAt) >= 5*time.Second) || time.Since(heldAt) >= heldRepeat {
				held, heldAt = why, time.Now()
				s.b.Trace(s.agent.ID, "mensaje retenido: %s", why)
			}
			if !escalated && time.Since(heldSince) >= heldEscalate {
				escalated = true // una sola vez por grupo de mensajes retenidos
				bus.DesktopNotify("agentbus: mensaje para "+s.agent.ID+" retenido", why)
			}
		} else {
			held, heldSince, escalated = "", time.Time{}, false
		}
		// Si no se puede inyectar, avisar con el título de la terminal y una campana.
		if len(pending) != titledCount {
			if len(pending) > 0 {
				s.setTitle(fmt.Sprintf("agentbus %s: %d pendiente(s)", s.agent.ID, len(pending)), len(fresh) > 0)
			} else if titledCount > 0 {
				s.setTitle("agentbus "+s.agent.ID, false)
			}
			if s.quietFor(500 * time.Millisecond) {
				titledCount = len(pending)
			}
		}
	}
}
