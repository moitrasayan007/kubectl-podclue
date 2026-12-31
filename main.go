package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const version = "v0.2.0"

func (r *report) compare(prev snapshot) error {
	cur := r.Current
	if prev.Name != cur.Name || prev.Namespace != cur.Namespace || prev.UID == "" {
		return errors.New("baseline must identify the same namespace and Pod name")
	}
	if prev.UID != cur.UID {
		r.Changes = append(r.Changes, "Pod UID changed. Different Pod; restart counts are not comparable.")
	}
	r.Changes = append(r.Changes, fmt.Sprintf("%s (ready=%t) -> %s (ready=%t)", prev.Phase, prev.Ready, cur.Phase, cur.Ready))
	if prev.UID == cur.UID {
		var lines []string
		for k, n := range cur.Restarts {
			if old, ok := prev.Restarts[k]; ok && n != old {
				lines = append(lines, fmt.Sprintf("%s restarts: %d -> %d", k, old, n))
			}
		}
		sort.Strings(lines)
		r.Changes = append(r.Changes, lines...)
	}
	return nil
}

func clean(s string) string {
	return strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return ' '
		}
		return c
	}, s)
}
func get(args []string, v any) error {
	cmd := exec.Command("kubectl", append(args, "--request-timeout=12s", "-o", "json")...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("kubectl: %w: %s", err, clean(stderr.String()))
	}
	return json.Unmarshal(b, v)
}
func run(argv []string) error {
	f := flag.NewFlagSet("podclue", flag.ContinueOnError)
	ns := f.String("n", "", "namespace (default: current)")
	f.StringVar(ns, "namespace", "", "namespace")
	ctx := f.String("context", "", "kubeconfig context")
	save := f.String("save", "", "write a new compact snapshot file")
	baseline := f.String("since", "", "compare with a saved snapshot")
	color := f.String("color", "auto", "terminal colors: auto, always or never")
	showVersion := f.Bool("version", false, "print Podclue version")
	asJSON := f.Bool("json", false, "print machine-readable JSON")
	f.Usage = func() {
		fmt.Fprintln(f.Output(), "Usage: kubectl podclue [options] POD\n       kubectl podclue POD [options]")
		f.PrintDefaults()
	}
	if len(argv) > 0 && !strings.HasPrefix(argv[0], "-") {
		argv = append(argv[1:], argv[0])
	}
	if err := f.Parse(argv); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println("kubectl-podclue", version)
		return nil
	}
	if *color != "auto" && *color != "always" && *color != "never" {
		return errors.New("--color requires auto, always or never")
	}
	if f.NArg() != 1 || !regexp.MustCompile("^[a-z0-9][a-z0-9.-]*$").MatchString(f.Arg(0)) {
		return errors.New("expected a Pod name; see --help")
	}
	flags := []string{}
	if *ns != "" {
		flags = append(flags, "--namespace="+*ns)
	}
	if *ctx != "" {
		flags = append(flags, "--context="+*ctx)
	}
	var p pod
	if err := get(append(flags, "get", "pod", f.Arg(0)), &p); err != nil {
		return err
	}
	if p.Kind != "Pod" || p.Metadata.UID == "" {
		return errors.New("expected Pod with UID")
	}
	var ev struct{ Items []event }
	if err := get(append(flags, "get", "events", "--field-selector=involvedObject.uid="+p.Metadata.UID+",type=Warning"), &ev); err != nil {
		fmt.Fprintln(os.Stderr, "Warning: events unavailable; using Pod status only:", err)
	}
	r := diagnose(p, ev.Items)
	if *baseline != "" {
		var prev snapshot
		data, err := os.ReadFile(*baseline)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &prev); err != nil {
			return err
		}
		if err = r.compare(prev); err != nil {
			return err
		}
	}
	if *save != "" {
		file, err := os.OpenFile(*save, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		err = json.NewEncoder(file).Encode(r.Current)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	return printReport(os.Stdout, r, *ctx, *color)
}
func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "podclue:", err)
		os.Exit(1)
	}
}
