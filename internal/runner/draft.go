package runner

import "sync/atomic"

// draftTracker sigue cuántos caracteres lleva la persona en el borrador de la
// entrada del cliente, para no inyectar mensajes encima de lo que está
// tecleando. Es un parser incremental: las secuencias de escape (flechas,
// ratón, foco...) pueden llegar partidas entre dos lecturas y solo cuentan
// como borrador los caracteres imprimibles fuera de ellas.
//
// Limitaciones conocidas: Ctrl+W y Alt+Borrar no decrementan el contador
// (se recupera con Enter o Ctrl+U); Esc lo vacía aunque el texto siga en
// pantalla al cerrar un menú; un ESC pegado al final de una lectura se toma
// como la tecla Esc; csiParams no tiene tope de tamaño.
//
// feed lo llama una sola goroutine (copyInput); Len puede leerse desde otras.
type draftTracker struct {
	count atomic.Int32 // caracteres del borrador

	state     int // estado del parser entre lecturas
	csiParams []byte
	mouseLeft int  // bytes que faltan de un evento X10 (ESC[M + 3 bytes)
	paste     bool // dentro de un bracketed paste (ESC[200~ … ESC[201~)
}

const (
	dsNormal = iota
	dsEsc    // tras ESC
	dsCSI    // tras ESC[
	dsSS3    // tras ESC O: falta un byte
	dsMouse  // bytes de un evento X10
)

// Len devuelve cuántos caracteres hay en el borrador.
func (d *draftTracker) Len() int { return int(d.count.Load()) }

func (d *draftTracker) reset() { d.count.Store(0) }

func (d *draftTracker) add(n int32) {
	if v := d.count.Add(n); v < 0 {
		d.count.Store(0)
	}
}

// feed procesa un trozo de entrada. Devuelve si hubo entrada de la persona
// (no solo reportes de la terminal) y si pulsó Enter fuera de un pegado.
func (d *draftTracker) feed(chunk []byte) (human, enter bool) {
	if len(chunk) == 0 {
		return false, false
	}
	if d.state == dsEsc && chunk[0] != '[' && chunk[0] != 'O' {
		// Un ESC suelto al final de la lectura anterior era la tecla Esc.
		d.state = dsNormal
	}
	for _, c := range chunk {
		switch d.state {
		case dsEsc:
			switch c {
			case '[':
				d.state, d.csiParams = dsCSI, d.csiParams[:0]
			case 'O':
				d.state = dsSS3
			case 0x1b:
				d.reset() // otro ESC: el anterior era la tecla Esc
				human = true
			default:
				d.state = dsNormal // Alt+tecla: no cambia el borrador
				human = true
			}
		case dsSS3:
			if c == 0x1b { // ESC en medio de la secuencia: se reinicia
				d.state = dsEsc
				continue
			}
			d.state = dsNormal
			human = true
		case dsMouse:
			if d.mouseLeft--; d.mouseLeft <= 0 {
				d.state = dsNormal
			}
		case dsCSI:
			switch {
			case c >= 0x30 && c <= 0x3f, c >= 0x20 && c <= 0x2f: // parámetros e intermedios
				d.csiParams = append(d.csiParams, c)
			case c >= 0x40 && c <= 0x7e: // final
				d.state = dsNormal
				p := string(d.csiParams)
				switch {
				case c == 'M' && p == "": // ratón X10: 3 bytes más
					d.state, d.mouseLeft = dsMouse, 3
				case (c == 'M' || c == 'm') && len(p) > 0 && p[0] == '<': // ratón SGR
				case (c == 'I' || c == 'O' || c == 'R') && !d.paste: // foco, posición del cursor
				case c == '~' && p == "200":
					d.paste, human = true, true
				case c == '~' && p == "201":
					d.paste, human = false, true
				default: // flechas, teclas de función…
					human = true
				}
			case c == 0x1b: // ESC en medio de la secuencia: se reinicia
				d.state = dsEsc
				human = true
			default: // secuencia malformada: se abandona y se procesa el byte normal
				d.state = dsNormal
				human = d.plain(c, &enter) || human
			}
		default:
			if c == 0x1b {
				d.state = dsEsc
				continue
			}
			human = d.plain(c, &enter) || human
		}
	}
	if d.state == dsEsc && len(chunk) == 1 {
		d.reset() // Esc suelto: cierra el borrador (como Ctrl+C)
		human = true
	}
	return human, enter
}

// plain procesa un byte fuera de cualquier secuencia de escape.
func (d *draftTracker) plain(c byte, enter *bool) bool {
	switch {
	case c == '\r' || c == '\n':
		if d.paste {
			d.add(1)
			return true
		}
		d.reset()
		*enter = true
	case c == 0x03 || c == 0x15: // Ctrl+C, Ctrl+U
		d.reset()
	case c == 0x7f || c == 0x08: // Borrar
		d.add(-1)
	case c >= 0x20 && (c < 0x80 || c >= 0xc0): // imprimible; los bytes de continuación UTF-8 no cuentan
		d.add(1)
	}
	return true
}
