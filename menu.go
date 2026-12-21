package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"agentbus/internal/library"
	"agentbus/internal/runner"

	"golang.org/x/term"
)

// Teclas que entiende el menú. Las letras llegan como su propio carácter.
const (
	keyUp = 0x110000 + iota // fuera del rango Unicode
	keyDown
	keyPageUp
	keyPageDown
	keyHome
	keyEnd
	keyEnter
	keyEsc
	keyQuit // Ctrl+C, o se cerró la entrada
	keyOther
)

// keyReader convierte lo que envía la terminal en teclas.
type keyReader struct {
	bytes   <-chan byte
	pending []byte
}

func newKeyReader(in io.Reader) *keyReader {
	ch := make(chan byte)
	go func() {
		defer close(ch)
		buf := make([]byte, 64)
		for {
			n, err := in.Read(buf)
			for _, b := range buf[:n] {
				ch <- b
			}
			if err != nil {
				return
			}
		}
	}()
	return &keyReader{bytes: ch}
}

func (k *keyReader) read(timeout <-chan time.Time) (byte, bool) {
	if len(k.pending) > 0 {
		b := k.pending[0]
		k.pending = k.pending[1:]
		return b, true
	}
	select {
	case b, ok := <-k.bytes:
		return b, ok
	case <-timeout:
		return 0, false
	}
}

func (k *keyReader) next() rune {
	b, ok := k.read(nil)
	switch {
	case !ok || b == 3:
		return keyQuit
	case b == '\r' || b == '\n':
		return keyEnter
	case b != 0x1b:
		return rune(b)
	}
	// Una flecha es ESC [ A; la tecla Esc, un ESC al que no le sigue nada.
	wait := time.After(50 * time.Millisecond)
	b, ok = k.read(wait)
	if !ok {
		return keyEsc
	}
	if b != '[' && b != 'O' {
		k.pending = append([]byte{b}, k.pending...)
		return keyEsc
	}
	var seq []byte
	for {
		if b, ok = k.read(wait); !ok {
			return keyOther
		}
		seq = append(seq, b)
		if b >= 0x40 && b <= 0x7e { // fin de la secuencia
			break
		}
	}
	switch string(seq) {
	case "A":
		return keyUp
	case "B":
		return keyDown
	case "H", "1~", "7~":
		return keyHome
	case "F", "4~", "8~":
		return keyEnd
	case "5~":
		return keyPageUp
	case "6~":
		return keyPageDown
	}
	return keyOther
}

// move aplica una tecla de movimiento a un cursor de n posiciones. Con las
// flechas, del final se pasa al principio y al revés.
func move(cur, n, page int, key rune) (int, bool) {
	switch key {
	case keyUp, 'k':
		cur = (cur - 1 + n) % n
	case keyDown, 'j':
		cur = (cur + 1) % n
	case keyPageUp:
		cur = max(0, cur-page)
	case keyPageDown:
		cur = min(n-1, cur+page)
	case keyHome:
		cur = 0
	case keyEnd:
		cur = n - 1
	default:
		return cur, false
	}
	return cur, true
}

const (
	styleBold   = "\x1b[1m"
	styleDim    = "\x1b[2m"
	styleCursor = "\x1b[7m"
	styleWarn   = "\x1b[33m"
)

type line struct{ text, style string }

// draw repinta la pantalla entera, sin parpadeo y sin pasarse del ancho.
func draw(out io.Writer, lines []line, w, h int) {
	var sb strings.Builder
	sb.WriteString("\x1b[H")
	for i, l := range lines[:min(len(lines), h)] {
		if i > 0 {
			sb.WriteString("\r\n")
		}
		text := cut(l.text, w-1)
		if l.style != "" {
			text = l.style + text + "\x1b[0m"
		}
		sb.WriteString(text + "\x1b[K")
	}
	sb.WriteString("\x1b[J")
	_, _ = io.WriteString(out, sb.String())
}

func cut(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:max(0, w-1)]) + "…"
}

// wrap parte un texto en n líneas como mucho; siempre devuelve n, para que lo
// que hay debajo no se mueva.
func wrap(s string, w, n int) []string {
	out := make([]string, 0, n)
	row := ""
	words := strings.Fields(s)
	for i, word := range words {
		switch {
		case row == "":
			row = word
		case len([]rune(row))+1+len([]rune(word)) <= w:
			row += " " + word
		case len(out) == n-1: // no cabe más: draw la recorta con «…»
			row += " " + strings.Join(words[i:], " ")
			return append(out, cut(row, w))
		default:
			out = append(out, row)
			row = word
		}
	}
	out = append(out, row)
	for len(out) < n {
		out = append(out, "")
	}
	return out
}

// window calcula desde qué fila se pinta para que el cursor siempre se vea.
func window(from, cur, height, total int) int {
	if cur < from {
		from = cur
	}
	if cur >= from+height {
		from = cur - height + 1
	}
	return max(0, min(from, total-height))
}

// selectMenu abre el menú en la terminal. Devuelve false si la persona sale sin
// guardar.
func selectMenu(cat library.Catalog, sel library.Selection) (library.Selection, bool) {
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(out) || os.Getenv("TERM") == "dumb" {
		die("el menú necesita una terminal; indica qué quieres usar\n%s", rosterUsage)
	}
	state, err := term.MakeRaw(in)
	if err != nil {
		die("no se pudo abrir el menú: %v\n%s", err, rosterUsage)
	}
	restoreVT := runner.EnableVT()
	fmt.Print("\x1b[?1049h\x1b[?25l") // pantalla aparte, sin cursor
	defer func() {
		fmt.Print("\x1b[?25h\x1b[?1049l")
		restoreVT()
		_ = term.Restore(in, state)
	}()
	m := &menu{cat: cat, keys: newKeyReader(os.Stdin), out: os.Stdout, size: func() (int, int) {
		w, h, err := term.GetSize(out)
		if err != nil || w <= 0 || h <= 0 {
			return 80, 24
		}
		return w, h
	}}
	return m.run(sel)
}

type menu struct {
	cat  library.Catalog
	keys *keyReader
	out  io.Writer
	size func() (w, h int)
}

// run: primero para qué se va a usar la biblioteca y después el detalle, ya
// marcado. Esc en el detalle vuelve al primer paso sin perder lo marcado.
func (m *menu) run(sel library.Selection) (library.Selection, bool) {
	before := sel
	for {
		picked, title, ok := m.choose(sel)
		if !ok {
			return before, false
		}
		edited, done, ok := m.edit(picked, title)
		if done {
			if !ok {
				return before, false
			}
			return edited, true
		}
		sel = edited
	}
}

type option struct {
	label, hint string
	sel         library.Selection
}

func (m *menu) options(sel library.Selection) (opts []option, cur int) {
	opts = []option{{"Todo", "Toda la biblioteca", library.Selection{All: true}}}
	known := sel.Everything()
	for _, p := range m.cat.Presets {
		var s library.Selection
		s.AddPreset(m.cat, p)
		if sel.IsPreset(p) {
			known, cur = true, len(opts)
		}
		opts = append(opts, option{p.Label(), p.Description, s})
	}
	opts = append(opts, option{"Empezar de cero", "Sin nada marcado, para elegir uno a uno", library.Selection{}})
	if !known {
		opts = append([]option{{"Mi selección", "Lo que tienes marcado ahora", sel}}, opts...)
	}
	return opts, cur
}

func (m *menu) choose(sel library.Selection) (library.Selection, string, bool) {
	opts, cur := m.options(sel)
	width := 0
	for _, o := range opts {
		width = max(width, len([]rune(o.label)))
	}
	for {
		w, h := m.size()
		lines := []line{{"¿Para qué vas a usar la biblioteca?", styleBold}, {}}
		for i, o := range opts {
			mark, style := "  ", ""
			if i == cur {
				mark, style = "> ", styleCursor
			}
			n := fmt.Sprintf("%d de %d", len(o.sel.ActiveItems(m.cat)), len(m.cat.Items))
			lines = append(lines, line{fmt.Sprintf("%s%-*s  %-9s  %s", mark, width, o.label, n, o.hint), style})
		}
		lines = append(lines, line{})
		if m.cat.PresetsErr != nil {
			lines = append(lines, line{"! " + m.cat.PresetsErr.Error(), styleWarn})
		}
		for _, l := range wrap("Incluye: "+library.Names(opts[cur].sel.ActiveItems(m.cat)), w-1, 4) {
			lines = append(lines, line{l, styleDim})
		}
		lines = append(lines, line{}, line{"↑↓ mover · enter o espacio elegir · esc salir sin guardar", styleBold})
		draw(m.out, lines, w, h)

		key := m.keys.next()
		if next, ok := move(cur, len(opts), len(opts), key); ok {
			cur = next
			continue
		}
		switch key {
		case keyEnter, ' ':
			return opts[cur].sel, opts[cur].label, true
		case keyEsc, keyQuit, 'q':
			return sel, "", false
		}
	}
}

// edit deja marcar y desmarcar uno a uno. done es false al volver con Esc; ok
// es false al salir sin guardar.
func (m *menu) edit(sel library.Selection, title string) (_ library.Selection, done, ok bool) {
	var items []library.Item
	width := 0
	for _, it := range m.cat.Items {
		if !it.Managed() {
			items = append(items, it)
			width = max(width, len([]rune(it.Name)))
		}
	}
	if len(items) == 0 {
		return sel, true, false
	}
	cur, from, note := 0, 0, ""
	for {
		w, h := m.size()
		var rows []line
		curRow, kind := 0, ""
		for i, it := range items {
			if it.Kind != kind {
				kind = it.Kind
				rows = append(rows, line{strings.ToUpper(library.KindPlural(kind)), styleBold})
			}
			point, mark, style := " ", " ", ""
			if sel.Active(it) {
				mark = "x"
			}
			if i == cur {
				point, style, curRow = ">", styleCursor, len(rows)
			}
			rows = append(rows, line{fmt.Sprintf("%s [%s] %-*s  %s", point, mark, width, it.Name, strings.Join(it.Categories, ", ")), style})
		}
		it := items[cur]
		foot := []line{{}}
		for _, l := range wrap(it.Description, w-1, 2) {
			foot = append(foot, line{l, styleDim})
		}
		for _, l := range wrap(relations(m.cat, sel, it), w-1, 2) {
			foot = append(foot, line{l, ""})
		}
		foot = append(foot,
			m.warning(sel, note),
			line{"↑↓ mover · espacio marcar · enter guardar · f su flujo · a todo · esc volver", styleBold})
		height := max(1, h-2-len(foot))
		from = window(from, curRow, height, len(rows))
		if curRow == 1 {
			from = 0 // que se vea el primer título
		}
		lines := []line{{fmt.Sprintf("%s · %d de %d activos", title, len(sel.ActiveItems(m.cat)), len(m.cat.Items)), styleBold}, {}}
		if from > 0 {
			lines[1] = line{"    ↑ hay más", styleDim}
		}
		if from+height < len(rows) {
			foot[0] = line{"    ↓ hay más", styleDim}
		}
		lines = append(lines, rows[from:min(len(rows), from+height)]...)
		draw(m.out, append(lines, foot...), w, h)

		key := m.keys.next()
		note = ""
		if next, moved := move(cur, len(items), max(1, height-1), key); moved {
			cur = next
			continue
		}
		switch key {
		case ' ':
			if sel.Active(it) {
				sel.RemoveItem(it)
			} else {
				sel.AddItem(it)
			}
		case 'f':
			was := sel.Active(it)
			sel.AddItem(it)
			added := sel.CompleteFlow(m.cat, []library.Item{it})
			if !was {
				added = append([]library.Item{it}, added...)
			}
			note = "El flujo de " + it.Name + " ya estaba completo."
			if len(added) > 0 {
				note = "Añadido: " + library.Names(added)
			}
		case 'a':
			if slices.ContainsFunc(items, func(x library.Item) bool { return !sel.Active(x) }) {
				sel = library.Selection{All: true}
			} else {
				sel = library.Selection{}
			}
		case keyEnter:
			return sel, true, true
		case keyEsc:
			return sel, false, false
		case keyQuit, 'q':
			return sel, true, false
		}
	}
}

// warning es la línea de avisos: el resultado de la última acción o lo
// imprescindible que falta.
func (m *menu) warning(sel library.Selection, note string) line {
	if note != "" {
		return line{note, ""}
	}
	var parts []string
	for _, g := range sel.Gaps(m.cat, sel.ActiveItems(m.cat)).Needs {
		parts = append(parts, g.Item.Name+" necesita "+g.Missing.Name)
	}
	if len(parts) == 0 {
		return line{}
	}
	return line{"! Falta algo imprescindible: " + strings.Join(parts, ", "), styleWarn}
}

// relations resume en una frase de quién depende un elemento y quién de él.
func relations(cat library.Catalog, sel library.Selection, it library.Item) string {
	d := cat.Deps(it)
	var parts []string
	for _, r := range []struct {
		label string
		items []library.Item
	}{{"necesita", d.Needs}, {"lo necesitan", d.NeededBy}, {"entrega a", d.Next}, {"recibe de", d.From}} {
		if len(r.items) > 0 {
			parts = append(parts, r.label+": "+namesWithState(sel, r.items))
		}
	}
	return strings.Join(parts, " · ")
}

func namesWithState(sel library.Selection, items []library.Item) string {
	var out []string
	for _, x := range items {
		s := x.Name
		if !sel.Active(x) {
			s += " (sin activar)"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}
