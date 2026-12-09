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
	"fmt"
	"strings"
)

// PrintHumanReadable renders an eligibility result as formatted text to stdout.
func PrintHumanReadable(result *Result) {
	blockerCount := result.BlockerCount()

	if result.Eligible {
		fmt.Println("Upgrade Eligibility:  ELIGIBLE")
		if len(result.AvailableUpgrades) > 0 {
			fmt.Printf("  Available targets: %s\n", strings.Join(result.AvailableUpgrades, ", "))
		}
	} else {
		fmt.Printf("Upgrade Eligibility:  BLOCKED — %d issue(s)\n", blockerCount)
	}
	fmt.Println()

	for _, f := range result.Findings {
		switch f.Severity {
		case SeverityBlocker:
			fmt.Printf("  [BLOCKER] %s (owner: %s)\n", f.Summary, f.Owner)
		case SeverityWarning:
			fmt.Printf("  [WARNING] %s (owner: %s)\n", f.Summary, f.Owner)
		case SeverityOK:
			fmt.Printf("  [OK] %s\n", f.Summary)
		}
		if f.Detail != "" {
			for _, line := range strings.Split(f.Detail, "\n") {
				fmt.Printf("    %s\n", line)
			}
		}
		if f.Action != "" {
			fmt.Printf("    Action: %s\n", f.Action)
		}
		fmt.Println()
	}

	if len(result.Gates) > 0 {
		fmt.Println("  Version gates:")
		for _, g := range result.Gates {
			status := "acknowledged"
			if !g.Acknowledged {
				status = "NOT acknowledged"
			}
			stsTag := ""
			if g.STSOnly {
				stsTag = " [STS-only]"
			}
			fmt.Printf("    - %s — %s%s\n", g.Description, status, stsTag)
		}
		fmt.Println()
	}

	if !result.Eligible {
		fmt.Println("  Re-run after resolving blockers to verify eligibility.")
		fmt.Println()
	}

	codes := result.ReasonCodes()
	if len(codes) > 0 {
		codeStrs := make([]string, len(codes))
		for i, c := range codes {
			codeStrs[i] = string(c)
		}
		fmt.Printf("  Last evaluated: %s  [reason-codes: %s]\n",
			result.EvaluatedAt.Format("2006-01-02T15:04:05Z"), strings.Join(codeStrs, ", "))
	} else {
		fmt.Printf("  Last evaluated: %s\n", result.EvaluatedAt.Format("2006-01-02T15:04:05Z"))
	}
}
