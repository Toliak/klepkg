package configure

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type scriptedSource struct {
	bytes []byte
}

func (s *scriptedSource) readByte(ctx context.Context, timeout time.Duration) (byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	if len(s.bytes) == 0 {
		return 0, false, io.EOF
	}
	b := s.bytes[0]
	s.bytes = s.bytes[1:]
	return b, true, nil
}

func TestEditorCursorEditing(t *testing.T) {
	ed := &editor{}
	for _, r := range "ac" {
		ed.insert(r)
	}
	ed.left()
	ed.insert('b')
	if got := ed.String(); got != "abc" {
		t.Fatalf("insert at cursor = %q", got)
	}
	ed.home()
	if ed.pos != 0 {
		t.Fatalf("home pos = %d", ed.pos)
	}
	ed.delete()
	if got := ed.String(); got != "bc" {
		t.Fatalf("delete = %q", got)
	}
	ed.end()
	ed.backspace()
	if got := ed.String(); got != "b" {
		t.Fatalf("backspace = %q", got)
	}
	ed.home()
	ed.left()
	ed.backspace()
	ed.delete()
	if got := ed.String(); got != "" || ed.pos != 0 {
		t.Fatalf("boundary edits = %q pos=%d", got, ed.pos)
	}
	ed.insert('é')
	ed.insert('x')
	ed.backspace()
	if got := ed.String(); got != "é" || ed.pos != 1 {
		t.Fatalf("utf-8 edit = %q pos=%d", got, ed.pos)
	}
}

func TestEditorWordMovement(t *testing.T) {
	ed := &editor{buf: []rune("alpha beta-gamma"), pos: len([]rune("alpha beta-gamma"))}
	ed.wordLeft()
	if ed.pos != 11 {
		t.Fatalf("first wordLeft pos = %d", ed.pos)
	}
	ed.wordLeft()
	if ed.pos != 6 {
		t.Fatalf("second wordLeft pos = %d", ed.pos)
	}
	ed.wordLeft()
	if ed.pos != 0 {
		t.Fatalf("third wordLeft pos = %d", ed.pos)
	}
	ed.wordRight()
	if ed.pos != 5 {
		t.Fatalf("first wordRight pos = %d", ed.pos)
	}
	ed.wordRight()
	if ed.pos != 10 {
		t.Fatalf("second wordRight pos = %d", ed.pos)
	}
	ed.wordRight()
	if ed.pos != 16 {
		t.Fatalf("third wordRight pos = %d", ed.pos)
	}
}

func TestEditorWordDeletion(t *testing.T) {
	ed := &editor{buf: []rune("one  two three"), pos: len([]rune("one  two three"))}
	ed.deleteWordLeft()
	if got := ed.String(); got != "one  two " || ed.pos != 9 {
		t.Fatalf("deleteWordLeft = %q pos=%d", got, ed.pos)
	}
	ed.deleteWordLeft()
	if got := ed.String(); got != "one  " || ed.pos != 5 {
		t.Fatalf("second deleteWordLeft = %q pos=%d", got, ed.pos)
	}

	ed = &editor{buf: []rune("abcdef"), pos: 3}
	ed.killToStart()
	if got := ed.String(); got != "def" || ed.pos != 0 {
		t.Fatalf("killToStart = %q pos=%d", got, ed.pos)
	}
	ed = &editor{buf: []rune("abcdef"), pos: 3}
	ed.killToEnd()
	if got := ed.String(); got != "abc" || ed.pos != 3 {
		t.Fatalf("killToEnd = %q pos=%d", got, ed.pos)
	}
}

func TestKeyDecoderSequences(t *testing.T) {
	cases := []struct {
		name  string
		input []byte
		want  key
	}{
		{"alt-b", []byte{0x1b, 'b'}, key{kind: keyWordLeft}},
		{"alt-f", []byte{0x1b, 'f'}, key{kind: keyWordRight}},
		{"csi alt-left", []byte("\x1b[1;3D"), key{kind: keyWordLeft}},
		{"csi alt-right", []byte("\x1b[1;3C"), key{kind: keyWordRight}},
		{"left", []byte("\x1b[D"), key{kind: keyLeft}},
		{"right", []byte("\x1b[C"), key{kind: keyRight}},
		{"home", []byte("\x1b[H"), key{kind: keyHome}},
		{"end", []byte("\x1b[F"), key{kind: keyEnd}},
		{"home tilde", []byte("\x1b[1~"), key{kind: keyHome}},
		{"end tilde", []byte("\x1b[4~"), key{kind: keyEnd}},
		{"delete", []byte("\x1b[3~"), key{kind: keyDelete}},
		{"ss3 left", []byte("\x1bOD"), key{kind: keyLeft}},
		{"ss3 right", []byte("\x1bOC"), key{kind: keyRight}},
		{"ctrl-w", []byte{0x17}, key{kind: keyDeleteWord}},
		{"ctrl-u", []byte{0x15}, key{kind: keyKillToStart}},
		{"ctrl-k", []byte{0x0b}, key{kind: keyKillToEnd}},
		{"ctrl-h", []byte{0x08}, key{kind: keyBackspace}},
		{"del", []byte{0x7f}, key{kind: keyBackspace}},
		{"enter", []byte{'\r'}, key{kind: keyEnter}},
		{"ctrl-c", []byte{0x03}, key{kind: keyCancel}},
		{"ctrl-d", []byte{0x04}, key{kind: keyEOF}},
		{"utf-8", []byte("é"), key{kind: keyRune, r: 'é'}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := keyDecoder{src: &scriptedSource{bytes: append([]byte(nil), tc.input...)}}
			got, err := dec.next(context.Background())
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if got != tc.want {
				t.Fatalf("key = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestVisualPosition(t *testing.T) {
	cases := []struct {
		cols, width int
		row, col    int
	}{
		{0, 80, 0, 0},
		{79, 80, 0, 79},
		{80, 80, 0, 79},
		{81, 80, 1, 1},
		{160, 80, 1, 79},
		{161, 80, 2, 1},
	}
	for _, tc := range cases {
		row, col := visualPosition(tc.cols, tc.width)
		if row != tc.row || col != tc.col {
			t.Fatalf("visualPosition(%d, %d) = (%d, %d), want (%d, %d)", tc.cols, tc.width, row, col, tc.row, tc.col)
		}
	}
}

func TestLineRendererRedrawAndSecret(t *testing.T) {
	ed := &editor{buf: []rune("abc"), pos: 1}
	var out bytes.Buffer
	renderer := lineRenderer{output: &out, lastWidth: 80}
	if err := renderer.draw("P: ", ed, false, false); err != nil {
		t.Fatal(err)
	}
	want := "\r\x1b[J" + "P: abc" + "\r\x1b[4C"
	if out.String() != want {
		t.Fatalf("draw = %q, want %q", out.String(), want)
	}

	out.Reset()
	renderer = lineRenderer{output: &out, lastWidth: 80}
	if err := renderer.draw("Secret: ", ed, true, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "abc") {
		t.Fatalf("secret renderer exposed input: %q", out.String())
	}

	out.Reset()
	if err := renderer.finish("Secret: ", ed, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "\r\n") {
		t.Fatalf("finish did not emit newline: %q", out.String())
	}
}

type promptSignalWriter struct {
	once   sync.Once
	prompt chan struct{}
}

func (w *promptSignalWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.prompt) })
	return len(p), nil
}

func TestRunCancelWhileWaitingForInputLeavesConfig(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  A:\n    type: string\n")
	original := "schema: 1\nvalues:\n  app/A: old\n"
	writeFile(t, configPath(root), original)

	reader, writer := io.Pipe()
	defer writer.Close()
	output := &promptSignalWriter{prompt: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)
	go func() {
		result <- Run(Options{Context: ctx, Root: root, Input: reader, Output: output})
	}()

	select {
	case <-output.prompt:
	case <-time.After(2 * time.Second):
		t.Fatal("configure did not prompt")
	}
	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("configure did not return after cancellation")
	}
	_ = writer.Close()

	data, err := os.ReadFile(configPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("config changed after cancellation: %s", data)
	}
}

func TestRunCanceledBeforePromptWritesNothing(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  A:\n    type: string\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Run(Options{Context: ctx, Root: root, Input: strings.NewReader("x\n"), Output: io.Discard})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(configPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled configure wrote config: %v", err)
	}
}

func openPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	masterFd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx: %v", err)
	}
	if err := unix.IoctlSetPointerInt(masterFd, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(masterFd)
		t.Skipf("unlock pty: %v", err)
	}
	number, err := unix.IoctlGetInt(masterFd, unix.TIOCGPTN)
	if err != nil {
		unix.Close(masterFd)
		t.Skipf("get pty number: %v", err)
	}
	slaveName := fmt.Sprintf("/dev/pts/%d", number)
	slaveFd, err := unix.Open(slaveName, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		unix.Close(masterFd)
		t.Skipf("open %s: %v", slaveName, err)
	}
	master := os.NewFile(uintptr(masterFd), "/dev/ptmx")
	slave := os.NewFile(uintptr(slaveFd), slaveName)
	return master, slave
}

func readPTYUntil(t *testing.T, master *os.File, want string) {
	t.Helper()
	var got strings.Builder
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(got.String(), want) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for %q in pty output %q", want, got.String())
		}
		fds := []unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}
		ms := int(remaining / time.Millisecond)
		if ms > 100 {
			ms = 100
		}
		n, err := unix.Poll(fds, ms)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			t.Fatalf("poll pty: %v", err)
		}
		if n == 0 {
			continue
		}
		var buf [1024]byte
		nr, err := master.Read(buf[:])
		if err != nil {
			t.Fatalf("read pty: %v", err)
		}
		got.Write(buf[:nr])
	}
}

func TestTerminalLineEditingAndRestore(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  A:\n    type: string\n")
	master, slave := openPTY(t)
	defer master.Close()
	defer slave.Close()

	term, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	originalFlags := term.Lflag
	term.Lflag |= unix.ICANON | unix.ECHO | unix.ISIG
	if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, term); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 1)
	go func() {
		result <- Run(Options{
			Context: context.Background(),
			Root:    root,
			Input:   slave,
			Output:  slave,
		})
	}()

	readPTYUntil(t, master, "app/A:")
	if _, err := master.Write([]byte("foo bar\x1bb\x17\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("configure did not finish after enter")
	}

	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["app/A"] != "bar" {
		t.Fatalf("app/A = %q, want %q", values["app/A"], "bar")
	}

	after, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	const mask = unix.ICANON | unix.ECHO | unix.ISIG
	if after.Lflag&mask != originalFlags&mask {
		t.Fatalf("termios not restored: Lflag=%#x want mask from %#x", after.Lflag, originalFlags)
	}
}

func TestTerminalCancelRestoresAndWritesNothing(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  A:\n    type: string\n")
	master, slave := openPTY(t)
	defer master.Close()
	defer slave.Close()

	term, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	term.Lflag |= unix.ICANON | unix.ECHO | unix.ISIG
	if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, term); err != nil {
		t.Fatal(err)
	}
	originalFlags := term.Lflag

	result := make(chan error, 1)
	go func() {
		result <- Run(Options{
			Context: context.Background(),
			Root:    root,
			Input:   slave,
			Output:  slave,
		})
	}()

	readPTYUntil(t, master, "app/A:")
	if _, err := master.Write([]byte("abc\x03")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("configure did not finish after ctrl-c")
	}
	if _, err := os.Stat(configPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled configure wrote config: %v", err)
	}
	after, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	const mask = unix.ICANON | unix.ECHO | unix.ISIG
	if after.Lflag&mask != originalFlags&mask {
		t.Fatalf("termios not restored: Lflag=%#x want mask from %#x", after.Lflag, originalFlags)
	}
}
