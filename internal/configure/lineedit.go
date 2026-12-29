package configure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"golang.org/x/text/width"
)

const (
	pollInterval    = 50 * time.Millisecond
	escapeTimeout   = 50 * time.Millisecond
	defaultLineCols = 80
)

type keyKind int

const (
	keyNone keyKind = iota
	keyRune
	keyEnter
	keyEOF
	keyCancel
	keyBackspace
	keyDelete
	keyLeft
	keyRight
	keyHome
	keyEnd
	keyWordLeft
	keyWordRight
	keyDeleteWord
	keyKillToStart
	keyKillToEnd
)

type key struct {
	kind keyKind
	r    rune
}

type editor struct {
	buf []rune
	pos int
}

func (e *editor) insert(r rune) {
	e.buf = append(e.buf, 0)
	copy(e.buf[e.pos+1:], e.buf[e.pos:])
	e.buf[e.pos] = r
	e.pos++
}

func (e *editor) backspace() {
	if e.pos == 0 {
		return
	}
	copy(e.buf[e.pos-1:], e.buf[e.pos:])
	e.buf = e.buf[:len(e.buf)-1]
	e.pos--
}

func (e *editor) delete() {
	if e.pos >= len(e.buf) {
		return
	}
	copy(e.buf[e.pos:], e.buf[e.pos+1:])
	e.buf = e.buf[:len(e.buf)-1]
}

func (e *editor) left() {
	if e.pos > 0 {
		e.pos--
	}
}

func (e *editor) right() {
	if e.pos < len(e.buf) {
		e.pos++
	}
}

func (e *editor) home() {
	e.pos = 0
}

func (e *editor) end() {
	e.pos = len(e.buf)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (e *editor) wordLeft() {
	pos := e.pos
	for pos > 0 && !isWordRune(e.buf[pos-1]) {
		pos--
	}
	for pos > 0 && isWordRune(e.buf[pos-1]) {
		pos--
	}
	e.pos = pos
}

func (e *editor) wordRight() {
	pos := e.pos
	for pos < len(e.buf) && !isWordRune(e.buf[pos]) {
		pos++
	}
	for pos < len(e.buf) && isWordRune(e.buf[pos]) {
		pos++
	}
	e.pos = pos
}

func (e *editor) deleteWordLeft() {
	start := e.pos
	for start > 0 && unicode.IsSpace(e.buf[start-1]) {
		start--
	}
	for start > 0 && !unicode.IsSpace(e.buf[start-1]) {
		start--
	}
	copy(e.buf[start:], e.buf[e.pos:])
	e.buf = e.buf[:len(e.buf)-(e.pos-start)]
	e.pos = start
}

func (e *editor) killToStart() {
	if e.pos == 0 {
		return
	}
	e.buf = append([]rune(nil), e.buf[e.pos:]...)
	e.pos = 0
}

func (e *editor) killToEnd() {
	e.buf = e.buf[:e.pos]
}

func (e *editor) String() string {
	return string(e.buf)
}

type byteSource interface {
	readByte(ctx context.Context, timeout time.Duration) (byte, bool, error)
}

type fdSource struct {
	fd int
}

func (s fdSource) readByte(ctx context.Context, timeout time.Duration) (byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	timeoutMs := int(timeout / time.Millisecond)
	for {
		fds := []unix.PollFd{{Fd: int32(s.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, timeoutMs)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				if err := ctx.Err(); err != nil {
					return 0, false, err
				}
				continue
			}
			return 0, false, err
		}
		if n == 0 {
			return 0, false, nil
		}
		var buf [1]byte
		nr, err := unix.Read(s.fd, buf[:])
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				if err := ctx.Err(); err != nil {
					return 0, false, err
				}
				continue
			}
			return 0, false, err
		}
		if nr == 0 {
			return 0, false, io.EOF
		}
		return buf[0], true, nil
	}
}

type keyDecoder struct {
	src byteSource
}

func (d *keyDecoder) next(ctx context.Context) (key, error) {
	for {
		b, ok, err := d.src.readByte(ctx, pollInterval)
		if err != nil {
			return key{}, err
		}
		if !ok {
			if err := ctx.Err(); err != nil {
				return key{}, err
			}
			continue
		}
		return d.decode(ctx, b)
	}
}

func (d *keyDecoder) decode(ctx context.Context, b byte) (key, error) {
	switch {
	case b == 0x1b:
		seq, err := d.readEscape(ctx)
		if err != nil {
			return key{}, err
		}
		return decodeEscape(seq), nil
	case b >= 0x80:
		return d.decodeRune(ctx, b)
	case b == 0x01:
		return key{kind: keyHome}, nil
	case b == 0x02:
		return key{kind: keyLeft}, nil
	case b == 0x03:
		return key{kind: keyCancel}, nil
	case b == 0x04:
		return key{kind: keyEOF}, nil
	case b == 0x05:
		return key{kind: keyEnd}, nil
	case b == 0x06:
		return key{kind: keyRight}, nil
	case b == 0x08 || b == 0x7f:
		return key{kind: keyBackspace}, nil
	case b == 0x0a || b == 0x0d:
		return key{kind: keyEnter}, nil
	case b == 0x0b:
		return key{kind: keyKillToEnd}, nil
	case b == 0x15:
		return key{kind: keyKillToStart}, nil
	case b == 0x17:
		return key{kind: keyDeleteWord}, nil
	case b < 0x20:
		return key{kind: keyNone}, nil
	default:
		return key{kind: keyRune, r: rune(b)}, nil
	}
}

func (d *keyDecoder) readEscape(ctx context.Context) ([]byte, error) {
	var seq []byte
	for len(seq) < 32 {
		b, ok, err := d.src.readByte(ctx, escapeTimeout)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return seq, nil
			}
			return nil, err
		}
		if !ok {
			return seq, nil
		}
		seq = append(seq, b)
		if len(seq) == 1 {
			switch b {
			case '[', 'O':
				continue
			default:
				return seq, nil
			}
		}
		switch seq[0] {
		case '[':
			if b >= 0x40 && b <= 0x7e {
				return seq, nil
			}
		case 'O':
			return seq, nil
		default:
			return seq, nil
		}
	}
	return seq, nil
}

func decodeEscape(seq []byte) key {
	if len(seq) == 0 {
		return key{kind: keyNone}
	}
	if len(seq) == 1 {
		switch seq[0] {
		case 'b':
			return key{kind: keyWordLeft}
		case 'f':
			return key{kind: keyWordRight}
		case 'D':
			return key{kind: keyLeft}
		case 'C':
			return key{kind: keyRight}
		case 'H':
			return key{kind: keyHome}
		case 'F':
			return key{kind: keyEnd}
		}
		return key{kind: keyNone}
	}
	switch seq[0] {
	case 'O':
		switch seq[1] {
		case 'D':
			return key{kind: keyLeft}
		case 'C':
			return key{kind: keyRight}
		case 'H':
			return key{kind: keyHome}
		case 'F':
			return key{kind: keyEnd}
		}
		return key{kind: keyNone}
	case '[':
		body := string(seq[1:])
		if len(body) == 0 {
			return key{kind: keyNone}
		}
		final := body[len(body)-1]
		params := body[:len(body)-1]
		switch final {
		case 'D':
			if params == "1;3" {
				return key{kind: keyWordLeft}
			}
			return key{kind: keyLeft}
		case 'C':
			if params == "1;3" {
				return key{kind: keyWordRight}
			}
			return key{kind: keyRight}
		case 'H':
			return key{kind: keyHome}
		case 'F':
			return key{kind: keyEnd}
		case '~':
			switch params {
			case "1", "7":
				return key{kind: keyHome}
			case "3":
				return key{kind: keyDelete}
			case "4", "8":
				return key{kind: keyEnd}
			}
		}
	}
	return key{kind: keyNone}
}

func (d *keyDecoder) decodeRune(ctx context.Context, first byte) (key, error) {
	seq := []byte{first}
	for !utf8.FullRune(seq) && len(seq) < utf8.UTFMax {
		b, ok, err := d.src.readByte(ctx, escapeTimeout)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return key{kind: keyNone}, nil
			}
			return key{}, err
		}
		if !ok {
			return key{kind: keyNone}, nil
		}
		seq = append(seq, b)
	}
	r, size := utf8.DecodeRune(seq)
	if r == utf8.RuneError && size <= 1 {
		return key{kind: keyNone}, nil
	}
	return key{kind: keyRune, r: r}, nil
}

type rawTerminal struct {
	fd       int
	original unix.Termios
}

func isTerminal(fd uintptr) bool {
	_, err := unix.IoctlGetTermios(int(fd), unix.TCGETS)
	return err == nil
}

func makeRaw(fd int) (*rawTerminal, error) {
	original, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, err
	}
	raw := *original
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		return nil, err
	}
	return &rawTerminal{fd: fd, original: *original}, nil
}

func (t *rawTerminal) restore() error {
	return unix.IoctlSetTermios(t.fd, unix.TCSETS, &t.original)
}

func terminalWidth(fd int) int {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 {
		return defaultLineCols
	}
	return int(ws.Col)
}

func runeWidth(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	default:
		return 1
	}
}

func stringWidth(s string) int {
	total := 0
	for _, r := range s {
		total += runeWidth(r)
	}
	return total
}

func visualPosition(cols, lineWidth int) (row, col int) {
	if lineWidth <= 0 {
		return 0, 0
	}
	if cols <= 0 {
		return 0, 0
	}
	if cols%lineWidth == 0 {
		return cols/lineWidth - 1, lineWidth - 1
	}
	return cols / lineWidth, cols % lineWidth
}

type lineRenderer struct {
	output    io.Writer
	cursorRow int
	lastWidth int
}

func (r *lineRenderer) draw(prompt string, ed *editor, secret bool, cursorAtEnd bool) error {
	width := r.lastWidth
	if width <= 0 {
		width = defaultLineCols
	}
	visible := ed.String()
	if secret {
		visible = ""
	}
	cursorVisible := ""
	if !secret && !cursorAtEnd {
		cursorVisible = string(ed.buf[:ed.pos])
	}
	if cursorAtEnd {
		cursorVisible = visible
	}

	promptCols := stringWidth(prompt)
	totalCols := promptCols + stringWidth(visible)
	if secret {
		totalCols = promptCols
	}
	cursorCols := promptCols + stringWidth(cursorVisible)
	if secret || cursorAtEnd {
		cursorCols = totalCols
	}

	endRow, _ := visualPosition(totalCols, width)
	targetRow, targetCol := visualPosition(cursorCols, width)

	var b strings.Builder
	b.WriteByte('\r')
	if r.cursorRow > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", r.cursorRow)
	}
	b.WriteString("\x1b[J")
	b.WriteString(prompt)
	b.WriteString(visible)
	b.WriteByte('\r')
	if targetRow < endRow {
		fmt.Fprintf(&b, "\x1b[%dA", endRow-targetRow)
	} else if targetRow > endRow {
		fmt.Fprintf(&b, "\x1b[%dB", targetRow-endRow)
	}
	if targetCol > 0 {
		fmt.Fprintf(&b, "\x1b[%dC", targetCol)
	}
	if _, err := io.WriteString(r.output, b.String()); err != nil {
		return err
	}
	r.cursorRow = targetRow
	return nil
}

func (r *lineRenderer) finish(prompt string, ed *editor, secret bool) error {
	if err := r.draw(prompt, ed, secret, true); err != nil {
		return err
	}
	_, err := io.WriteString(r.output, "\r\n")
	return err
}

func readTerminalLine(ctx context.Context, input, output *os.File, prompt string, secret bool) (string, error) {
	term, err := makeRaw(int(input.Fd()))
	if err != nil {
		return "", err
	}
	defer func() { _ = term.restore() }()

	dec := keyDecoder{src: fdSource{fd: int(input.Fd())}}
	ed := &editor{}
	renderer := lineRenderer{output: output, lastWidth: terminalWidth(int(output.Fd()))}
	if err := renderer.draw(prompt, ed, secret, false); err != nil {
		return "", err
	}

	for {
		k, err := dec.next(ctx)
		if err != nil {
			_ = renderer.finish(prompt, ed, secret)
			return "", err
		}
		switch k.kind {
		case keyNone:
			continue
		case keyEnter:
			line := ed.String()
			if err := renderer.finish(prompt, ed, secret); err != nil {
				return "", err
			}
			return line, nil
		case keyCancel:
			_ = renderer.finish(prompt, ed, secret)
			return "", context.Canceled
		case keyEOF:
			if len(ed.buf) == 0 {
				_ = renderer.finish(prompt, ed, secret)
				return "", io.EOF
			}
			ed.delete()
		case keyRune:
			ed.insert(k.r)
		case keyBackspace:
			ed.backspace()
		case keyDelete:
			ed.delete()
		case keyLeft:
			ed.left()
		case keyRight:
			ed.right()
		case keyHome:
			ed.home()
		case keyEnd:
			ed.end()
		case keyWordLeft:
			ed.wordLeft()
		case keyWordRight:
			ed.wordRight()
		case keyDeleteWord:
			ed.deleteWordLeft()
		case keyKillToStart:
			ed.killToStart()
		case keyKillToEnd:
			ed.killToEnd()
		}
		if err := renderer.draw(prompt, ed, secret, false); err != nil {
			return "", err
		}
	}
}
