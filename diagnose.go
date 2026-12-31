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
	previousLogs            []string // For terminal command suggestions only.
}

func (r *report) advise(s string) {
	for _, v := range r.Next {
		if v == s {
			return
		}
	}
	r.Next = append(r.Next, s)
}

func (r *report) adviseCrash(name string) {
	r.advise("Inspect previous logs for " + name + " and check startup and liveness probes.")
	r.previousLogs = append(r.previousLogs, name)
}

func (r *report) adviseMount(message string) {
	switch msg := strings.ToLower(message); {
	case strings.Contains(msg, "configmap"):
		r.advise("Check the mounted ConfigMap name and keys in the Pod namespace.")
	case strings.Contains(msg, "secret"):
		r.advise("Check the mounted Secret name and keys in the Pod namespace.")
	case strings.Contains(msg, "persistentvolumeclaim"), strings.Contains(msg, "pvc"):
		r.advise("Check that the PVC exists and is Bound, then inspect its volume and CSI driver events.")
	default:
		r.advise("Check referenced ConfigMaps, Secrets and PVCs in the Pod namespace, then inspect CSI driver events.")
	}
}

// The kubelet can report a terminated container with a restart BackOff event
// instead of a waiting container with reason CrashLoopBackOff.
func restartBackoff(events []event, uid, name string) bool {
	for _, e := range events {
		if uid == "" || e.InvolvedObject.UID != uid || e.Reason != "BackOff" {
			continue
		}
		_, rest, found := strings.Cut(e.Message, "restarting failed container ")
		if found && (rest == name || strings.HasPrefix(rest, name+" ")) {
			return true
		}
	}
	return false
}

// Detailed pull errors and generic retries share the kubelet's Failed reason.
// Track them independently so a newer "Error: ImagePullBackOff" cannot hide
// why the registry request failed.
func pullDetail(e event) bool {
	msg := strings.ToLower(e.Message)
	return e.Reason == "Failed" && (strings.Contains(msg, "failed to pull image") ||
		strings.Contains(msg, "failed to pull and unpack image") ||
		strings.Contains(msg, "failed to resolve reference") ||
		strings.Contains(msg, "pull access denied"))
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
				r.adviseCrash(c.Name)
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
			if !r.Current.Ready && c.State.Terminated != nil &&
				(s.Phase == "Running" || s.Phase == "Pending") &&
				(c.RestartCount > 0 || restartBackoff(events, p.Metadata.UID, c.Name)) {
				r.adviseCrash(c.Name)
			}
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
			} else if pullDetail(e) {
				key = "ImagePullDetail"
			} else if key == "FailedScheduling" && (!blocked || e.Message == schedulingMessage) {
				continue
			}
			if old, ok := latest[key]; !ok || e.timestamp().After(old.timestamp()) {
				latest[key] = e
			}
		}
		for _, k := range []string{"FailedScheduling", "Karpenter", "FailedMount", "FailedAttachVolume", "FailedCreatePodSandBox", "ImagePullDetail", "Failed", "Unhealthy", "BackOff"} {
			if e, ok := latest[k]; ok {
				text := e.Reason + ": " + e.Message
				switch k {
				case "Karpenter":
					text = "Karpenter " + text
					r.advise("Compare Pod constraints with NodePool requirements, limits and available instance types.")
				case "FailedMount":
					r.adviseMount(e.Message)
				case "ImagePullDetail":
					r.advise("Verify image name, tag, registry access and imagePullSecrets.")
				case "Failed":
					if _, detailed := latest["ImagePullDetail"]; detailed &&
						(e.Message == "Error: ImagePullBackOff" || e.Message == "Error: ErrImagePull") {
						continue
					}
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
