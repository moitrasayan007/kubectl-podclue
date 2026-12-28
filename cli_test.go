package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX stub")
	}
	dir := t.TempDir()
	stub := `#!/bin/sh
case "$*" in
 "--namespace=shop --context=lab get pod web --request-timeout=12s -o json")
 echo '{"kind":"Pod","metadata":{"name":"web","namespace":"shop","uid":"uid1"},"spec":{"containers":[{"env":[{"name":"KEY","value":"do-not-save"}]}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}';;
 "--namespace=shop --context=lab get events --field-selector=involvedObject.uid=uid1,type=Warning --request-timeout=12s -o json")
 echo denied >&2
 echo called > "$MARKER"
 exit 1;;
 *) exit 42;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MARKER", filepath.Join(dir, "marker"))
	path := filepath.Join(dir, "snapshot.json")
	args := []string{"web", "-n", "shop", "--context", "lab", "--save", path}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(os.Getenv("MARKER")); err != nil {
		t.Fatal("missing UID selector")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("snapshot is missing or readable by other users")
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "do-not-save") {
		t.Fatal("snapshot data")
	}
	if err := run([]string{"--context", "lab", "-n", "shop", "--since", path, "--json", "web"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"web", "-n", "shop", "--context", "lab", "--save", path}); !errors.Is(err, os.ErrExist) {
		t.Fatal("snapshot overwrite was not blocked", err)
	}
}

func TestRejectInvalidName(t *testing.T) {
	for _, args := range [][]string{{}, {"pod/web"}, {"web", "other"}, {"--", "--all-namespaces"}} {
		if run(args) == nil {
			t.Fatal(args)
		}
	}
}
