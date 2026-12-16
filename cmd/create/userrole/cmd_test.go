// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package userrole

import (
	"bytes"
	"errors"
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

// fakeReporter writes info messages to output using the plain-text prefix of
// the real reporter and records error messages. Tests that also write the
// commands to output can assert the exact combined output and its ordering.
type fakeReporter struct {
	terminal      bool
	output        *bytes.Buffer
	errorMessages []string
}

var _ reporter.Logger = &fakeReporter{}

func (f *fakeReporter) Debugf(_ string, _ ...any) {}
func (f *fakeReporter) Infof(format string, args ...any) {
	_, err := fmt.Fprintf(f.output, "INFO: "+format+"\n", args...)
	Expect(err).NotTo(HaveOccurred())
}
func (f *fakeReporter) Warnf(_ string, _ ...any) {}
func (f *fakeReporter) Errorf(format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	f.errorMessages = append(f.errorMessages, err.Error())
	return err
}
func (f *fakeReporter) IsTerminal() bool { return f.terminal }

// manualModeTestCommands returns the commands generated for a fixed user so
// tests exercise the real command output.
func manualModeTestCommands() string {
	commands := buildCommands(aws.DefaultPrefix, "", "test-user", &aws.Creator{
		AccountID: "123456789012",
		Partition: "aws",
	}, "production", "")
	Expect(commands).To(ContainSubstring("aws iam create-role"))
	Expect(commands).To(ContainSubstring(
		"rosa link user-role --role-arn arn:aws:iam::123456789012:role/ManagedOpenShift-User-test-user-Role"))
	return commands
}

// partialWriter accepts at most limit bytes per call and then fails, recording
// how many times it was called and the bytes it accepted.
type partialWriter struct {
	limit   int
	err     error
	calls   int
	written []byte
}

func (w *partialWriter) Write(p []byte) (int, error) {
	w.calls++
	n := min(len(p), w.limit)
	w.written = append(w.written, p[:n]...)
	return n, w.err
}

var _ = Describe("printManualModeCommands", func() {
	var (
		output   *bytes.Buffer
		commands string
	)

	BeforeEach(func() {
		output = &bytes.Buffer{}
		commands = manualModeTestCommands()
	})

	It("introduces the commands as creating the user role on a terminal", func() {
		Expect(printManualModeCommands(&fakeReporter{terminal: true, output: output}, output, commands)).To(Succeed())

		Expect(output.String()).To(Equal(
			"INFO: All policy files saved to the current directory\n" +
				"INFO: Run the following commands to create the user role:\n\n" +
				commands + "\n"))
		Expect(output.String()).NotTo(ContainSubstring("account role"))
	})

	It("prints only the commands when stdout is not a terminal", func() {
		Expect(printManualModeCommands(&fakeReporter{terminal: false, output: output}, output, commands)).To(Succeed())

		Expect(output.String()).To(Equal(commands + "\n"))
	})

	It("returns the write error without retrying a partial write", func() {
		writeErr := errors.New("no space left on device")
		writer := &partialWriter{limit: 10, err: writeErr}

		err := printManualModeCommands(&fakeReporter{terminal: false, output: output}, writer, commands)

		Expect(err).To(MatchError(writeErr))
		Expect(writer.calls).To(Equal(1))
		Expect(string(writer.written)).To(Equal(commands[:10]))
		Expect(output.String()).To(BeEmpty())
	})
})

var _ = Describe("exitOnPrintCommandsError", func() {
	var (
		output    *bytes.Buffer
		commands  string
		exitCodes []int
		exit      func(int)
	)

	BeforeEach(func() {
		output = &bytes.Buffer{}
		commands = manualModeTestCommands()
		exitCodes = nil
		exit = func(code int) { exitCodes = append(exitCodes, code) }
	})

	DescribeTable("reports the error and exits with status 1 when writing the commands fails",
		func(limit int) {
			writer := &partialWriter{limit: limit, err: errors.New("no space left on device")}
			fake := &fakeReporter{terminal: false, output: output}

			exitOnPrintCommandsError(fake, exit, printManualModeCommands(fake, writer, commands))

			Expect(writer.calls).To(Equal(1))
			Expect(string(writer.written)).To(Equal(commands[:limit]))
			Expect(fake.errorMessages).To(Equal([]string{
				"There was an error printing the commands to create the user role: no space left on device",
			}))
			Expect(exitCodes).To(Equal([]int{1}))
			Expect(output.String()).To(BeEmpty())
		},
		Entry("failed write", 0),
		Entry("partial write", 10),
	)

	It("does not report an error or exit when the commands are written", func() {
		fake := &fakeReporter{terminal: true, output: output}

		exitOnPrintCommandsError(fake, exit, printManualModeCommands(fake, output, commands))

		Expect(output.String()).To(Equal(
			"INFO: All policy files saved to the current directory\n" +
				"INFO: Run the following commands to create the user role:\n\n" +
				commands + "\n"))
		Expect(fake.errorMessages).To(BeEmpty())
		Expect(exitCodes).To(BeEmpty())
	})
})
