package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
)

type prompter struct {
	in       io.Reader
	out      io.Writer
	terminal bool
}

func defaultPrompter() prompter {
	return prompter{in: os.Stdin, out: os.Stdout, terminal: stdinIsTerminal()}
}

func (p prompter) yesNo(question, hint string, defaultYes bool) bool {
	fmt.Fprint(p.out, question)
	if !p.terminal {
		fmt.Fprintln(p.out, "no (stdin is not a terminal)")
		if hint != "" {
			fmt.Fprintf(p.out, "  %s\n", hint)
		}
		return false
	}
	answer, _ := bufio.NewReader(p.in).ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))
	if answer == "y" || answer == "yes" {
		return true
	}
	return answer == "" && defaultYes
}

func (p prompter) line(question string) (answer string, ok bool) {
	fmt.Fprint(p.out, question)
	if !p.terminal {
		fmt.Fprintln(p.out)
		return "", false
	}
	line, _ := bufio.NewReader(p.in).ReadString('\n')
	return strings.TrimSpace(strings.ToLower(line)), true
}

// Git Bash on Windows hands a Go program a Cygwin pty, which Windows reports
// as a pipe, so it needs the second check.
func stdinIsTerminal() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}
