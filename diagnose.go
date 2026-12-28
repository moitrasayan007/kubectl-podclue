package main

import (
	"fmt"
	"strings"
	"time"
)

type termination struct {
	Reason   string
	ExitCode int
}
type state struct {
	Waiting    *struct{ Reason string }
	Terminated *termination
}
type container struct {
	Name             string
	Ready            bool
	RestartCount     int
	State, LastState state
}
type pod struct {
	Kind     string
	Metadata struct{ Name, Namespace, UID, DeletionTimestamp string }
	Spec     struct {
		Containers, InitContainers []struct {
			Name      string
			Resources struct{ Limits map[string]string }
		}
	}
	Status struct {
		Phase, Reason                            string
		Conditions                               []struct{ Type, Status, Reason, Message string }
		InitContainerStatuses, ContainerStatuses []container
	}
}
type event struct {
	InvolvedObject                                           struct{ UID string }
	Reason, Message, ReportingComponent, ReportingController string
	Source                                                   struct{ Component string }
	LastTimestamp, EventTime                                 time.Time
	Series                                                   struct{ LastObservedTime time.Time }
	Metadata                                                 struct{ CreationTimestamp time.Time }
}

func (e event) timestamp() time.Time {
	for _, v := range []time.Time{e.Series.LastObservedTime, e.LastTimestamp, e.EventTime, e.Metadata.CreationTimestamp} {
		if !v.IsZero() {
			return v
		}
	}
	return time.Time{}
}

// Snapshots deliberately exclude raw API objects, event text and container environment.
type snapshot struct {
	Namespace, Name, UID, Phase string
	Ready                       bool
	Restarts                    map[string]int
}
type report struct {
	Current                 snapshot
	Changes, Evidence, Next []string
}

func (r *report) advise(s string) {
	for _, v := range r.Next {
		if v == s {
			return
		}
	}
	r.Next = append(r.Next, s)
}
func diagnose(p pod, events []event) report {
	s := p.Status
	r := report{Current: snapshot{p.Metadata.Namespace, p.Metadata.Name, p.Metadata.UID, s.Phase, false, map[string]int{}}}
	limits := map[string]string{}
	for _, c := range append(p.Spec.InitContainers, p.Spec.Containers...) {
		limits[c.Name] = c.Resources.Limits["memory"]
	}
	blocked := false
	var schedulingMessage string
	for _, c := range s.Conditions {
		switch c.Type {
		case "Ready":
			r.Current.Ready = c.Status == "True"
		case "PodScheduled":
			if c.Status == "False" {
				blocked = true
				r.Evidence = append(r.Evidence, "PodScheduled=False "+c.Reason+" "+c.Message)
				schedulingMessage = c.Message
				switch {
				case strings.Contains(c.Message, "node affinity/selector"):
					r.advise("Compare nodeSelector and required node affinity with node labels.")
				case strings.Contains(c.Message, "Insufficient"):
					r.advise("Compare resource requests with allocatable capacity and existing reservations.")
				default:
					r.advise("Check resource requests, node affinity, taints and PVC binding against the scheduler message.")
				}
			}
		}
	}
	if p.Metadata.DeletionTimestamp != "" {
		r.Current.Phase = "Terminating"
		r.Current.Ready = false
	}
	if s.Reason != "" {
		r.Evidence = append(r.Evidence, "Pod reason: "+s.Reason)
	}
	for _, c := range append(s.InitContainerStatuses, s.ContainerStatuses...) {
		r.Current.Restarts[c.Name] = c.RestartCount
		if c.State.Waiting != nil {
			reason := c.State.Waiting.Reason
			r.Evidence = append(r.Evidence, fmt.Sprintf("%s waiting: %s (restarts %d)", c.Name, reason, c.RestartCount))
			switch reason {
			case "CrashLoopBackOff":
				r.advise("Inspect previous logs for " + c.Name + " and check startup and liveness probes.")
			case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
				r.advise("Verify image name, tag, registry access and imagePullSecrets.")
			case "CreateContainerConfigError":
				r.advise("Check referenced Secrets and ConfigMaps in the Pod namespace.")
			}
		}
		t, when := c.State.Terminated, "terminated"
		if t == nil {
			t, when = c.LastState.Terminated, "previous exit"
		}
		if t != nil && (t.ExitCode != 0 || t.Reason == "OOMKilled") {
			msg := fmt.Sprintf("%s %s: %s (exit %d)", c.Name, when, t.Reason, t.ExitCode)
			if t.Reason == "OOMKilled" {
				if limit := limits[c.Name]; limit != "" {
					msg += "; memory limit " + limit
				}
				r.advise("Compare peak memory usage with the container limit and check node memory pressure.")
			}
			r.Evidence = append(r.Evidence, msg)
		}
	}
	// An old provisioning warning is not evidence of a current scheduling failure.
	if blocked || (!r.Current.Ready && (s.Phase == "Pending" || s.Phase == "Running")) {
		latest := map[string]event{}
		for _, e := range events {
			if e.InvolvedObject.UID != p.Metadata.UID || p.Metadata.UID == "" {
				continue
			}
			key := e.Reason
			src := strings.ToLower(e.Source.Component + " " + e.ReportingComponent + " " + e.ReportingController)
			if strings.Contains(src, "karpenter") && blocked {
				key = "Karpenter"
			} else if key == "FailedScheduling" && (!blocked || e.Message == schedulingMessage) {
				continue
			}
			if old, ok := latest[key]; !ok || e.timestamp().After(old.timestamp()) {
				latest[key] = e
			}
		}
		for _, k := range []string{"FailedScheduling", "Karpenter", "FailedMount", "FailedAttachVolume", "FailedCreatePodSandBox", "Failed", "Unhealthy", "BackOff"} {
			if e, ok := latest[k]; ok {
				text := e.Reason + ": " + e.Message
				if k == "Karpenter" {
					text = "Karpenter " + text
					r.advise("Compare Pod constraints with NodePool requirements, limits and available instance types.")
				}
				r.Evidence = append(r.Evidence, "Event "+text)
			}
		}
	}
	if len(r.Evidence) == 0 && !r.Current.Ready && s.Phase != "Succeeded" {
		r.advise("No specific failure found. Check Pod conditions and recent events.")
	}
	return r
}
