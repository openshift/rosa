/*
Copyright (c) 2026 Red Hat, Inc.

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

package eligibility

import (
	"strconv"
	"strings"
)

// FormatHumanReadable returns an eligibility result rendered as formatted text.
func FormatHumanReadable(result *Result) string {
	var b strings.Builder
	blockerCount := result.BlockerCount()

	if result.Eligible {
		b.WriteString("Upgrade Eligibility:  ELIGIBLE\n")
		if len(result.AvailableUpgrades) > 0 {
			b.WriteString("  Available targets: " + strings.Join(result.AvailableUpgrades, ", ") + "\n")
		}
	} else {
		b.WriteString("Upgrade Eligibility:  BLOCKED \xe2\x80\x94 " + strconv.Itoa(blockerCount) + " issue(s)\n")
	}
	b.WriteString("\n")

	for _, f := range result.Findings {
		switch f.Severity {
		case SeverityBlocker:
			b.WriteString("  [BLOCKER] " + f.Summary + " (owner: " + string(f.Owner) + ")\n")
		case SeverityWarning:
			b.WriteString("  [WARNING] " + f.Summary + " (owner: " + string(f.Owner) + ")\n")
		case SeverityOK:
			b.WriteString("  [OK] " + f.Summary + "\n")
		}
		if f.Detail != "" {
			for _, line := range strings.Split(f.Detail, "\n") {
				b.WriteString("    " + line + "\n")
			}
		}
		if f.Action != "" {
			b.WriteString("    Action: " + f.Action + "\n")
		}
		b.WriteString("\n")
	}

	if len(result.Gates) > 0 {
		b.WriteString("  Version gates:\n")
		for _, g := range result.Gates {
			status := "acknowledged"
			if !g.Acknowledged {
				status = "NOT acknowledged"
			}
			stsTag := ""
			if g.STSOnly {
				stsTag = " [STS-only]"
			}
			b.WriteString("    - " + g.Description + " \xe2\x80\x94 " + status + stsTag + "\n")
		}
		b.WriteString("\n")
	}

	if !result.Eligible {
		b.WriteString("  Re-run after resolving blockers to verify eligibility.\n")
		b.WriteString("\n")
	}

	codes := result.ReasonCodes()
	ts := result.EvaluatedAt.Format("2006-01-02T15:04:05Z")
	if len(codes) > 0 {
		codeStrs := make([]string, len(codes))
		for i, c := range codes {
			codeStrs[i] = string(c)
		}
		b.WriteString("  Last evaluated: " + ts + "  [reason-codes: " + strings.Join(codeStrs, ", ") + "]\n")
	} else {
		b.WriteString("  Last evaluated: " + ts + "\n")
	}
	return b.String()
}
