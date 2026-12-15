// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package userrole

import (
	"bytes"
	"fmt"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/reporter"
)

func TestUserRole(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Create user role suite")
}

// fakeReporter writes info messages to the same buffer as the commands, using
// the plain-text prefix of the real reporter, so tests can assert the exact
// combined output and its ordering.
type fakeReporter struct {
	terminal bool
	output   *bytes.Buffer
}

var _ reporter.Logger = &fakeReporter{}

func (f *fakeReporter) Debugf(_ string, _ ...any) {}
func (f *fakeReporter) Infof(format string, args ...any) {
	_, _ = fmt.Fprintf(f.output, "INFO: "+format+"\n", args...)
}
func (f *fakeReporter) Warnf(_ string, _ ...any) {}
func (f *fakeReporter) Errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
func (f *fakeReporter) IsTerminal() bool { return f.terminal }

var _ = Describe("printManualModeCommands", func() {
	var (
		output   *bytes.Buffer
		commands string
	)

	BeforeEach(func() {
		output = &bytes.Buffer{}
		commands = buildCommands(aws.DefaultPrefix, "", "test-user", &aws.Creator{
			AccountID: "123456789012",
			Partition: "aws",
		}, "production", "")
		Expect(commands).To(ContainSubstring("aws iam create-role"))
		Expect(commands).To(ContainSubstring(
			"rosa link user-role --role-arn arn:aws:iam::123456789012:role/ManagedOpenShift-User-test-user-Role"))
	})

	It("introduces the commands as creating the user role on a terminal", func() {
		printManualModeCommands(&fakeReporter{terminal: true, output: output}, output, commands)

		Expect(output.String()).To(Equal(
			"INFO: All policy files saved to the current directory\n" +
				"INFO: Run the following commands to create the user role:\n\n" +
				commands + "\n"))
		Expect(output.String()).NotTo(ContainSubstring("account role"))
	})

	It("prints only the commands when stdout is not a terminal", func() {
		printManualModeCommands(&fakeReporter{terminal: false, output: output}, output, commands)

		Expect(output.String()).To(Equal(commands + "\n"))
	})
})
