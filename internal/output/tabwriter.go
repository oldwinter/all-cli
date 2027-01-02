package output

import (
	"bytes"
	"io"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// widthFiller is a private-use rune inserted after every East Asian wide or
// fullwidth rune before text reaches text/tabwriter, and removed again from
// tabwriter's output. tabwriter measures cells in runes, so one filler per
// wide rune makes its measurement match the terminal display width (2
// columns). Because the filler is stripped after padding is computed, it never
// reaches the terminal.
//
// Known limitation: fillerStripper removes every U+E000 from the output, so if
// the user's own text (a context, namespace, or profile name) contains U+E000,
// that rune is stripped from the rendered table too. U+E000 is a private-use
// code point with no standard glyph, so this trade-off only affects tables;
// --json output is unchanged.
const widthFiller = '\uE000'

var widthFillerBytes = []byte(string(widthFiller))

// TabWriter is a text/tabwriter.Writer that aligns columns on terminal display
// columns instead of runes, so tables containing CJK text stay aligned.
type TabWriter struct {
	w        io.Writer
	outBuf   bytes.Buffer
	tw       *tabwriter.Writer
	stripper *fillerStripper
	pending  []byte
	scratch  []byte
}

// NewTabWriter returns the table writer used by all-cli's human-readable
// tables (minwidth 0, tabwidth 4, padding 2, space padding).
func NewTabWriter(w io.Writer) *TabWriter {
	tw := &TabWriter{w: w}
	tw.stripper = &fillerStripper{w: &tw.outBuf, skipStrip: true}
	tw.tw = tabwriter.NewWriter(tw.stripper, 0, 4, 2, ' ', 0)
	return tw
}

// Write implements io.Writer. Incomplete UTF-8 sequences at the end of p are
// held until the next Write or Flush.
func (t *TabWriter) Write(p []byte) (int, error) {
	if len(t.pending) == 0 && isASCIIBytes(p) {
		if _, err := t.tw.Write(p); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	data := p
	if len(t.pending) > 0 {
		data = append(t.pending, p...)
		t.pending = nil
	}

	out := t.scratch[:0]
	for len(data) > 0 {
		if data[0] < utf8.RuneSelf {
			i := 1
			for i < len(data) && data[i] < utf8.RuneSelf {
				i++
			}
			out = append(out, data[:i]...)
			data = data[i:]
			continue
		}
		if !utf8.FullRune(data) {
			t.pending = append([]byte(nil), data...)
			break
		}
		r, size := utf8.DecodeRune(data)
		out = append(out, data[:size]...)
		if r == widthFiller {
			t.stripper.skipStrip = false
		} else if r != utf8.RuneError && runeDisplayWidth(r) == 2 {
			out = append(out, widthFillerBytes...)
			t.stripper.skipStrip = false
		}
		data = data[size:]
	}
	t.scratch = out

	if _, err := t.tw.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush writes any buffered table to the underlying writer.
func (t *TabWriter) Flush() error {
	if len(t.pending) > 0 {
		if _, err := t.tw.Write(t.pending); err != nil {
			return err
		}
		t.pending = nil
	}
	if err := t.tw.Flush(); err != nil {
		return err
	}
	if len(t.stripper.pending) > 0 {
		if err := t.stripper.writeStripped(t.stripper.pending); err != nil {
			return err
		}
		t.stripper.pending = nil
	}
	if t.outBuf.Len() == 0 {
		return nil
	}
	_, err := t.w.Write(t.outBuf.Bytes())
	t.outBuf.Reset()
	return err
}

func isASCIIBytes(p []byte) bool {
	for _, b := range p {
		if b >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// runeDisplayWidth reports how many terminal columns r occupies: 2 for East
// Asian wide and fullwidth runes, 1 otherwise.
func runeDisplayWidth(r rune) int {
	if r < utf8.RuneSelf {
		return 1
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	default:
		return 1
	}
}

// PadRight appends spaces to s until it occupies columns terminal display
// columns, like fmt's %-Ns verb but counting East Asian wide and fullwidth
// runes as two columns. For ASCII s the result is identical to %-Ns.
func PadRight(s string, columns int) string {
	w := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			w++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		w += runeDisplayWidth(r)
		i += size
	}
	if pad := columns - w; pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

// fillerStripper removes widthFiller runes from tabwriter output. A trailing
// partial filler sequence is held until the next Write so a split write can
// never leak half a rune.
type fillerStripper struct {
	w         io.Writer
	pending   []byte
	skipStrip bool
}

func (s *fillerStripper) Write(p []byte) (int, error) {
	if s.skipStrip && len(s.pending) == 0 {
		if _, err := s.w.Write(p); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	data := p
	if len(s.pending) > 0 {
		data = append(s.pending, p...)
		s.pending = nil
	}
	if keep := partialFillerSuffix(data); keep > 0 {
		s.pending = append([]byte(nil), data[len(data)-keep:]...)
		data = data[:len(data)-keep]
	}
	if err := s.writeStripped(data); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *fillerStripper) writeStripped(data []byte) error {
	for len(data) > 0 {
		idx := bytes.Index(data, widthFillerBytes)
		if idx < 0 {
			_, err := s.w.Write(data)
			return err
		}
		if idx > 0 {
			if _, err := s.w.Write(data[:idx]); err != nil {
				return err
			}
		}
		data = data[idx+len(widthFillerBytes):]
	}
	return nil
}

// partialFillerSuffix returns the length of the longest proper prefix of the
// filler encoding that data ends with.
func partialFillerSuffix(data []byte) int {
	for n := len(widthFillerBytes) - 1; n > 0; n-- {
		if bytes.HasSuffix(data, widthFillerBytes[:n]) {
			return n
		}
	}
	return 0
}
