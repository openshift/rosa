/*
Copyright (c) 2025 Red Hat, Inc.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package status holds the shared Observer contract and event types a
// workflow uses to report non-blocking, in-flight information (progress and
// warnings) to its caller, without printing to a terminal and without
// affecting --output json/yaml. It has no dependencies of its own, so any
// core workflow package can import it. See
// guidelines/progress-warning-contracts.md.
package status

// Code identifies a specific, stable step or condition a workflow reports.
// Workflow packages declare their own Code constants next to the workflow
// that emits them; pkg/status keeps no central registry. Convention:
// "<package>.<kebab-case-step>", e.g. "iamserviceaccount.ensured-role", so
// codes stay readable across workflows without requiring central
// coordination to add one.
type Code string

// ProgressEvent reports that a workflow has reached a specific step. Code
// is a stable key a non-CLI consumer can switch on; Message is the
// human-readable form a CLI renders as-is.
type ProgressEvent struct {
	Code    Code
	Message string
}

// Warning reports a non-blocking condition a workflow encountered while still
// completing successfully. A Warning reported through Observer must also
// be appended to the workflow's Result, so --output json/yaml is identical
// whether or not an Observer was wired up.
type Warning struct {
	Code    Code
	Message string
}

// Observer receives a workflow's progress and warning events. It never
// carries success or failure: that stays the ordinary (Result, error)
// return value every workflow function already uses. Workflow functions
// take Observer as a required parameter, the same way they take a Client
// interface; a caller that wants no events passes Discard.
type Observer interface {
	Progress(ProgressEvent)
	Warn(Warning)
}

// Discard is an Observer that ignores every event.
var Discard Observer = discardObserver{}

type discardObserver struct{}

func (discardObserver) Progress(ProgressEvent) {}
func (discardObserver) Warn(Warning)           {}

// FuncObserver adapts two plain functions into an Observer, the same way
// http.HandlerFunc adapts a function into an http.Handler. A nil field
// behaves like Discard for that event kind. Useful for a CLI-layer adapter
// and for tests that only care about one kind of event.
type FuncObserver struct {
	OnProgress func(ProgressEvent)
	OnWarn     func(Warning)
}

func (f FuncObserver) Progress(e ProgressEvent) {
	if f.OnProgress != nil {
		f.OnProgress(e)
	}
}

func (f FuncObserver) Warn(w Warning) {
	if f.OnWarn != nil {
		f.OnWarn(w)
	}
}
