package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func sample(t *testing.T, status string, events string) report {
	t.Helper()
	var p pod
	var e []event
	input := "{\"metadata\":{\"name\":\"web\",\"uid\":\"new\",\"namespace\":\"shop\"},\"spec\":{\"containers\":[{\"name\":\"web\",\"resources\":{\"limits\":{\"memory\":\"128Mi\"}}}]},\"status\":" + status + "}"
	if err := json.Unmarshal([]byte(input), &p); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(events), &e); err != nil {
		t.Fatal(err)
	}
	return diagnose(p, e)
}

func TestCrashEvidence(t *testing.T) {
	r := sample(t, `{"phase":"Running","containerStatuses":[{"name":"web","restartCount":4,"state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]}`, "[]")
	text := strings.Join(r.Evidence, " ")
	for _, v := range []string{"CrashLoopBackOff", "previous exit: OOMKilled", "128Mi", "restarts 4"} {
		if !strings.Contains(text, v) {
			t.Error(text)
		}
	}
}

func TestExit137AloneIsNotOOM(t *testing.T) {
	r := sample(t, `{"containerStatuses":[{"name":"web","state":{"terminated":{"reason":"Error","exitCode":137}}}]}`, "[]")
	if strings.Contains(strings.Join(r.Evidence, " "), "OOM") {
		t.Fatal(r)
	}
}

func TestInitPull(t *testing.T) {
	r := sample(t, `{"phase":"Pending","initContainerStatuses":[{"name":"seed","state":{"waiting":{"reason":"ErrImagePull"}}}]}`, "[]")
	if !strings.Contains(r.Evidence[0], "seed waiting: ErrImagePull") || len(r.Next) != 1 {
		t.Fatal(r)
	}
}

func TestScheduling(t *testing.T) {
	r := sample(t, `{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","message":"node affinity/selector"}]}`, `[
 {"involvedObject":{"uid":"new"},"reason":"FailedScheduling","message":"node affinity/selector"},
 {"involvedObject":{"uid":"new"},"source":{"component":"karpenter"},"reason":"FailedScheduling","message":"incompatible NodePool","lastTimestamp":"2026-01-02T02:03:04Z"},
 {"involvedObject":{"uid":"new"},"reportingComponent":"karpenter","reason":"FailedScheduling","message":"stale","lastTimestamp":"2026-01-01T02:03:04Z"},
 {"involvedObject":{"uid":"old"},"reason":"FailedMount","message":"wrong Pod"}
 ]`)
	if len(r.Evidence) != 2 || !strings.Contains(r.Evidence[1], "incompatible NodePool") || len(r.Next) != 2 {
		t.Fatal(r)
	}
}

func TestReadyIgnoresPriorWarning(t *testing.T) {
	r := sample(t, `{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}`, `[{"involvedObject":{"uid":"new"},"reason":"FailedMount"}]`)
	if len(r.Evidence) > 0 || !r.Current.Ready {
		t.Fatal(r)
	}
}

func TestCompare(t *testing.T) {
	r := sample(t, `{"phase":"Running","containerStatuses":[{"name":"web","restartCount":4}]}`, "[]")
	old := r.Current
	old.Restarts = map[string]int{"web": 2}
	if err := r.compare(old); err != nil || !strings.Contains(strings.Join(r.Changes, " "), "2 -> 4") {
		t.Fatal(r)
	}
	r.Changes = nil
	old.UID = "old"
	if err := r.compare(old); err != nil || !strings.Contains(r.Changes[0], "UID changed") || len(r.Changes) != 2 {
		t.Fatal(r)
	}
	old.Namespace = "another"
	if err := r.compare(old); err == nil {
		t.Fatal("unrelated Pod accepted")
	}
}

func TestSafeText(t *testing.T) {
	if strings.ContainsAny(clean("example\x1b[31m\n"), "\x1b\n") {
		t.Fatal("terminal controls retained")
	}
}
