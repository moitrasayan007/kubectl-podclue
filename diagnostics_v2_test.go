package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPullDetailSurvivesBackoff(t *testing.T) {
	const status = `{"phase":"Pending","containerStatuses":[{"name":"web","state":{"waiting":{"reason":"ImagePullBackOff"}}}]}`
	events := []string{
		`{"involvedObject":{"uid":"new"},"reason":"Failed","message":"Failed to pull image app: stale cause","lastTimestamp":"2026-01-01T00:00:00Z"}`,
		`{"involvedObject":{"uid":"new"},"reason":"Failed","message":"Failed to pull image app: connection refused","series":{"lastObservedTime":"2026-01-02T00:00:00Z"}}`,
		`{"involvedObject":{"uid":"new"},"reason":"Failed","message":"Error: ImagePullBackOff","lastTimestamp":"2026-01-03T00:00:00Z"}`,
		`{"involvedObject":{"uid":"old"},"reason":"Failed","message":"Failed to pull image app: unrelated","lastTimestamp":"2026-01-04T00:00:00Z"}`,
	}
	for range 2 {
		r := sample(t, status, "["+strings.Join(events, ",")+"]")
		if len(r.Evidence) != 2 || !strings.Contains(r.Evidence[1], "connection refused") || len(r.Next) != 1 {
			t.Fatal(r)
		}
		events[0], events[1], events[2] = events[2], events[0], events[1]
	}
}

func TestMountAdvice(t *testing.T) {
	for _, tc := range []struct{ msg, want string }{
		{"MountVolume.SetUp failed: configmap missing", "ConfigMap name"},
		{"secret not found", "Secret name"},
		{"persistentvolumeclaim unavailable", "PVC exists"},
		{"timed out waiting for volumes", "ConfigMaps, Secrets and PVCs"},
	} {
		r := sample(t, `{"phase":"Pending"}`, `[{"involvedObject":{"uid":"new"},"reason":"FailedMount","message":"`+tc.msg+`"}]`)
		if len(r.Next) != 1 || !strings.Contains(r.Next[0], tc.want) {
			t.Errorf("%s: %v", tc.msg, r.Next)
		}
	}
}

func TestTerminatedBackoff(t *testing.T) {
	const event = `[{"involvedObject":{"uid":"new"},"reason":"BackOff","message":"Back-off restarting failed container setup in pod web"}]`
	const init = `{"phase":"Pending","initContainerStatuses":[{"name":"setup","state":{"terminated":{"reason":"Error","exitCode":17}}}]}`
	for _, tc := range []struct {
		status, events string
		want           bool
	}{
		{init, event, true},
		{strings.Replace(init, `"name":"setup"`, `"name":"setup","restartCount":3`, 1), "[]", true},
		{init, strings.Replace(event, "new", "old", 1), false},
		{init, strings.Replace(event, "setup", "setup-two", 1), false},
		{init, strings.Replace(event, "restarting failed container", "pulling image", 1), false},
		{strings.Replace(init, "Pending", "Failed", 1), event, false},
		{strings.Replace(init, "17", "0", 1), event, false},
	} {
		r := sample(t, tc.status, tc.events)
		got := strings.Contains(strings.Join(r.Next, " "), "previous logs for setup")
		if got != tc.want {
			t.Errorf("%s %s: %v", tc.status, tc.events, r)
		}
	}
}

func TestTerminalReport(t *testing.T) {
	r := sample(t, `{"phase":"Running","containerStatuses":[{"name":"web","restartCount":4,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}`, "[]")
	r.Changes = []string{"previous\nunsafe\x1b[2J"}
	text := render(r, "lab", 80, false)
	for _, snippet := range []string{"[NOT READY]  shop/web", "Restarts 4", "Changes", "Evidence", "Next steps", "kubectl --context lab -n shop logs web -c web --previous"} {
		if !strings.Contains(text, snippet) {
			t.Errorf("missing %q: %s", snippet, text)
		}
	}
	if strings.ContainsAny(text, "\x1b") || strings.Contains(text, "previous\nunsafe") {
		t.Fatal(text)
	}
	if !strings.Contains(render(r, "", 80, true), "\x1b[1;31m[NOT READY]") {
		t.Fatal("missing red badge")
	}
	if cmds := commands(r, "bad $(id)"); len(cmds) != 0 {
		t.Fatal(cmds)
	}
	if !strings.Contains(render(r, "", 38, false), "\n    ") {
		t.Fatal("expected wrapping")
	}
	b, err := json.Marshal(r)
	var fields map[string]any
	if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) != 4 || strings.Contains(string(b), "kubectl") {
		t.Fatal(string(b))
	}
}

func TestStatusBadges(t *testing.T) {
	for _, tc := range []struct {
		phase string
		ready bool
		label string
	}{
		{"Succeeded", false, "COMPLETE"}, {"Terminating", false, "TERMINATING"}, {"Failed", false, "FAILED"},
		{"Running", true, "READY"}, {"Pending", false, "PENDING"}, {"Running", false, "NOT READY"},
	} {
		s := snapshot{Phase: tc.phase, Ready: tc.ready}
		if label, _ := badge(s); label != tc.label {
			t.Errorf("%v: %s", s, label)
		}
	}
	if run([]string{"--color=invalid", "web"}) == nil {
		t.Fatal("accepted invalid color mode")
	}
}
