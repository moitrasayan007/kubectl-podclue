package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

func printReport(out *os.File, r report, context, mode string) error {
	fd := int(out.Fd())
	tty := term.IsTerminal(fd)
	width := 0
	if tty {
		width, _, _ = term.GetSize(fd)
	}
	color := mode == "always" || (mode == "auto" && tty && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb")
	_, err := fmt.Fprint(out, render(r, context, width, color))
	return err
}

// Keep the label meaningful on monochrome terminals and in redirected output.
func badge(c snapshot) (string, string) {
	switch {
	case c.Phase == "Succeeded":
		return "COMPLETE", "32"
	case c.Phase == "Terminating":
		return "TERMINATING", "33"
	case c.Phase == "Failed":
		return "FAILED", "31"
	case c.Ready:
		return "READY", "32"
	case c.Phase == "Pending":
		return "PENDING", "33"
	default:
		return "NOT READY", "31"
	}
}

func render(r report, context string, width int, color bool) string {
	style := func(code, text string) string {
		if !color {
			return text
		}
		return "\033[" + code + "m" + text + "\033[0m"
	}
	c := r.Current
	label, tone := badge(c)
	restarts := 0
	for _, n := range c.Restarts {
		restarts += n
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s  %s\n", style("1;"+tone, "["+label+"]"), style("1", clean(c.Namespace+"/"+c.Name)))
	fmt.Fprintf(&out, "Phase %s  |  Ready %t  |  Restarts %d\n", clean(c.Phase), c.Ready, restarts)

	section := func(title, code string, lines []string) {
		if len(lines) == 0 {
			return
		}
		fmt.Fprintln(&out, "\n"+style("1;"+code, title))
		for _, line := range lines {
			fmt.Fprintln(&out, "  - "+wrap(clean(line), width-4))
		}
	}
	section("Changes", "35", r.Changes)
	section("Evidence", tone, r.Evidence)
	section("Next steps", "36", r.Next)
	if cmds := commands(r, context); len(cmds) > 0 {
		fmt.Fprintln(&out, "\n"+style("1;36", "Try"))
		for _, cmd := range cmds {
			fmt.Fprintln(&out, "  "+style("36", cmd))
		}
	}
	return out.String()
}

// Wrap prose only. Leave commands and individual tokens intact for copying.
func wrap(line string, width int) string {
	if width < 20 || utf8.RuneCountInString(line) <= width {
		return line
	}
	var out strings.Builder
	column := 0
	for _, word := range strings.Fields(line) {
		n := utf8.RuneCountInString(word)
		if column > 0 && column+1+n > width {
			out.WriteString("\n    ")
			column = 0
		}
		if column > 0 {
			out.WriteByte(' ')
			column++
		}
		out.WriteString(word)
		column += n
	}
	return out.String()
}

// Do not interpolate event messages, arbitrary context strings or snapshot
// contents into shell suggestions. No suggested command is executed.
var commandArg = regexp.MustCompile(`^[a-zA-Z0-9_./:@+][a-zA-Z0-9_./:@+-]*$`)

func commands(r report, context string) []string {
	c := r.Current
	if c.Ready || c.Phase == "Succeeded" || c.Phase == "Terminating" ||
		!commandArg.MatchString(c.Name) || !commandArg.MatchString(c.Namespace) {
		return nil
	}
	base := "kubectl"
	if context != "" {
		if !commandArg.MatchString(context) {
			return nil
		}
		base += " --context " + context
	}
	base += " -n " + c.Namespace
	var lines []string
	for _, name := range r.previousLogs {
		if commandArg.MatchString(name) {
			lines = append(lines, base+" logs "+c.Name+" -c "+name+" --previous")
		}
	}
	if len(lines) == 0 {
		lines = append(lines, base+" describe pod "+c.Name)
	}
	return lines
}
