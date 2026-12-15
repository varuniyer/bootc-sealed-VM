package machine

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// terminalAnswer answers each ReadTerminalLine in place of /dev/tty once UseTerminal installs it.
var terminalAnswer func(label string, echo bool) (string, string)

// ReadTerminalLine prints label and ": " on /dev/tty and returns the next line typed there, echoed
// unless echo is false. A signal ends the call at once with the terminal's state restored, and the
// read it started blocks until the program exits.
func ReadTerminalLine(label string, echo bool) (string, string) {
	if terminalAnswer != nil {
		return terminalAnswer(label, echo)
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", err.Error()
	}
	state, err := term.GetState(int(tty.Fd()))
	if err != nil {
		tty.Close()
		return "", err.Error()
	}
	type result struct {
		line string
		err  error
	}
	fmt.Fprintf(tty, "%s: ", label)
	results := make(chan result, 1)
	go func() {
		if !echo {
			line, err := term.ReadPassword(int(tty.Fd()))
			fmt.Fprintln(tty)
			results <- result{string(line), err}
			return
		}
		// A terminal in canonical mode returns at most one line to each read, so the reader keeps
		// nothing typed after the line.
		line, err := bufio.NewReader(tty).ReadString('\n')
		results <- result{strings.TrimSuffix(line, "\n"), err}
	}()
	select {
	case <-signalContext.Done():
		term.Restore(int(tty.Fd()), state)
		fmt.Fprintln(tty)
		return "", signalContext.Err().Error()
	case typed := <-results:
		tty.Close()
		if typed.err != nil {
			return "", typed.err.Error()
		}
		return typed.line, ""
	}
}

// WriteTerminal writes text and a newline to /dev/tty, and fails when the write does. Once
// UseTerminal installs an answer, it writes nothing.
func WriteTerminal(text string) bool {
	if terminalAnswer != nil {
		return true
	}
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_, err = fmt.Fprintln(tty, text)
	return tty.Close() == nil && err == nil
}

// UseTerminal has answer return each line that ReadTerminalLine would read from /dev/tty, as a test
// answers the prompts.
func UseTerminal(answer func(label string, echo bool) (string, string)) {
	terminalAnswer = answer
}

// stdinLines reads standard input for ReadStdinLine, which keeps what it read past a line for the
// next call.
var stdinLines = bufio.NewReader(os.Stdin)

// ReadStdinLine returns the next line of standard input without its newline, or what remains at
// the end of the input, and fails when the read does.
func ReadStdinLine() (string, bool) {
	line, err := stdinLines.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false
	}
	return strings.TrimSuffix(line, "\n"), true
}
