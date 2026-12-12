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

package reporter

import "github.com/openshift/rosa/pkg/status"

// NewObserver returns a status.Observer that renders a workflow's progress
// and warning events through the given Logger: Progress becomes Infof,
// Warn becomes Warnf. status.Code is not rendered. It exists for consumers
// that want a stable key instead of parsing Message. See
// guidelines/progress-warning-contracts.md.
func NewObserver(r Logger) status.Observer {
	return status.FuncObserver{
		OnProgress: func(e status.ProgressEvent) { r.Infof("%s", e.Message) },
		OnWarn:     func(w status.Warning) { r.Warnf("%s", w.Message) },
	}
}
